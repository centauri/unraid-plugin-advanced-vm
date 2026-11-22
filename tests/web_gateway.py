#!/usr/bin/env python3
"""Exercise the real PHP gateway without an Unraid daemon or host mutation."""
import http.client,json,pathlib,socket,subprocess,tempfile,time
root=pathlib.Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as tmp:
 tmp=pathlib.Path(tmp)
 # Unraid 7.3.4 validates either standard input, then removes both of them.
 web=tmp/'web'
 (web/'include').mkdir(parents=True)
 (web/'api.php').write_bytes((root/'web/api.php').read_bytes())
 bootstrap=(root/'web/include/bootstrap.php').read_text()
 assert bootstrap.count('/var/local/emhttp/var.ini')==1
 (web/'include/bootstrap.php').write_text(bootstrap.replace('/var/local/emhttp/var.ini',str(tmp/'var.ini')))
 (tmp/'var.ini').write_text('csrf_token=fixture-token')
 (tmp/'consume.php').write_text("""<?php
if ($_SERVER['REQUEST_METHOD'] === 'POST') {
    $given = $_POST['csrf_token'] ?? ($_SERVER['HTTP_X_CSRF_TOKEN'] ?? null);
    if (!is_string($given) || !hash_equals('fixture-token', $given)) {
        http_response_code(403); echo '{"error":"Native CSRF rejection"}'; exit;
    }
    unset($_POST['csrf_token'], $_SERVER['HTTP_X_CSRF_TOKEN']);
}
""")
 (tmp/'sess_gatewayfixture').write_text('unraid_login|i:1794650000;')
 sock=socket.socket();sock.bind(('127.0.0.1',0));port=sock.getsockname()[1];sock.close()
 with (tmp/'php.log').open('wb') as output:
  process=subprocess.Popen(['php','-d','session.save_path='+str(tmp),'-d','auto_prepend_file='+str(tmp/'consume.php'),'-S','127.0.0.1:'+str(port),'-t',str(web)],stdout=output,stderr=output)
  try:
   for attempt in range(100):
    try:
     conn=http.client.HTTPConnection('127.0.0.1',port,timeout=1);conn.request('GET','/api.php?resource=settings');response=conn.getresponse();response.read();conn.close();break
    except OSError:time.sleep(.02)
   else:raise RuntimeError('PHP gateway did not start')
   cases=[('GET','?resource=console&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee',False,401),('GET','?resource=console&vmId[]=bad',True,400),('GET','?resource=schedules',False,401),('GET','?resource=schedules',True,503),('GET','?resource=backups',False,401),('GET','?resource=backups&vmId[]=bad',True,400),('GET','?resource=backups&vmId=../bad',True,400),('GET','?resource=backups',True,503),('GET','?resource=snapshots&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee',False,401),('GET','?resource=snapshots&vmId[]=x',True,400),('GET','?resource=snapshots&vmId=../x',True,400),('GET','?resource=snapshots&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee',True,503),('GET','?resource=vm-ids',False,401),('GET','?resource=vm-ids',True,503),('GET','?resource=settings',False,401),('GET','?resource=execute',True,404),('DELETE','',True,405),('POST','',True,403),('GET','?resource=settings',True,503),('GET','?resource=hardware',True,503),('GET','?resource=networks',False,401),('GET','?resource=networks',True,503),('GET','?resource=history&vmId[]=x',True,400),('GET','?resource=history&before='+('x'*41),True,400),('GET','?resource=history&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee',True,503)]
   cases.extend([('GET','?resource=protection-evidence',False,401),('GET','?resource=protection-evidence',True,503),('GET','?resource=backup-target-test',True,404),('POST','?resource=backup-target-test',True,403)])
   cases.extend([('GET','?resource=maintenance',False,401),('GET','?resource=maintenance',True,503)])
   files='?resource=backup-files&taskId='+('a'*32)
   cases.extend([('GET',files,False,401),('GET',files,True,503),('GET','?resource=backup-files',True,400),('GET','?resource=backup-files&taskId[]=x',True,400),('GET','?resource=backup-files&taskId=../x',True,400)])
   external='?resource=external-backups&targetId='+('a'*32)
   cases.extend([('GET',external,False,401),('GET',external,True,503),('GET','?resource=external-backups',True,400),('GET',external+'&after[]=x',True,400),('GET',external+'&after=../x',True,400),('GET',external+'&vmId=bad',True,400),('GET','?resource=backup-targets',False,401),('GET','?resource=backup-targets',True,503)])
   cases.extend([('GET','?resource=settings-storage',False,401),('GET','?resource=settings-storage',True,503)])
   cases.extend([('GET','?resource=history-status',False,401),('GET','?resource=history-status',True,503)])
   range_query = '?resource=metric-range&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'
   guest_query = '?resource=guest-details&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'
   cases.extend([('GET',range_query+'&window=1h',False,401),('GET',range_query+'&window=24h&source=tail',True,503),('GET',range_query+'&window[]=7d',True,400),('GET',range_query+'&window=7d&source=sql',True,400),('GET',guest_query,False,401),('GET',guest_query,True,503),('GET','?resource=guest-details&vmId[]=x',True,400)])
   disk_query = '?resource=disk-growth&vmId=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'
   cases.extend([('GET',disk_query+'&target=vda',False,401),('GET',disk_query,True,400),('GET',disk_query+'&target[]=vda',True,400),('GET',disk_query+'&target=../vd',True,400),('GET',disk_query+'&target=hdc',True,503)])
   journal_query = '?resource=task-history'
   cases.extend([('GET',journal_query,False,401),('GET',journal_query+'&before=-1',True,400),('GET',journal_query+'&taskId[]=invalid',True,400),('GET',journal_query+'&vmId=bad',True,400),('GET',journal_query+'&before=51',True,503),('GET','?resource=tasks&vmId[]=bad',True,400)])
   for method,path,authenticated,wanted in cases:
    headers={'Cookie':'PHPSESSID=gatewayfixture'} if authenticated else {}
    conn=http.client.HTTPConnection('127.0.0.1',port,timeout=3);conn.request(method,'/api.php'+path,headers=headers);response=conn.getresponse();body=response.read();conn.close()
    assert response.status==wanted,(method,path,response.status,body)
    try: assert isinstance(json.loads(body)['error'],str)
    except Exception: raise AssertionError((method,path,body))
   for token,wanted in [('fixture-token',400),('incorrect',403),('',403)]:
    conn=http.client.HTTPConnection('127.0.0.1',port,timeout=3)
    conn.request('POST','/api.php','csrf_token=fixture-token',headers={'Cookie':'PHPSESSID=gatewayfixture','X-CSRF-Token':'fixture-token','X-Advanced-VM-CSRF':token,'Content-Type':'application/x-www-form-urlencoded'})
    response=conn.getresponse();body=json.loads(response.read());conn.close()
    assert response.status==wanted and body['error']==('Invalid request' if wanted==400 else 'Invalid CSRF token'),(response.status,body)
   conn=http.client.HTTPConnection('127.0.0.1',port,timeout=3)
   conn.request('POST','/api.php?resource=backup-target-test','csrf_token=fixture-token&payload=%7B%7D',headers={'Cookie':'PHPSESSID=gatewayfixture','X-Advanced-VM-CSRF':'fixture-token','Content-Type':'application/x-www-form-urlencoded'})
   response=conn.getresponse();response.read();conn.close()
   assert response.status==503,'Authenticated probe should reach the unavailable fixture daemon'
  finally:process.terminate();process.wait(timeout=5)
code=r"""require $argv[1]; $tests = [[null,'token',false], [[], 'token',false], ['','',false], ['wrong','token',false], ['token','token',true]]; foreach ($tests as [$given,$expected,$wanted]) { if (\AdvancedVM\csrfValid($given,$expected)!==$wanted) {exit(1);} }"""
subprocess.run(['php','-r',code,str(root/'web/include/bootstrap.php')],check=True)
print('PHP authentication, CSRF, method and resource boundary checks passed')

viewer=r"""require $argv[1];$v=\AdvancedVM\viewerURL(['protocol'=>'vnc','port'=>5702],'tower:8443');parse_str(parse_url($v,PHP_URL_QUERY),$q);if(parse_url($v,PHP_URL_PATH)!=='/plugins/dynamix.vm.manager/vnc.html'||$q['host']!=='tower:8443'||$q['path']!=='/wsproxy/5702/'||$q['port']!==''){exit(1);} $s=\AdvancedVM\viewerURL(['protocol'=>'spice','port'=>5902,'name'=>'<script>'],'[::1]');parse_str(parse_url($s,PHP_URL_QUERY),$q);if($q['port']!=='/wsproxy/5902/'||isset($q['vmname'])){exit(1);} foreach ([['ssh',1,'host'],['vnc',0,'host'],['vnc',65536,'host'],['vnc',1,'bad/host'],['vnc',1,'bad@host']] as [$p,$n,$h]){if(\AdvancedVM\viewerURL(['protocol'=>$p,'port'=>$n],$h)!==null){exit(1);}}"""
subprocess.run(['php','-r',viewer,str(root/'web/include/bootstrap.php')],check=True)
