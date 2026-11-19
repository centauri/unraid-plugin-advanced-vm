#!/usr/bin/env python3
"""Prepare and rebuild a local corresponding-source ZIP from a release tag."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
NAME = "unraid-advanced-vm"
FILES = {
    "LICENSE", "go.mod", "go.sum", "package.json", "package-lock.json", "tsconfig.json",
    "packaging/build.py", "packaging/notices.py", "packaging/platform_check.py",
    "packaging/local.py", "packaging/release.py", "packaging/locales.mjs",
    "packaging/plugin-description.md", "packaging/rc.avm",
    "packaging/event-start", "packaging/event-started", "packaging/event-stop",
    "internal/host/platform.awk", "internal/virt/import-jail.sh",
    "web/api.php", "web/include/bootstrap.php", "web/AdvancedVM.page",
    "web/AdvancedVMSettings.page", "web/assets/app.css", "web/images/unraid-advanced-vm.png",
    "web/images/unraid-advanced-vm.svg", "web/locales/en_US.txt", "web/locales/nl_NL.txt",
    "tests/check_package.py", "tests/web_assets.py", "tests/web_gateway.py",
}
SOURCE = re.compile(r"(?:(?:cmd|internal)/[\w-]+/[\w-]+\.go|web/src/[\w-]+\.ts)")
PRIVACY = {
    "workstation path": rb"(?:/(?:Users|Volumes|home|private/(?:tmp|var/folders))/[\w.-]+|[A-Z]:\\+Users\\+)",
    "private key": rb"-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----",
    "credential": rb"(?:github_pat_[A-Za-z0-9_]{30,}|gh[pousr]_[A-Za-z0-9]{30,}|(?:AKIA|ASIA)[A-Z0-9]{16}|xox[baprs]-[\w-]{18,}|https?://[^\s/@:]+:[^\s/@]+@)",
    "private address": rb"(?<![\w.])(?:192\.168|10\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01]))(?:\.\d{1,3}){2}(?![\w.])",
}


def output(args, cwd, env=None):
    return subprocess.check_output(args, cwd=cwd, env=env, text=True).strip()


def copy_tag(stage, tag):
    commit = output(["git", "rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}"], ROOT)
    index = output(["git", "show", f"{commit}:third_party/README.md"], ROOT)
    notices = {"third_party/README.md"}
    for line in index.splitlines():
        if line.startswith("- "):
            name = line.rsplit(": ", 1)[-1]
            if not re.fullmatch(r"[\w.+-]+\.txt", name):
                raise ValueError("Unexpected dependency notice filename")
            notices.add("third_party/" + name)
    required = FILES | notices
    included = set()
    raw = subprocess.check_output(["git", "archive", "--format=tar", commit], cwd=ROOT)
    with tarfile.open(fileobj=io.BytesIO(raw)) as archive:
        for member in archive:
            name = member.name
            if name not in required and not (SOURCE.fullmatch(name) and not name.endswith("_test.go")):
                continue
            if not member.isfile():
                raise ValueError(f"Expected a regular source file: {name}")
            dest = stage / name
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(archive.extractfile(member).read())
            dest.chmod(0o755 if member.mode & 0o111 else 0o644)
            included.add(name)
    if required - included:
        raise ValueError(f"Missing release inputs: {sorted(required - included)}")
    # The private browser-test suite and its formatting targets are not exported.
    manifest = stage / "package.json"
    npm = json.loads(manifest.read_text())
    npm["scripts"] = {k: npm["scripts"][k] for k in ("build", "typecheck", "locales", "check:locales")}
    manifest.write_text(json.dumps(npm, indent=2) + "\n")
    for pkg in json.loads((stage / "package-lock.json").read_text())["packages"].values():
        if "resolved" in pkg and not (pkg["resolved"].startswith("https://registry.npmjs.org/") and pkg.get("integrity")):
            raise ValueError("Unexpected npm source or missing integrity hash")


def copy_modules(stage, env):
    locked = {name: (stage / name).read_bytes() for name in ("go.mod", "go.sum")}
    raw = output(["go", "mod", "download", "-json", "all"], stage, env)
    if any((stage / name).read_bytes() != data for name, data in locked.items()):
        raise ValueError("Module resolution changed a release lockfile")
    cache = Path(output(["go", "env", "GOMODCACHE"], stage, env)) / "cache/download"
    pinned = set((stage / "go.sum").read_text().splitlines())
    decoder = json.JSONDecoder()
    count = 0
    while raw:
        module, end = decoder.raw_decode(raw)
        raw = raw[end:].lstrip()
        version = module["Path"] + " " + module["Version"]
        for suffix, key in (("", "Sum"), ("/go.mod", "GoModSum")):
            if f"{version}{suffix} {module[key]}" not in pinned:
                raise ValueError(f"Dependency is not pinned in the release: {version}")
        for key in ("GoMod", "Zip", "Info"):
            src = Path(module[key])
            dest = stage / "build-sources/go-proxy" / src.resolve().relative_to(cache.resolve())
            dest.parent.mkdir(parents=True, exist_ok=True)
            if key == "Info":
                meta = json.loads(src.read_text())
                dest.write_text(json.dumps({k: meta[k] for k in ("Version", "Time")}) + "\n")
            else:
                shutil.copyfile(src, dest)
        count += 1
    return count


def archive_tree(stage, target, private_terms):
    rules = [(label, re.compile(pattern, re.I)) for label, pattern in PRIVACY.items()]

    def check_identifiers(name, data):
        lower = data.lower()
        if any(term in lower for term in private_terms):
            raise ValueError(f"Review private identifier in {name}")

    with zipfile.ZipFile(target, "w") as out:
        for path in sorted(p for p in stage.rglob("*") if p.is_file()):
            rel = path.relative_to(stage).as_posix()
            data = path.read_bytes()
            check_identifiers(rel, rel.encode())
            if rel.startswith("build-sources/go-proxy/") and rel.endswith(".zip"):
                # Upstream tests may contain their own example keys and home paths.
                # Check for this installation's identifiers even inside those archives.
                with zipfile.ZipFile(path) as module:
                    check_identifiers(rel, module.comment)
                    for member in module.infolist():
                        check_identifiers(rel, member.filename.encode() + member.extra + member.comment)
                        check_identifiers(rel, module.read(member))
            else:
                check_identifiers(rel, data)
                for label, rule in rules:
                    if rule.search(rel.encode()) or rule.search(data):
                        raise ValueError(f"Review {label} in {rel}")
            info = zipfile.ZipInfo(stage.name + "/" + rel, (1980, 1, 1, 0, 0, 0))
            info.create_system = 3
            mode = 0o755 if path.stat().st_mode & 0o111 else 0o644
            info.external_attr = (0o100000 | mode) << 16
            info.compress_type = zipfile.ZIP_STORED if rel.endswith(".zip") else zipfile.ZIP_DEFLATED
            out.writestr(info, data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--package-sha256", required=True, help="SHA-256 of the released TXZ")
    parser.add_argument("--private-terms", type=Path, help="Local UTF-8 file, one identifier per line")
    args = parser.parse_args()
    if not re.fullmatch(r"\d{4}\.\d{2}\.\d{2}[a-z]?", args.version) or not re.fullmatch(r"[0-9a-f]{64}", args.package_sha256):
        parser.error("Provide a release version and its lowercase SHA-256")
    terms = [] if not args.private_terms else [
        s.strip().lower().encode() for s in args.private_terms.read_text().splitlines() if s.strip()
    ]
    out = ROOT / "dist/source"
    out.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="")
    with tempfile.TemporaryDirectory(prefix=".prepare-source-", dir=out.parent) as temp:
        work = Path(temp)
        stage = work / f"{NAME}-{args.version}"
        stage.mkdir()
        copy_tag(stage, "v" + args.version)
        count = copy_modules(stage, env)
        readme = (ROOT / "packaging/source-readme.md").read_text()
        go = output(["go", "env", "GOVERSION"], stage, env).removeprefix("go")
        node = output(["node", "--version"], stage).removeprefix("v")
        (stage / "README.md").write_text(readme.replace("@VERSION@", args.version)
            .replace("@SHA256@", args.package_sha256).replace("@GO@", go).replace("@NODE@", node))
        makefile = (ROOT / "packaging/source.Makefile").read_text()
        (stage / "Makefile").write_text(makefile.replace("@VERSION@", args.version))
        candidate = work / (stage.name + "-source.zip")
        archive_tree(stage, candidate, terms)
        with zipfile.ZipFile(candidate) as archive:
            archive.extractall(work / "rebuild")
        source = work / "rebuild" / stage.name
        # A fresh module cache makes Go check the bundled source against go.sum.
        env.update(GOMODCACHE=str(work / "modules"), GOCACHE=str(work / "build-cache"),
                   GOPROXY=(source / "build-sources/go-proxy").as_uri(),
                   GONOPROXY="none", GOSUMDB="off", GOFLAGS="-modcacherw")
        subprocess.run(["go", "mod", "download", "all"], cwd=source, env=env, check=True)
        subprocess.run(["go", "mod", "verify"], cwd=source, env=env, check=True)
        subprocess.run(["npm", "ci", "--registry=https://registry.npmjs.org", "--no-audit", "--no-fund"], cwd=source, check=True)
        subprocess.run(["make", "build"], cwd=source, env=env, check=True)
        package = source / "dist" / (stage.name + "-x86_64-1.txz")
        if hashlib.sha256(package.read_bytes()).hexdigest() != args.package_sha256:
            raise ValueError("Rebuild differs from the release. Source archive withheld.")
        digest = hashlib.sha256(candidate.read_bytes()).hexdigest()
        dest = out / candidate.name
        checksum = work / "archive.sha256"
        checksum.write_text(f"{digest}  {dest.name}\n")
        candidate.replace(dest)
        checksum.replace(out / (dest.name + ".sha256"))
        print(f"Verified {count} Go modules and release package. Source ZIP: {dest.name} ({digest}).")


if __name__ == "__main__":
    main()
