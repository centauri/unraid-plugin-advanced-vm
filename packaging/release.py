#!/usr/bin/env python3
"""Render publication metadata without uploading or submitting it."""
import argparse, hashlib, pathlib, re, shlex, shutil, urllib.parse, xml.etree.ElementTree as E
from platform_check import add_platform_check
p=argparse.ArgumentParser()
for name in ['package','version','base-url','project-url','support-url','output']:p.add_argument('--'+name,required=True)
p.add_argument('--package-base-url', help='Directory for versioned package downloads. Defaults to --base-url.')
a=p.parse_args();a.package=pathlib.Path(a.package);a.output=pathlib.Path(a.output)
for value in [a.base_url,a.project_url,a.support_url,a.package_base_url or a.base_url]:
 u=urllib.parse.urlsplit(value)
 if u.scheme!='https' or not u.netloc or u.username or u.password or u.query or u.fragment:p.error('plain HTTPS publication URLs are required')
if not re.fullmatch(r'[0-9]{4}\.[0-9]{2}\.[0-9]{2}[a-z]?',a.version):p.error('version must use YYYY.MM.DD[a]')
name='unraid-advanced-vm';base=a.base_url.rstrip('/');sha=hashlib.sha256(a.package.read_bytes()).hexdigest();a.output.mkdir(parents=True,exist_ok=True)
plugin=E.Element('PLUGIN',{'name':name,'author':'centauri','icon':'unraid-advanced-vm.png','version':a.version,'pluginURL':base+'/'+name+'.plg','support':a.support_url,'min':'7.2.0','max':'7.999.999'})
add_platform_check(plugin)
E.SubElement(plugin,'CHANGES').text='Beta for Unraid 7.2 and later in the 7.x series. Fedora and Unraid 8 require a future integration.'
def script(method,text):
 f=E.SubElement(plugin,'FILE',{'Run':'/bin/bash','Method':method});E.SubElement(f,'INLINE').text=text
# Download and verify before draining the running service. A failed download
# must not stop the previous healthy version.
cache='/boot/config/plugins/'+name+'/'+a.package.name
f=E.SubElement(plugin,'FILE',{'Name':cache,'Min':'7.2.0'});E.SubElement(f,'URL').text=(a.package_base_url or a.base_url).rstrip('/')+'/'+a.package.name;E.SubElement(f,'SHA256').text=sha
verify=shlex.quote(sha+'  '+cache)
script('install', 'set -eu\n' + "printf '%s\\n' " + verify + " | sha256sum --check --status\n" +
 'rc=/usr/local/emhttp/plugins/unraid-advanced-vm/scripts/rc.avm\nif test -x "$rc"; then "$rc" stop; fi\n/sbin/upgradepkg --install-new '+shlex.quote(cache)+'\n"$rc" start\n')
script('remove','set -eu\n/usr/local/emhttp/plugins/unraid-advanced-vm/scripts/rc.avm stop\n/sbin/removepkg unraid-advanced-vm\n# Settings, recovery records, VM disks and backups are retained.\n')
E.indent(plugin);E.ElementTree(plugin).write(a.output/(name+'.plg'),encoding='utf-8',xml_declaration=True)
wrapper=E.Element('Plugin')
for tag,value in [('Name','Unraid Advanced VM'),('PluginURL',base+'/'+name+'.plg'),('PluginAuthor',plugin.attrib['author']),('Icon',base+'/'+name+'.png'),('Support',a.support_url),('Project',a.project_url),('Overview','Manage VM hardware, snapshots and backups on Unraid 7.2 and later in the 7.x series. Review live and saved changes before applying them.'),('Category','Tools:Utilities'),('MinVer','7.2.0'),('MaxVer','7.999.999'),('Beta','true'),('License','GPL-2.0-only')]:E.SubElement(wrapper,tag).text=value
E.indent(wrapper);E.ElementTree(wrapper).write(a.output/(name+'.xml'),encoding='utf-8',xml_declaration=True)
profile=E.Element('CommunityApplications');E.SubElement(profile,'Profile').text='Unraid Advanced VM: native VM management, capability-aware changes and recovery.';E.SubElement(profile,'WebPage').text=a.project_url;E.SubElement(profile,'Forum').text=a.support_url;E.indent(profile);E.ElementTree(profile).write(a.output/'ca_profile.xml',encoding='utf-8',xml_declaration=True)
icon = pathlib.Path(__file__).resolve().parents[1] / 'web/images' / (name + '.png')
shutil.copyfile(icon, a.output / icon.name)
description = (pathlib.Path(__file__).with_name('plugin-description.md')).read_text().strip()
(a.output / 'README.md').write_text(
    description + '\n\n## Installation and support\n\n'
    + 'For this beta, paste the following URL into **Plugins → Install Plugin**. '
    + 'Community Applications availability depends on its review and indexing process. '
    + 'Use **Plugins → Check for Updates** for later releases.\n\n'
    + '```text\n' + plugin.get('pluginURL') + '\n```\n\n'
    + 'Open **VMs → Advanced VM**. Choose a mounted pool under **Settings → Storage** before '
    + 'enabling VM changes. Inspect interrupted operations in **Tasks** before retrying.\n\n'
    + 'Include the plugin version, Unraid version and the affected action when reporting a problem. '
    + '[Support](' + a.support_url + ')\n'
)
print('Prepared beta distribution files.')
