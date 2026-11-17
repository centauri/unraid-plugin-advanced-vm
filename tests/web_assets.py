#!/usr/bin/env python3
"""Content changes must invalidate assets even when package mtimes stay fixed."""
import os, pathlib, shutil, subprocess, tempfile
root=pathlib.Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as work:
 work=pathlib.Path(work)
 (work/'include').mkdir();(work/'assets').mkdir()
 shutil.copyfile(root/'web/include/bootstrap.php', work/'include/bootstrap.php')
 asset=work/'assets/app.js';asset.write_text('first bundle')
 epoch=1794614400;os.utime(asset,(epoch,epoch))
 def url():
  return subprocess.check_output(['php','-r',r"require $argv[1]; echo \AdvancedVM\asset('app.js');",str(work/'include/bootstrap.php')],text=True)
 first=url(); assert first.startswith('/plugins/unraid-advanced-vm/assets/app.js?v=')
 assert first==url(), 'Unchanged bundle got a new URL'
 asset.write_text('newer bundle');os.utime(asset,(epoch,epoch))
 assert url()!=first, 'Fixed package timestamps caused a stale asset URL'
 code=r"require $argv[1]; try { \AdvancedVM\asset('../include/bootstrap.php'); exit(1); } catch (InvalidArgumentException $e) { exit(0); }"
 subprocess.run(['php','-r',code,str(work/'include/bootstrap.php')],check=True)
for name in ['AdvancedVM.page','AdvancedVMSettings.page']:
 text=(root/'web'/name).read_text()
 assert 'Markdown="false"' in text, 'Native Markdown must not transform app markup'
 assert "\\AdvancedVM\\asset('app.js')" in text and "\\AdvancedVM\\asset('app.css')" in text
assert 'Menu="OtherSettings"' in (root/'web/AdvancedVMSettings.page').read_text()
print('Native page metadata and fixed-mtime asset invalidation checks passed')
