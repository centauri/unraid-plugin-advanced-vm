#!/usr/bin/env python3
"""Check final artifact repeatability, install scope, modes and static ELF."""
import hashlib,json,pathlib,re,struct,subprocess,tarfile
root=pathlib.Path(__file__).resolve().parents[1]
# Use the artifact reported by this build even when older packages exist in dist.
build=['python3',str(root/'packaging/build.py')]
output=subprocess.check_output(build,cwd=root,text=True)
package=pathlib.Path(json.loads(output.splitlines()[-1])['package'])
before=hashlib.sha256(package.read_bytes()).hexdigest()
subprocess.run(build,cwd=root,check=True)
after=hashlib.sha256(package.read_bytes()).hexdigest()
assert before==after,'Package changed with identical source/toolchain'
prefix='usr/local/emhttp/plugins/unraid-advanced-vm/'
parents={'usr','usr/local','usr/local/emhttp','usr/local/emhttp/plugins','usr/local/emhttp/plugins/unraid-advanced-vm'}
with tarfile.open(package) as tar:
 members=tar.getmembers()
 for member in members:
  assert member.name.startswith(prefix) or member.isdir() and member.name in parents,member.name
  assert member.uid==0 and member.gid==0 and member.mode&0o022==0,member.name
  assert member.isfile() or member.isdir(),member.name
 binaries = {'bin/avmd', 'bin/avm-file-helper'}
 for name in binaries:
     member = tar.getmember(prefix + name)
     assert member.mode == 0o755, name
     binary = tar.extractfile(member).read()
     assert binary[:6] == b'\x7fELF\x02\x01', name
     assert struct.unpack_from('<H', binary, 18)[0] == 62, name
     offset = struct.unpack_from('<Q', binary, 32)[0]
     size, count = struct.unpack_from('<HH', binary, 54)
     for i in range(count):
         assert struct.unpack_from('<I', binary, offset + i * size)[0] != 3, name
 expected = {
     'LICENSE', 'README.md', *binaries,
     'AdvancedVM.page', 'AdvancedVMSettings.page', 'api.php', 'include/bootstrap.php',
     'assets/app.js', 'assets/app.css', 'images/unraid-advanced-vm.png', 'icons/unraid-advanced-vm.png',
     'locales/en_US.txt', 'locales/nl_NL.txt',
     'scripts/rc.avm', 'event/disks_mounted/avm-start', 'event/started/avm-startup',
     'event/unmounting_disks/avm-stop',
 }
 # Compare the archive to the separately generated, pinned legal inventory.
 notice_index = (root/'third_party/README.md').read_text().splitlines()
 for line in notice_index:
     if line.startswith('- '):
         notice = line.rsplit(': ', 1)[1]
         name = 'third_party/' + notice
         assert tar.extractfile(prefix+name).read() == (root/name).read_bytes(), name
         expected.add(name)
 files = {member.name[len(prefix):] for member in members if member.isfile()}
 assert files == expected, f'Unexpected or missing package files: {sorted(files ^ expected)}'
 description = tar.extractfile(prefix+'README.md').read()
 assert description == (root/'packaging/plugin-description.md').read_bytes()
 assert description.splitlines()[0] == b'**Unraid Advanced VM**'
 assert not re.search(rb'^#|\.md\b|\]\(', description, re.M | re.I)
 icon = tar.extractfile(prefix+'images/unraid-advanced-vm.png').read()
 assert icon.startswith(b'\x89PNG\r\n\x1a\n') and struct.unpack_from('>II', icon, 16) == (256, 256)
 for page in ('AdvancedVMSettings.page', 'AdvancedVM.page'):
     header = tar.extractfile(prefix+page).read().decode().split('\n---\n', 1)[0]
     for field, directory in [('Icon', 'images'), ('Tag', 'icons')]:
         match = re.search(r'^' + field + r'="([^"/]+\.png)"$', header, re.M)
         assert match and tar.extractfile(prefix+directory+'/'+match[1]).read() == icon, (page, field)
 for name in files:
     if name.startswith('third_party/') or name in binaries or name == 'LICENSE':
         continue
     data = tar.extractfile(prefix+name).read()
     assert not re.search(rb'(?:docs/|tests/evidence/)[^\s"<>]*\.md\b|sourceMappingURL=', data, re.I), name
print('Reproducible static Linux amd64 package verified:',after)
