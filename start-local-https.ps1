#requires -Version 7.4
# Start the existing private Windows environment. Never stop an unrelated process.
Set-Location $PSScriptRoot
$ErrorActionPreference="Stop";$d=(Resolve-Path ../local-https).Path; $bin="$HOME\TaskCloud-postgres-18.7-audit\pgsql\bin"; $redis=(Get-ChildItem "$d/redis" -Recurse -Filter redis-server.exe).FullName;
function Test-CloudListener([int]$port,[string]$path){
 $listeners=@(Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue)
 if(!$listeners.Count){return $false}
 if($listeners.Count -ne 1 -or $listeners[0].LocalAddress -ne '127.0.0.1' -or (Get-Process -Id $listeners[0].OwningProcess).Path -ne $path){throw "Unexpected listener on port $port"}
 return $true
}
if(!(Test-CloudListener 56477 "$bin\postgres.exe")){
 & "$bin\pg_ctl.exe" -D "$d\db" -l "$d\postgres.log" -o "-h 127.0.0.1 -p 56477" -w -t 25 start
 if($LASTEXITCODE){throw 'PostgreSQL start failed'}
}
if(!(Test-CloudListener 16379 $redis)){
 $p=Start-Process $redis -ArgumentList redis.conf -WorkingDirectory $d -WindowStyle Hidden -PassThru
 Start-Sleep 2
 if($p.HasExited){throw "Redis start failed"}
}
$pw=[Net.NetworkCredential]::new('',(Get-Content "$d/pg.dpapi" | ConvertTo-SecureString)).Password
$dsn="host=127.0.0.1 port=56477 user=taskcloud_local password=$pw dbname=postgres sslmode=disable"
$rp=((Get-Content "$d/redis.conf" | Where-Object {$_ -like 'requirepass *'}) -split ' ')[1]
$issuer="https://127.0.0.1:9443"
function Start-CloudPart($part,$extra) {
 $stamp=[guid]::NewGuid().ToString('N')
 $p=Start-Process -FilePath "$d/$part.exe" -WorkingDirectory (Get-Location).Path -WindowStyle Hidden -Environment $extra -PassThru -RedirectStandardError "$d/$part-$stamp.err" -RedirectStandardOutput "$d/$part-$stamp.out"
 Start-Sleep 2
 if($p.HasExited){Get-Content "$d/$part-$stamp.err" -Tail 4;throw "$part failed"}
 "$part $($p.Id)"
}

if(!(Test-CloudListener 8791 "$d\auth.exe")){
$a=@{TASKCLOUD_AUTH_DATABASE_URL=$dsn;TASKCLOUD_AUTH_ISSUER=$issuer;TASKCLOUD_AUTH_ADDR='127.0.0.1:8791';TASKCLOUD_DEVICE_REDIS_URL="redis://:${rp}@127.0.0.1:16379/0";TASKCLOUD_LOCAL_CALLBACK="1"}
foreach($name in 'github','yandex'){
 $cred=Get-Content "data/$name.json" -Raw | ConvertFrom-Json
 if(!$cred.ClientID -or !$cred.ClientSecret){throw "missing $name"}
 $a["TASKCLOUD_$($name.ToUpper())_CLIENT_ID"]=$cred.ClientID
 $a["TASKCLOUD_$($name.ToUpper())_CLIENT_SECRET"]=$cred.ClientSecret
}
Start-CloudPart auth $a
}
if(!(Test-CloudListener 8790 "$d\web.exe")){
$client=[Net.NetworkCredential]::new('',(Get-Content "$d/web.dpapi" | ConvertTo-SecureString)).Password | ConvertFrom-Json
$webEnv=@{TASKCLOUD_WEB_REDIS_URL="redis://:${rp}@127.0.0.1:16379/1";TASKCLOUD_RESOURCE_ISSUER=$issuer;TASKCLOUD_RESOURCE_AUTH_DSN=$dsn;TASKCLOUD_WEB_CLIENT_ID=$client.id;TASKCLOUD_WEB_CLIENT_SECRET=$client.secret;TASKCLOUD_PORT='8790'}
if(Test-Path data/postgres.enabled){$webEnv.TASKCLOUD_WORKSPACE='postgres'}
Start-CloudPart web $webEnv
}
$https=Test-CloudListener 9443 "$d\gateway.exe"
$callback=Test-CloudListener 8787 "$d\gateway.exe"
if($https -ne $callback){throw 'Incomplete gateway configuration'}
if(!$https){
$p=Start-Process "$d/gateway.exe" -ArgumentList @('site.pem','site.key') -WorkingDirectory $d -WindowStyle Hidden -Environment @{TASKCLOUD_LOCAL_CALLBACK='1'} -PassThru -RedirectStandardError "$d/gateway-$([guid]::NewGuid().ToString('N')).err"
Start-Sleep 1
"gateway $($p.Id)"
if($p.HasExited){throw "gateway failed"}
}
if((Invoke-WebRequest "$issuer/login").StatusCode -ne 200){throw 'Web login unavailable'}
if((Invoke-RestMethod "$issuer/.well-known/oauth-authorization-server").issuer -ne $issuer){throw 'Invalid issuer'}
Write-Output "$issuer/login"
