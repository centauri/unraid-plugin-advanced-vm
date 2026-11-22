# SPDX-License-Identifier: GPL-2.0-only
# Isolated Windows fixture with a blank dedicated data disk.
param($action)
$ErrorActionPreference='Stop'
$proofDir='C:\AVMRecoveryAcceptance'
function TestContent($path) {
 if ((Get-Content -LiteralPath $path -Raw) -cne 'backup-file-state') { throw 'Default stream mismatch' }
 if ((Get-Content -LiteralPath $path -Stream proof -Raw) -cne 'alternate-state') { throw 'Alternate stream mismatch' }
 $expected=Get-Content "$proofDir\expected-sddl" -Raw
 if ((Get-Acl -LiteralPath $path).Sddl -cne $expected) {throw 'Windows security descriptor mismatch'}
}
$disk=@(Get-Disk | Where-Object {$_.SerialNumber -like '*AVMFILELAB*' -and !$_.IsBoot -and !$_.IsSystem -and $_.Size -eq 268435456})
if($action -eq 'verify'){
 Update-HostStorageCache
 $media=@(Get-Disk | Where-Object {$_.SerialNumber -like '*AVMCARRIER*' -and !$_.IsBoot -and !$_.IsSystem})
 if($media.Count -ne 1){throw 'Carrier disk not found'}
 if($media[0].IsOffline){Set-Disk -Number $media[0].Number -IsOffline $false}
 $part=Get-Partition -DiskNumber $media[0].Number -PartitionNumber 1
 if(!$part.DriveLetter){Add-PartitionAccessPath -DiskNumber $media[0].Number -PartitionNumber 1 -AssignDriveLetter}
 $cd=@(Get-Volume -FileSystemLabel AVMRECOVERY)
 if($cd.Count -ne 1){throw 'Missing read-only recovery media'}
 $image="$proofDir\recovery.vhdx"
 Copy-Item -LiteralPath ($cd[0].DriveLetter+':\recovery.vhdx') -Destination $image -ErrorAction Stop
 $disk=@(Mount-DiskImage -ImagePath $image -Access ReadOnly -NoDriveLetter -PassThru | Get-Disk)
}
if ($disk.Count -ne 1) {throw 'Dedicated 256 MiB lab disk not found'}
$d=$disk[0]
if ($action -eq 'prepare') {
 if ($d.PartitionStyle -ne 'RAW' -or $d.IsReadOnly -or (Test-Path $proofDir) -or (Test-Path 'R:\')) {throw 'Fixture is not fresh'}
 New-Item -ItemType Directory $proofDir|Out-Null
 if($d.IsOffline){Set-Disk -Number $d.Number -IsOffline $false}
 Initialize-Disk -Number $d.Number -PartitionStyle GPT
 $part=New-Partition -DiskNumber $d.Number -UseMaximumSize -DriveLetter R
 Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel AVMFILELAB -Confirm:$false|Out-Null
 New-Item -ItemType Directory R:\evidence|Out-Null
 $file='R:\evidence\proof.txt'
 [IO.File]::WriteAllText($file,'backup-file-state')
 Set-Content -LiteralPath $file -Stream proof -Value 'alternate-state' -NoNewline
 $acl=Get-Acl $file
 $sid=New-Object Security.Principal.SecurityIdentifier('S-1-5-32-545')
 $acl.SetAccessRuleProtection($true,$true)
 $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($sid,'ReadAndExecute','Allow')))
 Set-Acl $file $acl
 [IO.File]::WriteAllText("$proofDir\expected-sddl",(Get-Acl $file).Sddl)
 $v=Get-WmiObject -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -Class Win32_EncryptableVolume -Filter "DriveLetter='R:'"
 if($null -eq $v){throw 'Missing encryption provider'}
 $kp=$v.ProtectKeyWithNumericalPassword('AVM lab recovery',$null)
 if($kp.ReturnValue -ne 0){throw 'Recovery protector setup failed'}
 $secret=$v.GetKeyProtectorNumericalPassword($kp.VolumeKeyProtectorID)
 if($secret.ReturnValue -ne 0){throw 'Recovery protector readback failed'}
 [IO.File]::WriteAllText("$proofDir\key",$secret.NumericalPassword)
 if($v.Encrypt(7,0).ReturnValue -ne 0){throw 'Encryption failed'}
 for($i=0;$i -lt 180;$i++){if($v.GetConversionStatus(0).ConversionStatus -eq 1){break};Start-Sleep 1}
 if ($v.GetConversionStatus(0).ConversionStatus -ne 1){throw 'Encryption incomplete'}
 TestContent $file
 if($v.Lock($true).ReturnValue -ne 0){throw 'Lock failed'}
} elseif ($action -eq 'verify') {
 if(!$d.IsReadOnly){throw 'Restored disk must be read-only'}
 if($d.IsOffline){Set-Disk -Number $d.Number -IsOffline $false}
 $part=@(Get-Partition -DiskNumber $d.Number|Where-Object {$_.Size -gt 100MB})
 if($part.Count -ne 1){throw 'Unexpected recovered partition layout'}
 if(!$part[0].DriveLetter){ Add-PartitionAccessPath -DiskNumber $d.Number -PartitionNumber $part[0].PartitionNumber -AssignDriveLetter }
 $letter=(Get-Partition -DiskNumber $d.Number -PartitionNumber $part[0].PartitionNumber).DriveLetter
 $v=Get-WmiObject -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -Class Win32_EncryptableVolume -Filter ("DriveLetter='"+$letter+":'")
 if(!$v -or $v.GetLockStatus().LockStatus -ne 1){throw 'Recovered volume must start locked'}
 if($v.UnlockWithNumericalPassword([IO.File]::ReadAllText("$proofDir\key")).ReturnValue -ne 0){throw 'Recovered volume did not unlock'}
 $src=$letter+':\evidence'
 TestContent "$src\proof.txt"
 $dest="$proofDir\copied"
 if(Test-Path $dest){throw 'Destination must be new'}
 & robocopy.exe $src $dest proof.txt /COPYALL /B /R:0 /W:0 /XJ |Out-Null
 if($LASTEXITCODE -ge 8){throw 'NTFS file export failed'}
 TestContent "$dest\proof.txt"
 Dismount-DiskImage -ImagePath $image
} else {throw 'Unexpected guest operation'}
"WINDOWS_NTFS_$action"
