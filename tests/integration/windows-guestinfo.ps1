# SPDX-License-Identifier: GPL-2.0-only
# Lab-only script. The harness substitutes the validated isolated adapter MAC.
param([ValidateSet('prepare','read','remove')][string]$Action)
$ErrorActionPreference = 'Stop'
$adapter = @(Get-NetAdapter | Where-Object { $_.MacAddress -eq 'LAB-ADAPTER-MAC' })
if ($adapter.Count -ne 1) { throw 'Expected exactly one matching network adapter' }
$index = $adapter[0].InterfaceIndex
$testAddresses = @{'192.0.2.42' = 24; '2001:db8::42' = 64}
if ($Action -eq 'prepare') {
    $binding = Get-NetAdapterBinding -Name $adapter[0].Name -ComponentID ms_tcpip6
    if (-not $binding.Enabled) {
        Enable-NetAdapterBinding -Name $adapter[0].Name -ComponentID ms_tcpip6 | Out-Null
    }
    foreach ($ip in $testAddresses.Keys) {
        $existing = Get-NetIPAddress -InterfaceIndex $index -ErrorAction Stop | Where-Object IPAddress -eq $ip
        if (-not $existing) {
            New-NetIPAddress -InterfaceIndex $index -IPAddress $ip -PrefixLength $testAddresses[$ip] -PolicyStore ActiveStore | Out-Null
        }
    }
    for ($i=0; $i -lt 20; $i++) {
        $ready = @(Get-NetIPAddress -InterfaceIndex $index -AddressState Preferred | Where-Object { $testAddresses.ContainsKey($_.IPAddress) })
        if ($ready.Count -eq 2) { break }
        Start-Sleep -Seconds 1
    }
    if ($ready.Count -ne 2) { throw 'Both lab addresses must be preferred' }
}
if ($Action -eq 'remove') {
    foreach ($ip in $testAddresses.Keys) {
        Remove-NetIPAddress -InterfaceIndex $index -IPAddress $ip -PolicyStore ActiveStore -Confirm:$false
    }
}
$addresses = @(Get-NetIPAddress -InterfaceIndex $index -PolicyStore ActiveStore | ForEach-Object {
    $ip = ($_.IPAddress -split '%')[0]
    if ($ip -ne '0.0.0.0' -and $ip -ne '::' -and -not [Net.IPAddress]::IsLoopback([Net.IPAddress]$ip)) {
        ([Net.IPAddress]::Parse($ip).ToString().ToLowerInvariant()) + '/' + $_.PrefixLength
    }
} | Sort-Object -Unique)
$hostName = (& "$env:SystemRoot\System32\hostname.exe").Trim()
$properties = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties()
[PSCustomObject]@{hostname=$hostName; dnsHost=$properties.HostName; domain=$properties.DomainName;
    adapter=$adapter[0].Name; addresses=$addresses} | ConvertTo-Json -Compress
