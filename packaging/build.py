#!/usr/bin/env python3
"""Build an immutable local package. Public manifest generation is separate."""
import argparse, hashlib, io, json, os, pathlib, re, subprocess, tarfile
root=pathlib.Path(__file__).resolve().parents[1]
p=argparse.ArgumentParser();p.add_argument('--version',default='2026.11.18a');p.add_argument('--epoch',type=int,default=1794700800);args=p.parse_args()
if not re.fullmatch(r'[0-9]{4}\.[0-9]{2}\.[0-9]{2}[a-z]?',args.version):p.error('invalid version')
os.chdir(root)
subprocess.run(['npm','run','build'],check=True)
dist=root/'dist';dist.mkdir(exist_ok=True)
env=dict(os.environ,CGO_ENABLED='0',GOOS='linux',GOARCH='amd64')
subprocess.run(['go','build','-trimpath','-buildvcs=false','-ldflags=-s -w -buildid=','-o',str(dist/'avmd'),'./cmd/avmd'],env=env,check=True)
subprocess.run(['go','build','-trimpath','-buildvcs=false','-ldflags=-s -w -buildid=','-o',str(dist/'avm-file-helper'),'./cmd/avm-file-helper'],env=env,check=True)
base='usr/local/emhttp/plugins/unraid-advanced-vm/'
# Package only the files used by the installed plugin. The repository README,
# engineering documentation and test assets belong to the source checkout.
runtime_files = {
    'bin/avmd': (dist / 'avmd', 0o755),
    'bin/avm-file-helper': (dist / 'avm-file-helper', 0o755),
    'scripts/rc.avm': (root / 'packaging/rc.avm', 0o755),
    'event/disks_mounted/avm-start': (root / 'packaging/event-start', 0o755),
    'event/started/avm-startup': (root / 'packaging/event-started', 0o755),
    'event/unmounting_disks/avm-stop': (root / 'packaging/event-stop', 0o755),
    'README.md': (root / 'packaging/plugin-description.md', 0o644),
    'LICENSE': (root / 'LICENSE', 0o644),
}
for relative in (
    'AdvancedVM.page', 'AdvancedVMSettings.page', 'api.php', 'include/bootstrap.php',
    'assets/app.js', 'assets/app.css', 'images/unraid-advanced-vm.png', 'locales/en_US.txt', 'locales/nl_NL.txt',
):
    runtime_files[relative] = (root / 'web' / relative, 0o644)

# Native page titles resolve Tag in icons/, while Settings tiles resolve Icon in images/.
runtime_files['icons/unraid-advanced-vm.png'] = runtime_files['images/unraid-advanced-vm.png']

# Preserve every pinned module's notice, including the Go runtime notices.
# Additional files placed in third_party do not become public package contents.
module_list = subprocess.check_output(
    ['go', 'list', '-m', '-f', '{{if not .Main}}{{.Path}} {{.Version}}{{end}}', 'all'],
    cwd=root, text=True,
)
notices = ['Go-toolchain-LICENSE.txt', 'Go-toolchain-PATENTS.txt']
for line in module_list.splitlines():
    if line.strip():
        module, version = line.split()
        notices.append(module.replace('/', '_') + '-' + version + '.txt')
for name in notices:
    runtime_files['third_party/' + name] = (root / 'third_party' / name, 0o644)

items = {}
for relative, (path, mode) in runtime_files.items():
    if path.resolve(strict=True) != path or not path.is_file():
        raise RuntimeError('Expected a regular package file: ' + relative)
    items[base + relative] = (path, mode)
package=dist/f'unraid-advanced-vm-{args.version}-x86_64-1.txz'
with tarfile.open(package,'w:xz',format=tarfile.GNU_FORMAT) as tar:
 directories=set()
 for name in items:
  parent=pathlib.PurePosixPath(name).parent
  while str(parent)!='.':directories.add(str(parent));parent=parent.parent
 for name in sorted(directories):
  info=tarfile.TarInfo(name);info.type=tarfile.DIRTYPE;info.mode=0o755;info.mtime=args.epoch;tar.addfile(info)
 for name,(path,mode) in sorted(items.items()):
  data=path.read_bytes();info=tarfile.TarInfo(name);info.size=len(data);info.mode=mode;info.mtime=args.epoch;info.uid=info.gid=0;tar.addfile(info,io.BytesIO(data))
digest=hashlib.sha256(package.read_bytes()).hexdigest();(dist/(package.name+'.sha256')).write_text(digest+'  '+package.name+'\n')
print(json.dumps({'package':str(package),'sha256':digest}))
