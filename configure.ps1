param([Parameter(Mandatory)][ValidateSet("github","yandex")][string]$Provider)
$ErrorActionPreference = 'Stop'
$folder = Join-Path $PSScriptRoot 'data'
New-Item -ItemType Directory -Force -Path $folder | Out-Null
$file = Join-Path $folder "$Provider.json"
if (Test-Path -LiteralPath $file) { throw 'Configuration already exists' }
$clientID = (Read-Host "$Provider Client ID").Trim()
$secret = Read-Host "$Provider Client secret" -AsSecureString
if (!$clientID -or !$secret.Length) { throw 'Both fields are required' }
$settings = @{
  ClientID = $clientID
  ClientSecret = [Net.NetworkCredential]::new('', $secret).Password.Trim()
}
[IO.File]::WriteAllText($file, ($settings | ConvertTo-Json), [Text.UTF8Encoding]::new($false))
Write-Host 'Open http://127.0.0.1:8787/login'
