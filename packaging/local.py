#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Generate a native, cached-package-only local beta manifest. No update URL."""
import argparse,hashlib,pathlib,re,shlex,xml.etree.ElementTree as E
from platform_check import add_platform_check
p=argparse.ArgumentParser()
p.add_argument('--package',type=pathlib.Path,required=True)
p.add_argument('--version',required=True)
p.add_argument('--output',type=pathlib.Path,required=True)
a=p.parse_args()
if not re.fullmatch(r'[0-9]{4}\.[0-9]{2}\.[0-9]{2}[a-z]?',a.version):p.error('invalid version')
expected='unraid-advanced-vm-'+a.version+'-x86_64-1.txz'
if a.package.name!=expected:p.error('package name must match the version')
sha=hashlib.sha256(a.package.read_bytes()).hexdigest()
cache='/boot/config/plugins/unraid-advanced-vm/'+expected
root=E.Element('PLUGIN',{'name':'unraid-advanced-vm','author':'Unraid Advanced VM contributors','icon':'unraid-advanced-vm.png','version':a.version,'min':'7.2.0','max':'7.999.999'})
add_platform_check(root)
E.SubElement(root,'CHANGES').text='Local beta for Unraid 7.2 and later in the 7.x series. Install the verified package from the local cache.'
f=E.SubElement(root,'FILE',{'Name':cache});E.SubElement(f,'SHA256').text=sha
# The native manager skips a valid cached file. Missing/corrupt cache fails
# explicitly before the old service is stopped; no fabricated download URL.
def script(method,body):
 f=E.SubElement(root,'FILE',{'Run':'/bin/bash','Method':method});E.SubElement(f,'INLINE').text=body
script('install', 'set -eu\n' +
 "test -f "+shlex.quote(cache)+"\nprintf '%s\\n' "+shlex.quote(sha+"  "+cache)+" | sha256sum --check --status\n" +
 'rc=/usr/local/emhttp/plugins/unraid-advanced-vm/scripts/rc.avm\nif test -x "$rc"; then "$rc" stop; fi\n/sbin/upgradepkg --install-new '+shlex.quote(cache)+'\n"$rc" start\n')
script('remove','set -eu\n/usr/local/emhttp/plugins/unraid-advanced-vm/scripts/rc.avm stop\n/sbin/removepkg unraid-advanced-vm\n# Configuration, cached package, journals, backups and VM data are retained.\n')
E.indent(root);a.output.parent.mkdir(parents=True,exist_ok=True);E.ElementTree(root).write(a.output,encoding='utf-8',xml_declaration=True)
print('Local beta manifest generated. Place the verified package in its cache before installation.')
