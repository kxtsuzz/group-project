#requires -Version 7.4
param([Parameter(Mandatory)][ValidatePattern('^https://[a-z0-9-]+\.ngrok-free\.(dev|app)$')][string]$Origin)
$ErrorActionPreference='Stop'
$d=(Resolve-Path "$PSScriptRoot/../local-https").Path
$key=(Resolve-Path "$d/ngrok-taskcloud").Path
$hosts=(Resolve-Path "$d/ngrok-hosts").Path
& "$PSScriptRoot/start-local-https.ps1"
& "$PSScriptRoot/start-tunnel-site.ps1" -Origin $Origin
if (!(Get-CimInstance Win32_Process -Filter "Name='ssh.exe'" | Where-Object { $_.CommandLine -and $_.CommandLine.Replace('/','\').Contains($key) -and $_.CommandLine.Contains('443:127.0.0.1:18785') })) {
    $log="$d/ngrok-$([guid]::NewGuid())"
    $p=Start-Process ssh.exe -WindowStyle Hidden -ArgumentList "-T -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=`"$hosts`" -o ServerAliveInterval=20 -i `"$key`" -R 443:127.0.0.1:18785 v2@connect.eu.ngrok-agent.com http" -PassThru -RedirectStandardOutput "$log.out" -RedirectStandardError "$log.err"
    Start-Sleep 5
    if ($p.HasExited) {throw "SSH stopped. Check $log.err"}
}
$page=Invoke-WebRequest "$Origin/login" -Headers @{'ngrok-skip-browser-warning'='1'} -TimeoutSec 20
if ($page.Content -notmatch 'TaskCloud') {throw 'Unexpected login page'}
Write-Output "TaskCloud online $Origin/login"
