# SPDX-License-Identifier: GPL-2.0-only
# Run only in a disposable Windows guest before and after the selected point.
param($mode)
$ErrorActionPreference = 'Stop'
$p='C:\AvmIncrementalAcceptance'
function Put($name,$value) {
 $f=[System.IO.File]::Open((Join-Path $p $name),'Create','Write','None')
 try { $b=[System.Text.Encoding]::UTF8.GetBytes($value); $f.Write($b,0,$b.Length); $f.Flush($true) } finally { $f.Dispose() }
}
switch ($mode) {
 base { New-Item -ItemType Directory -Path $p -Force -ErrorAction Stop | Out-Null; Put keep stable; Put changed base; Put deleted obsolete }
 change { Put changed selected; Put added new; Remove-Item -LiteralPath (Join-Path $p 'deleted') }
 later { Put changed latest; Put future newer; Remove-Item -LiteralPath (Join-Path $p 'added') }
 verify {
  if ((Get-Content "$p\changed" -Raw) -cne 'selected' -or (Get-Content "$p\keep" -Raw) -cne 'stable' -or (Get-Content "$p\added" -Raw) -cne 'new' -or (Test-Path "$p\deleted") -or (Test-Path "$p\future")) {throw 'Unexpected restored boundary'}
 }
 default { throw 'Unexpected operation' }
}
Write-Output "WINDOWS_FILES_$mode"
