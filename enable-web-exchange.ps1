#requires -Version 7.4
# Enable WEB-07.1 for the existing local web client only.
$ErrorActionPreference = 'Stop'
$d = (Resolve-Path "$PSScriptRoot/../local-https").Path
$psql = "$HOME/TaskCloud-postgres-18.7-audit/pgsql/bin/psql.exe"
$id = ([Net.NetworkCredential]::new('',(Get-Content "$d/web.dpapi" | ConvertTo-SecureString)).Password | ConvertFrom-Json).id
if ($id -notmatch '^[a-zA-Z0-9_-]+$') { throw 'Invalid local client identifier' }
$old = $env:PGPASSWORD
try {
    $env:PGPASSWORD = [Net.NetworkCredential]::new('',(Get-Content "$d/pg.dpapi" | ConvertTo-SecureString)).Password
    $grant = 'urn:ietf:params:oauth:grant-type:token-exchange'
    $result = @"
UPDATE oauth_clients SET grant_types=grant_types || jsonb_build_array('$grant'::text), updated_at=clock_timestamp()
 WHERE client_id='$id' AND active AND client_type='confidential' AND NOT (grant_types ? '$grant');
SELECT grant_types ? '$grant' FROM oauth_clients WHERE client_id='$id' AND active AND client_type='confidential';
"@ | & $psql -XAtq -v ON_ERROR_STOP=1 -U taskcloud_local -h 127.0.0.1 -p 56477 -d postgres
    if ($LASTEXITCODE -or $result -ne 't') { throw 'Web client registration failed' }
    Write-Output 'Web token exchange enabled'
} finally { $env:PGPASSWORD = $old }
