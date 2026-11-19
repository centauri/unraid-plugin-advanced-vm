# SPDX-License-Identifier: GPL-2.0-only
# QEMU-agent acceptance probe for the private, restored Windows test guest only.
param([ValidateSet('init','probe','worker','stop','final')][string]$Action)
$ErrorActionPreference = 'Stop'
$root = 'C:\avm-hardware-acceptance'
$marker = Join-Path $root 'owner.txt'
$owner = 'unraid-advanced-vm-isolated-hardware-test-v1'
$witness = Join-Path $root 'witness.bin'
$payload = Join-Path $root 'io.bin'
$stop = Join-Path $root 'stop'
$counter = Join-Path $root 'counter.txt'
if ($Action -eq 'init') {
    if (Test-Path -LiteralPath $root) { throw 'Acceptance directory already exists' }
    New-Item -ItemType Directory -Path $root | Out-Null
    [IO.File]::WriteAllText($marker, $owner)
    $bytes = New-Object byte[] (64KB)
    for ($i = 0; $i -lt $bytes.Length; $i++) { $bytes[$i] = $i % 251 }
    [IO.File]::WriteAllBytes($witness, $bytes)
}
if (!(Test-Path -LiteralPath $marker) -or [IO.File]::ReadAllText($marker) -ne $owner) { throw 'Not the owned acceptance directory' }
if ($Action -eq 'worker') {
    if (Test-Path -LiteralPath $payload) { throw 'Worker payload already exists' }
    $data = New-Object byte[] (1MB)
    for ($i = 0; $i -lt $data.Length; $i++) { $data[$i] = $i % 251 }
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $expected = ([BitConverter]::ToString($sha.ComputeHash($data))).Replace('-','') } finally { $sha.Dispose() }
    $started = [DateTime]::UtcNow
    $iterations = [long]0
    $stream = [IO.File]::Open($payload,'CreateNew','Write','Read')
    try {
        while (!(Test-Path -LiteralPath $stop) -and ([DateTime]::UtcNow - $started).TotalSeconds -lt 900) {
            $stream.Position = 0
            $stream.Write($data,0,$data.Length)
            $stream.Flush($true)
            $iterations++
            [IO.File]::WriteAllText($counter,[string]$iterations)
            Start-Sleep -Milliseconds 100
        }
    } finally { $stream.Dispose() }
    if (!(Test-Path -LiteralPath $stop) -or $iterations -lt 10) { throw 'Worker timed out or performed too little I/O' }
    $actual = (Get-FileHash -LiteralPath $payload -Algorithm SHA256).Hash
    if ($actual -ne $expected) { throw 'Flushed I/O payload checksum mismatch' }
    $result = [pscustomobject]@{iterations=$iterations; bytesFlushed=[long]$iterations*1MB; expected=$expected; actual=$actual; completed=$true}
    $result | ConvertTo-Json -Compress | Set-Content -LiteralPath (Join-Path $root 'worker.json')
    $result | ConvertTo-Json -Compress
    exit 0
}
if ($Action -eq 'stop') { [IO.File]::WriteAllText($stop,'stop') }
$iterations = [long]0
if (Test-Path -LiteralPath $counter) {
    for ($i=0; $i -lt 20; $i++) {
        $text = [IO.File]::ReadAllText($counter)
        if ([long]::TryParse($text,[ref]$iterations)) { break }
        Start-Sleep -Milliseconds 20
    }
}
$os = Get-CimInstance Win32_OperatingSystem
$product = Get-CimInstance Win32_ComputerSystemProduct
$cpu = @(Get-CimInstance Win32_Processor | Select-Object NumberOfCores,NumberOfLogicalProcessors)
$disk = @(Get-Disk | Where-Object IsBoot | Select-Object SerialNumber,Size,OperationalStatus,HealthStatus)
$result = [ordered]@{os=$os.Caption; build=$os.BuildNumber; boot=$os.LastBootUpTime.ToUniversalTime().ToString('o'); uuid=$product.UUID.ToLower(); witness=(Get-FileHash -LiteralPath $witness -Algorithm SHA256).Hash; iterations=$iterations; cpu=$cpu; bootDisk=$disk}
if ($Action -eq 'final') {
    $worker = Get-Content -LiteralPath (Join-Path $root 'worker.json') -Raw | ConvertFrom-Json
    $actual = (Get-FileHash -LiteralPath $payload -Algorithm SHA256).Hash
    if (!$worker.completed -or $worker.expected -ne $actual) { throw 'Final I/O data verification failed' }
    $result.worker = $worker
}
[pscustomobject]$result | ConvertTo-Json -Depth 5 -Compress
