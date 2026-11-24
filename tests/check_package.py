#!/usr/bin/env python3
import ast, pathlib, subprocess, tempfile, xml.etree.ElementTree as E
root=pathlib.Path(__file__).resolve().parents[1]
for path in (root/'packaging').glob('*.py'):ast.parse(path.read_text())
for name in ['rc.avm','event-start','event-started','event-stop']:subprocess.run(['sh','-n',str(root/'packaging'/name)],check=True)
for path in (root/'web').rglob('*.php'):subprocess.run(['php','-l',str(path)],check=True,stdout=subprocess.DEVNULL)
def check_platform_gate(plg, tmp):
 assert plg.get('author') == 'centauri'
 assert plg.get('max') == '7.999.999' and plg.get('icon') == 'unraid-advanced-vm.png'
 steps = plg.findall('FILE')
 assert steps[0].get('Method') == 'install' and steps[0].get('Name') is None
 assert steps[1].get('Name') and steps[1].find('SHA256') is not None
 script = steps[0].findtext('INLINE')
 # Redirect only the release-file root of the real inline installer for these fixtures.
 script = script.replace('awk -v mode=check', 'awk -v root="$1" -v mode=check')
 system = tmp / 'etc'
 system.mkdir()
 (system / 'unraid-version').write_text('version="7.3.4"\n')
 (system / 'os-release').write_text('ID=unraid-os\nID_LIKE=slackware\n')
 def run():
  return subprocess.run(['bash', '-c', script, 'install', str(tmp)], capture_output=True, text=True)
 assert run().returncode == 0
 (system / 'os-release').write_text('ID=unraid-os\nID_LIKE="fedora"\n')
 rejected = run()
 assert rejected.returncode != 0 and 'Fedora-based host' in rejected.stdout
 (system / 'unraid-version').write_text('version="8.0.0-beta.1"\n')
 (system / 'os-release').unlink()
 assert run().returncode != 0
with tempfile.TemporaryDirectory() as tmp:
 tmp=pathlib.Path(tmp);package=tmp/'test.txz';package.write_bytes(b'package fixture')
 subprocess.run(['python3',str(root/'packaging/release.py'),'--package',str(package),'--version','2026.11.14','--base-url','https://example.test/releases','--package-base-url','https://example.test/assets/2026.11.14','--project-url','https://example.test/project','--support-url','https://example.test/support','--output',str(tmp/'release')],check=True,stdout=subprocess.DEVNULL)
 plg=E.parse(tmp/'release/unraid-advanced-vm.plg').getroot()
 assert plg.attrib['min']=='7.2.0'
 assert plg.get('pluginURL')=='https://example.test/releases/unraid-advanced-vm.plg'
 assert plg.findtext('FILE/URL')=='https://example.test/assets/2026.11.14/test.txz'
 install=plg.findall('FILE/INLINE')[1].text
 assert install.index('sha256sum --check --status') < install.index('"$rc" stop')
 check_platform_gate(plg, tmp)
 assert len(plg.findall('FILE/SHA256'))==1
 files=plg.findall('FILE');assert files[1].find('SHA256') is not None and files[1].get('Run') is None
 assert '/sbin/upgradepkg --install-new' in files[2].find('INLINE').text
 readme=(tmp/'release/README.md').read_text()
 assert plg.get('pluginURL') in readme and 'https://example.test/support' in readme
 assert 'docs/' not in readme and 'implementation status' not in readme
 wrapper=E.parse(tmp/'release/unraid-advanced-vm.xml')
 assert wrapper.findtext('PluginAuthor') == plg.get('author')
 assert wrapper.findtext('Icon')=='https://example.test/releases/unraid-advanced-vm.png'
 assert (tmp/'release/unraid-advanced-vm.png').read_bytes()==(root/'web/images/unraid-advanced-vm.png').read_bytes()
 assert wrapper.findtext('Beta')=='true' and wrapper.findtext('MaxVer')==plg.get('max') and wrapper.findtext('MinVer')==plg.get('min')
 assert E.parse(tmp/'release/ca_profile.xml').find('Profile').text
 for i,node in enumerate(plg.findall('FILE/INLINE')):
  shell=tmp/f'script{i}.sh';shell.write_text(node.text);subprocess.run(['bash','-n',str(shell)],check=True)
with tempfile.TemporaryDirectory() as tmp:
 tmp=pathlib.Path(tmp);package=tmp/'unraid-advanced-vm-2026.11.15a-x86_64-1.txz';package.write_bytes(b'local package fixture')
 target=tmp/'unraid-advanced-vm.plg'
 subprocess.run(['python3',str(root/'packaging/local.py'),'--package',str(package),'--version','2026.11.15a','--output',str(target)],check=True,stdout=subprocess.DEVNULL)
 plg=E.parse(target).getroot();assert plg.get('min')=='7.2.0' and plg.get('pluginURL') is None and not plg.findall('.//URL')
 check_platform_gate(plg, tmp)
 assert len(plg.findall('FILE/SHA256'))==1
 install=plg.findall('FILE/INLINE')[1].text
 assert install.index('sha256sum --check --status')<install.index('"$rc" stop')
 for i,node in enumerate(plg.findall('FILE/INLINE')):
  shell=tmp/f'local{i}.sh';shell.write_text(node.text);subprocess.run(['bash','-n',str(shell)],check=True)
print('Package metadata, shell and PHP checks passed')
