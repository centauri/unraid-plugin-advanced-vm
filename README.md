# Unraid Advanced VM 2026.11.19a

This source distribution builds the Linux x86_64 plugin for Unraid 7.2 and later in the 7.x series. The expected SHA-256 of the installable TXZ is `8f8b9fcfbc691b3c75869a0c3f75cf7edab240560121074e5b66780e4b15fcd0`.

## Build

Use Go 1.27.3, Node.js 26.5.0, npm, make and Python 3.9 or newer with LZMA support. Run these commands from the extracted source directory:

```sh
export GOPROXY="$(python3 -c 'from pathlib import Path; print(Path("build-sources/go-proxy").resolve().as_uri())')"
go mod download all
go mod verify
npm ci --registry=https://registry.npmjs.org --no-audit --no-fund
make build
```

The build writes `dist/unraid-advanced-vm-2026.11.19a-x86_64-1.txz` and prints its SHA-256. Compare it with the value above. The Go module archives are included and pinned in `go.sum`. The frontend build tools come from the public npm registry and are pinned in `package-lock.json`.

## Source layout

- `cmd/` and `internal/` contain the daemon, file recovery helper and embedded scripts.
- `web/` contains the TypeScript, PHP, native pages, styles, artwork and translations. The build generates the JavaScript bundle from TypeScript.
- `packaging/` contains the package builder, service and event scripts, manifest generators, localization and license tooling.
- `LICENSE` and `third_party/` contain the plugin license and dependency notices.

With PHP CLI and its cURL extension installed, run `make test` for static analysis, translation, packaging and WebGUI checks. To generate a manifest for a local installation, run `python3 packaging/local.py --help`.
