#requires -Version 7.4
param([Parameter(Mandatory)][ValidatePattern('^https://[a-z0-9-]+\.(app\.lhr\.life|ngrok-free\.(app|dev))$')][string]$Origin)
$ErrorActionPreference='Stop'
Set-Location $PSScriptRoot
$d=(Resolve-Path ../local-https).Path
if (!(Test-Path data/postgres.enabled)){throw 'Start the PostgreSQL installation first'}
foreach($port in 18783,18785){
    $listener=Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue
    if($listener){
        $expected=if($port -eq 18783){Join-Path $d 'tunnel-auth.exe'}else{Join-Path $d 'tunnel-web-current.exe'}
        if($listener.Count -ne 1 -or (Get-Process -Id $listener.OwningProcess).Path -ne $expected){throw "Unexpected listener on $port"}
    }
}
function Read-PrivateValue($name){
    [Net.NetworkCredential]::new('',(Get-Content "$d/$name.dpapi" | ConvertTo-SecureString)).Password
}
$pw=Read-PrivateValue pg
$rp=((Get-Content "$d/redis.conf" | Where-Object {$_ -like 'requirepass *'}) -split ' ')[1]
$dsn="host=127.0.0.1 port=56477 user=taskcloud_local password=$pw dbname=postgres sslmode=disable"
$psql="$HOME/TaskCloud-postgres-18.7-audit/pgsql/bin/psql.exe"
$file="$d/tunnel-browser.dpapi"
if(!(Test-Path $file)){
    @{id=[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)).TrimEnd('=').Replace('+','-').Replace('/','_');secret=[Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))} | ConvertTo-Json -Compress | ConvertTo-SecureString -AsPlainText -Force | ConvertFrom-SecureString | Set-Content -LiteralPath $file -Encoding ascii
}
$c=Read-PrivateValue tunnel-browser | ConvertFrom-Json
$id=$c.id
if($id -notmatch '^[a-zA-Z0-9_-]{43}$'){throw 'Invalid web client ID'}
$hash=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($c.secret)))
$old=$env:PGPASSWORD
try{
    $env:PGPASSWORD=$pw
    $row= @"
INSERT INTO oauth_clients(client_id,client_name,client_type,description,redirect_uris,grant_types,allowed_scopes,client_secret_hash)
VALUES ('$id','TaskCloud Tunnel','confidential','Temporary team access',
'["$Origin/login/callback"]',
'["authorization_code","refresh_token","urn:ietf:params:oauth:grant-type:device_code","urn:ietf:params:oauth:grant-type:token-exchange"]',
'["core:read:write"]',decode('$hash','hex'))
ON CONFLICT(client_id) DO UPDATE SET redirect_uris=excluded.redirect_uris,active=true
WHERE oauth_clients.client_secret_hash=excluded.client_secret_hash AND oauth_clients.client_name='TaskCloud Tunnel'
RETURNING client_name;
"@ | & $psql -XAtq -v ON_ERROR_STOP=1 -U taskcloud_local -h 127.0.0.1 -p 56477 -d postgres
    if($LASTEXITCODE -or $row -ne 'TaskCloud Tunnel'){throw 'Registration failed'}
}finally{$env:PGPASSWORD=$old}
$auth=@{TASKCLOUD_AUTH_DATABASE_URL=$dsn;TASKCLOUD_AUTH_ISSUER=$Origin;TASKCLOUD_AUTH_ADDR='127.0.0.1:18783';TASKCLOUD_DEVICE_REDIS_URL="redis://:${rp}@127.0.0.1:16379/0";TASKCLOUD_LOCAL_CALLBACK='0'}
foreach($name in 'github','yandex'){
    $path="data/$name.json"
    if(Test-Path "data/tunnel-$name.json"){$path="data/tunnel-$name.json"}
    $creds=Get-Content $path -Raw | ConvertFrom-Json
    if(!$creds.ClientID -or !$creds.ClientSecret){throw "Missing $name credentials"}
    $auth["TASKCLOUD_$($name.ToUpper())_CLIENT_ID"]=$creds.ClientID
    $auth["TASKCLOUD_$($name.ToUpper())_CLIENT_SECRET"]=$creds.ClientSecret
}
$web=@{TASKCLOUD_WEB_REDIS_URL="redis://:${rp}@127.0.0.1:16379/1";TASKCLOUD_RESOURCE_ISSUER=$Origin;TASKCLOUD_RESOURCE_AUTH_DSN=$dsn;TASKCLOUD_WEB_CLIENT_ID=$id;TASKCLOUD_WEB_CLIENT_SECRET=$c.secret;TASKCLOUD_PORT='18785';TASKCLOUD_WORKSPACE='postgres';TASKCLOUD_TUNNEL='1'}
foreach($part in 'auth','web'){
    $port=if($part -eq 'auth'){18783}else{18785}
    if(Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue){continue}
    $vars=if($part -eq 'auth'){$auth}else{$web}
    $log="$d/tunnel-$part-$([guid]::NewGuid().ToString('N')).err"
    $exe=if($part -eq 'web'){"$d/tunnel-web-current.exe"}else{"$d/tunnel-auth.exe"}
    $p=Start-Process -FilePath $exe -WorkingDirectory $PSScriptRoot -WindowStyle Hidden -Environment $vars -PassThru -RedirectStandardError $log
    Start-Sleep 2
    if($p.HasExited){throw "Check $log"}
    "$part PID $($p.Id)"
}
"$Origin/login"
