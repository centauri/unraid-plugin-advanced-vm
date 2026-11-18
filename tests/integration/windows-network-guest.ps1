# SPDX-License-Identifier: GPL-2.0-only
# Acceptance only, invoked through the isolated restored guest's QEMU agent.
param([ValidateSet('baseline','check')][string]$Action,
      [string]$ExpectedIP, [string]$Peer, [string]$Proof, [string]$PreviousIP)
$ErrorActionPreference = 'Stop'
$testMAC = '52-54-00-42-18-33'
$os = Get-CimInstance Win32_OperatingSystem
$boot = $os.LastBootUpTime.ToUniversalTime().ToString('o')
if ($Action -eq 'baseline') {
    if (@(Get-NetAdapter | Where-Object MacAddress -eq $testMAC).Count -ne 0) {
        throw 'The test adapter must be absent before hotplug'
    }
    [PSCustomObject]@{os=$os.Caption; build=$os.BuildNumber; boot=$boot;
        adapters=@(Get-NetAdapter | Select-Object Name,MacAddress,InterfaceDescription,Status)} | ConvertTo-Json -Depth 4 -Compress
    exit 0
}
if ($ExpectedIP -notmatch '^198\.18\.(0|10|23|77)\.100$' -or
    $Peer -notmatch '^198\.18\.(0|10|23|77)\.1$' -or $Proof -notmatch '^avm-[a-z0-9-]+$') {
    throw 'Expected an isolated acceptance endpoint'
}
$ready=$false
for ($i=0; $i -lt 90; $i++) {
    $adapters=@(Get-NetAdapter | Where-Object MacAddress -eq $testMAC)
    if ($adapters.Count -eq 1 -and $adapters[0].Status -eq 'Up') {
        $adapter=$adapters[0];$index=$adapter.InterfaceIndex
        $addresses=@(Get-NetIPAddress -InterfaceIndex $index -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object AddressState -eq 'Preferred')
        if (@($addresses | Where-Object IPAddress -eq $ExpectedIP).Count -eq 1) {$ready=$true;break}
    }
    Start-Sleep -Seconds 1
}
if (-not $ready) {
    throw ('The connected adapter did not acquire the expected DHCP address; adapters='+($adapters|ConvertTo-Json -Depth 2 -Compress)+' addresses='+($addresses|ConvertTo-Json -Depth 2 -Compress))
}
if ((Get-NetIPInterface -InterfaceIndex $index -AddressFamily IPv4).Dhcp -ne 'Enabled') {throw 'The new interface did not use automatic DHCP'}
if ($PreviousIP -and $PreviousIP -ne $ExpectedIP -and @($addresses | Where-Object IPAddress -eq $PreviousIP).Count) {throw 'Previous DHCP address remains preferred'}
$cim=@(Get-CimInstance Win32_NetworkAdapter | Where-Object {($_.MACAddress -replace ':','-') -eq $testMAC -and $_.NetEnabled})
if ($cim.Count -ne 1 -or $cim[0].ConfigManagerErrorCode -ne 0) {throw 'Windows device is missing or reports a driver error'}
$driver=Get-CimInstance Win32_PnPSignedDriver | Where-Object DeviceID -eq $cim[0].PNPDeviceID
if (-not $driver -or $cim[0].PNPDeviceID -notmatch '^PCI\\VEN_1AF4') {throw 'Expected a working VirtIO PCI network driver'}
$tcp=New-Object Net.Sockets.TcpClient
try {
    $tcp.Client.Bind([Net.IPEndPoint]::new([Net.IPAddress]::Parse($ExpectedIP),0))
    if (-not $tcp.ConnectAsync($Peer,8080).Wait(5000)) {throw 'Bound TCP connection timed out'}
    $stream=$tcp.GetStream();$stream.ReadTimeout=5000;$stream.WriteTimeout=5000
    $request=[Text.Encoding]::ASCII.GetBytes("GET /proof HTTP/1.0`r`nHost: $Peer`r`nConnection: close`r`n`r`n")
    $stream.Write($request,0,$request.Length)
    $reader=[IO.StreamReader]::new($stream)
    $reply=$reader.ReadToEnd()
    if ($reply -notmatch '^HTTP/1\.[01] 200 ' -or ($reply -split "`r`n`r`n",2)[1].Trim() -ne $Proof) {throw 'Unexpected network peer response'}
} finally { $tcp.Dispose() }
& "$env:SystemRoot\System32\ping.exe" -4 -S $ExpectedIP -n 2 -w 2000 $Peer | Out-Null
if ($LASTEXITCODE -ne 0) {throw 'Source-bound ICMP traffic failed'}
[PSCustomObject]@{boot=$boot;mac=$testMAC;name=$adapter.Name;status=[string]$adapter.Status;
    ip=$ExpectedIP;dhcp='Enabled';guid=[string]$adapter.InterfaceGuid;device=$cim[0].PNPDeviceID;
    driver=$driver.DriverVersion;provider=$driver.DriverProviderName;peer=$Peer;proof=$Proof;
    http='verified';icmp='verified';waitSeconds=$i} | ConvertTo-Json -Compress
