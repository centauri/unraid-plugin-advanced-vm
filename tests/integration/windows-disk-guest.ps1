# SPDX-License-Identifier: GPL-2.0-only
# Executed through QEMU guest agent inside the disposable Windows guest.
param([string]$Action)
$ErrorActionPreference = 'Stop'
if ($Action -notmatch '^(absent|write|read)(raw|qcow)$') { throw 'Unknown test phase' }
$phase = $Matches[1]
$format = $Matches[2]
$size = if ($format -eq 'raw') { 112MB } else { 144MB }
$label = "AVM-$format"
for ($i = 0; $i -lt 15; $i++) {
    Update-HostStorageCache
    $found = @(Get-Disk | Where-Object Size -eq $size)
    if (($phase -eq 'absent' -and $found.Count -eq 0) -or ($phase -ne 'absent' -and $found.Count -eq 1)) { break }
    Start-Sleep -Seconds 1
}
if ($phase -eq 'absent') {
    if ($found.Count -ne 0) { throw 'Windows still lists the test disk' }
    Write-Output 'absent'
    return
}
if ($found.Count -ne 1 -or $found[0].IsBoot -or $found[0].IsSystem) { throw 'Test disk identity is ambiguous' }
$d = $found[0]
if ($d.IsOffline) { $d | Set-Disk -IsOffline $false }
if ($phase -eq 'write') {
    if ($d.PartitionStyle -ne 'RAW' -or $d.IsReadOnly) { throw 'Expected a fresh writable test disk' }
    Initialize-Disk -Number $d.Number -PartitionStyle GPT
    $part = New-Partition -DiskNumber $d.Number -UseMaximumSize -AssignDriveLetter
    $vol = $part | Format-Volume -FileSystem NTFS -NewFileSystemLabel $label -Confirm:$false -Force
} else {
    $volumes = @(Get-Partition -DiskNumber $d.Number | Get-Volume | Where-Object FileSystemLabel -eq $label)
    if ($volumes.Count -ne 1) { throw 'Test NTFS volume is missing' }
    $vol = $volumes[0]
}
if (!$vol.DriveLetter) { throw 'Test volume has no drive letter' }
$file = "$($vol.DriveLetter):\avm-payload.bin"
if ($phase -eq 'write') {
    $bytes = New-Object byte[] (1MB)
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $stream = [IO.File]::Open($file,'CreateNew','Write','None')
    try { $stream.Write($bytes,0,$bytes.Length); $stream.Flush($true) } finally { $stream.Dispose() }
}
$hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
if ((Get-Item -LiteralPath $file).Length -ne 1MB) { throw 'Unexpected test file size' }
Set-Disk -Number $d.Number -IsOffline $true
$offline = Get-Disk -Number $d.Number
if (!$offline.IsOffline) { throw 'Windows did not offline the test disk' }
[pscustomobject]@{ hash=$hash; diskGuid=$offline.Guid; size=$d.Size; label=$label } | ConvertTo-Json -Compress
