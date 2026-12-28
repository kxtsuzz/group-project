#requires -Version 7.4
# Register the local MCP client once. The existing Windows login owns both DPAPI files.
$ErrorActionPreference = 'Stop'
$d = (Resolve-Path "$PSScriptRoot/../../local-https").Path
$target = Join-Path $d 'mcp-client.dpapi'
$psql = "$HOME/TaskCloud-postgres-18.7-audit/pgsql/bin/psql.exe"
function Read-PrivateValue($path) {
    return [Net.NetworkCredential]::new('', (Get-Content -LiteralPath $path | ConvertTo-SecureString)).Password
}
if (Test-Path $target) {
    $client = Read-PrivateValue $target | ConvertFrom-Json
    $id = $client.id
    $secret = $client.secret
} else {
    $id = [guid]::NewGuid().ToString('N')
    $secret = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
    @{id=$id;secret=$secret} | ConvertTo-Json -Compress | ConvertTo-SecureString -AsPlainText -Force | ConvertFrom-SecureString | Set-Content -LiteralPath $target -Encoding ascii
}
if ($id -notmatch '^[a-f0-9]{32}$') { throw 'Invalid client ID' }
$hash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($secret)))
$previous = $env:PGPASSWORD
try {
    $env:PGPASSWORD = Read-PrivateValue "$d/pg.dpapi"
    $result = @"
INSERT INTO oauth_clients(client_id,client_name,client_type,description,redirect_uris,grant_types,allowed_scopes,client_secret_hash)
VALUES ('$id','TaskCloud MCP','confidential','Private device login',
'["https://127.0.0.1:9443/login/device"]',
'["urn:ietf:params:oauth:grant-type:device_code","refresh_token","authorization_code","urn:ietf:params:oauth:grant-type:token-exchange"]',
'["core:read:write"]',decode('$hash','hex'))
ON CONFLICT (client_id) DO UPDATE SET redirect_uris=excluded.redirect_uris, grant_types=excluded.grant_types
WHERE oauth_clients.client_secret_hash=excluded.client_secret_hash AND oauth_clients.client_name='TaskCloud MCP'
RETURNING client_name;
"@ | & $psql -X -qAt -v ON_ERROR_STOP=1 -U taskcloud_local -h 127.0.0.1 -p 56477 -d postgres
    if ($LASTEXITCODE -or $result -ne 'TaskCloud MCP') { throw 'Check MCP registration' }
    Write-Output 'TaskCloud MCP registered'
} finally { $env:PGPASSWORD = $previous }
