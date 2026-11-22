// SPDX-License-Identifier: GPL-2.0-only
import fs from 'node:fs';
import ts from 'typescript';
const key = text => text.replace(/&amp;|[?{}|&~!\[\]()/\\:*^."']|<.+?\/?>/g,'').replace(/^(null|yes|no|true|false|on|off|none)$/i,'$1.').replace(/  +/g,' ');
const lower = new Set(['running','shut off','paused','queued','verifying','succeeded','failed','cancelled','partial','recovery_required','up','down','inbound','outbound','unavailable']);
const sources = new Set();
for (const file of fs.readdirSync('web/src').filter(f=>f.endsWith('.ts'))) {
 const tree=ts.createSourceFile(file,fs.readFileSync('web/src/'+file,'utf8'),ts.ScriptTarget.Latest,true);
 const visit=n=>{if(ts.isStringLiteral(n)&&(/^[A-Z]/.test(n.text)&&!["POST","GET","X-Advanced-VM-CSRF"].includes(n.text)&&!(/^[A-Z0-9]+(?:_[A-Z0-9]+)+$/.test(n.text))||lower.has(n.text)))sources.add(n.text);ts.forEachChild(n,visit)};visit(tree);
}
// Capability and validation messages from the saved hardware adapter are displayed in the editor.
const adapter = ['saved_hardware','bridge','network_attachment','network_reconnect','storage_edit','usb','boot_order','incremental','media_storage'].map(name=>fs.readFileSync('internal/virt/'+name+'.go','utf8')).join('\n');
for (const match of adapter.matchAll(/errors\.New\("([A-Z][^"\n]+)"\)/g)) sources.add(match[1]);
for (const name of ['pcie_prepare','gpu_group','platform_prepare','numa_layout','hardware_fields','hardware_checks','direct_io','direct_io_linux','runtime_hardware','rename']) {
 const raw=fs.readFileSync('internal/virt/'+name+'.go','utf8');
 for(const m of raw.matchAll(/"([A-Z][^"\n]+)"/g)) if(!['CODE','VARS'].includes(m[1])&&!m[1].includes('`')&&!m[1].includes('\\'))sources.add(m[1]);
}
for (const name of ['chain_transport','clone','restore_original','restore_boot','cloud_restore','cloud_attestation','create_vm','incremental_jobs','incremental_materialize','incremental_retention','maintenance_resume']) {
 const raw=fs.readFileSync('internal/protection/'+name+'.go','utf8');
 for (const m of raw.matchAll(/errors\.New\("([A-Z][^"\n]+)"\)/g)) sources.add(m[1]);
}
for (const m of fs.readFileSync('internal/virt/usb.go','utf8').matchAll(/\.Blocked = "([^"\n]+)"/g)) sources.add(m[1]);
sources.add('The maintenance timeline exceeds the task record limit. Select fewer VMs.');
sources.add('The remaining VMs started and passed their readiness checks.');
sources.add('Save hardware changes while the VM is running or fully stopped.');
for (const message of fs.readFileSync('internal/server/maintenance.go','utf8').matchAll(/blocked = "([^"]+)"/g)) sources.add(message[1]);
const topology = fs.readFileSync('internal/virt/network_topology.go','utf8');
for (const m of topology.matchAll(/(?:return nil, nil, (?:nil|devices), |reason = )"([A-Z][^"\n]+)"/g)) sources.add(m[1]);
for (const m of ['network_removal','network_reconnect'].map(n=>fs.readFileSync('internal/virt/'+n+'.go','utf8')).join('\n').matchAll(/return "([A-Z][^"\n]+)"/g)) sources.add(m[1]);
for (const m of fs.readFileSync('internal/virt/disk_devices.go','utf8').matchAll(/disk\.DetachReason = "([A-Z][^"\n]+)"/g)) sources.add(m[1]);
sources.add('The adapter could not be identified.');
const overview = fs.readFileSync('internal/virt/resource_overview.go', 'utf8');
for (const m of overview.matchAll(/append\((?:report\.Warnings|i\.warnings), "([^"]+)"/g)) sources.add(m[1].split(' · ')[0]);
const files = fs.readFileSync('internal/protection/transfer_inventory.go', 'utf8');
for (const match of files.matchAll(/(?:item\.Blocked = |errors\.New\()"([A-Z][^"\n]+)"/g)) sources.add(match[1]);
for (const file of ['internal/protection/files.go',...fs.readdirSync('internal/filerecovery').filter(f=>f.endsWith('.go')&&!f.endsWith('_test.go')).map(f=>'internal/filerecovery/'+f)]) {
 const raw=fs.readFileSync(file,'utf8');
 for (const m of raw.matchAll(/(?:errors\.New\(|return "(?:encrypted|unknown|ext4)", |(?:e|item)\.Blocked = )"([A-Z][^"\n]+)"/g)) sources.add(m[1]);
}
for (const s of sources) if (/^[A-Z]+(?:_[A-Z]+)+$/.test(s)) sources.delete(s);
for (const file of ['internal/transfer/bandwidth.go','internal/backupcopy/target.go','internal/backupcopy/retirement.go','internal/protection/cloud_retention.go']) {
 const raw=fs.readFileSync(file,'utf8');
 for(const m of raw.matchAll(/errors\.New\("([A-Z][^"\n]+)"\)/g)) sources.add(m[1]);
}
for(const m of fs.readFileSync('internal/protection/cloud_retention.go','utf8').matchAll(/(?:row\.Reason\s*=\s*|out\.block\()"([A-Z][^"\n]+)"/g))sources.add(m[1]);
const entries=[...sources].sort().map(source=>[key(source),source]);
for (const [k] of entries) {
 if (/[;=\r\n]/.test(k)) throw new Error('Native INI translation key contains an unsupported delimiter: '+k);
}
const seen=new Map();for(const [k,v]of entries){if(seen.has(k)&&seen.get(k)!==v)throw new Error('translation collision: '+k);seen.set(k,v)}
const text=entries.map(([k,v])=>k+'='+v).join('\n')+'\n';
if(process.argv.includes('--check')) {if(fs.readFileSync('web/locales/en_US.txt','utf8')!==text)throw new Error('Run npm run locales');}
else fs.writeFileSync('web/locales/en_US.txt',text);
