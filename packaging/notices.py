#!/usr/bin/env python3
import json,pathlib,subprocess
root=pathlib.Path(__file__).resolve().parents[1];out=root/'third_party';out.mkdir(exist_ok=True)
# Some transitive modules only supply tools. A clean builder may have their
# go.mod files without their license texts, even after running all tests.
subprocess.run(['go', 'mod', 'download', 'all'], cwd=root, check=True)
text=subprocess.check_output(['go','list','-m','-json','all'],cwd=root,text=True);decoder=json.JSONDecoder();modules=[]
while text.strip():
 text=text.lstrip();obj,n=decoder.raw_decode(text);text=text[n:];modules.append(obj)
lines=['# Third-party notices','', 'Generated from pinned Go modules. Frontend esbuild/TypeScript are build-only dependencies.','']
for m in modules:
 if m.get('Main'):continue
 d=pathlib.Path(m.get('Dir','/nonexistent'));candidates=[d/'LICENSE',d/'LICENSE.txt',d/'LICENSE.md',d/'COPYING'];license=next((p for p in candidates if p.is_file()),None)
 if license is None:raise SystemExit('Missing license for '+m['Path'])
 name=m['Path'].replace('/','_')+'-'+m['Version']+'.txt';(out/name).write_bytes(license.read_bytes());lines.append('- '+m['Path']+' '+m['Version']+': '+name)
(out/'README.md').write_text('\n'.join(lines)+'\n')

goro=pathlib.Path(subprocess.check_output(['go','env','GOROOT'],cwd=root,text=True).strip())
for basename in ['LICENSE','PATENTS']:
 path=goro/basename
 if not path.is_file() and goro.name == 'libexec':
  # Homebrew installs the top-level Go license in the formula directory.
  path = goro.parent / basename
 if not path.is_file():
  raise SystemExit('Missing Go toolchain notice: '+basename)
 name='Go-toolchain-'+basename+'.txt';(out/name).write_bytes(path.read_bytes());lines.append('- Go runtime and standard library: '+name)
(out/'README.md').write_text('\n'.join(lines)+'\n')
