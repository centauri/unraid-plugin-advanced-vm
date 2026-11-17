#!/usr/bin/env python3
"""Build an immutable local package. Public manifest generation is separate."""
import argparse, hashlib, io, json, os, pathlib, re, subprocess, tarfile
root=pathlib.Path(__file__).resolve().parents[1]
p=argparse.ArgumentParser();p.add_argument('--version',default='2026.11.17b');p.add_argument('--epoch',type=int,default=1794700800);args=p.parse_args()
if not re.fullmatch(r'[0-9]{4}\.[0-9]{2}\.[0-9]{2}[a-z]?',args.version):p.error('invalid version')
os.chdir(root)
subprocess.run(['npm','run','build'],check=True)
dist=root/'dist';dist.mkdir(exist_ok=True)
env=dict(os.environ,CGO_ENABLED='0',GOOS='linux',GOARCH='amd64')
subprocess.run(['go','build','-trimpath','-buildvcs=false','-ldflags=-s -w -buildid=','-o',str(dist/'avmd'),'./cmd/avmd'],env=env,check=True)
base='usr/local/emhttp/plugins/unraid-advanced-vm/'
items={base+'bin/avmd':(dist/'avmd',0o755),base+'scripts/rc.avm':(root/'packaging/rc.avm',0o755),base+'event/disks_mounted/avm-start':(root/'packaging/event-start',0o755),base+'event/started/avm-startup':(root/'packaging/event-started',0o755),base+'event/unmounting_disks/avm-stop':(root/'packaging/event-stop',0o755),base+'LICENSE':(root/'LICENSE',0o644),base+'README.md':(root/'README.md',0o644)}
items[base+'CHANGELOG.md']=(root/'CHANGELOG.md',0o644)
for folder in ['web','docs','third_party']:
 for path in sorted((root/folder).rglob('*')):
  relative_path=path.relative_to(root/folder)
  # Finder/editor/VCS metadata is local workspace state, never plugin content.
  if any(part.startswith('.') for part in relative_path.parts):continue
  if path.is_symlink():raise RuntimeError('Package inputs must not be symlinks: '+str(relative_path))
  if path.is_file() and not (folder=='web' and 'src' in path.parts):
   relative=str(path.relative_to(root/folder));destination=base+(relative if folder=='web' else folder+'/'+relative)
   items[destination]=(path,0o644)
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
