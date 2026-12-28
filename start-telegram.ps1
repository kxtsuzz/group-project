#requires -Version 7.4
param([string]$Python = "$HOME/TaskCloud-MCP-SDK-2.4.1/venv/Scripts/python.exe")
$ErrorActionPreference = 'Stop'
$d = (Resolve-Path "$PSScriptRoot/../local-https").Path
$entry = (Resolve-Path "$PSScriptRoot/telegram/bot.py").Path
if (Get-CimInstance Win32_Process -Filter "Name='python.exe'" | Where-Object { $_.CommandLine -like "*$entry*" }) {
    Write-Output 'TaskCloud Telegram уже запущен.'
    return
}
function Read-LocalSecret($name) {
    $value = Get-Content -LiteralPath "$d/$name.dpapi" | ConvertTo-SecureString
    return [Net.NetworkCredential]::new('', $value).Password
}
$client = Read-LocalSecret 'telegram-client' | ConvertFrom-Json
$vars = @{
    TASKCLOUD_TG_ORIGIN = 'https://127.0.0.1:9443'
    TASKCLOUD_BOT_TOKEN = Read-LocalSecret 'telegram'
    TASKCLOUD_TG_DIR = $d
    TASKCLOUD_TG_ID = $client.id
    TASKCLOUD_TG_SECRET = $client.secret
}
$ownerFile = "$d/telegram-admin.id"
if (Test-Path -LiteralPath $ownerFile) {
    $owner = (Get-Content -LiteralPath $ownerFile -Raw).Trim()
    if ($owner -notmatch '^[1-9][0-9]{0,18}$') { throw 'Неверный Telegram ID' }
    $vars.TASKCLOUD_TG_ADMIN_ID = $owner
}
$log = "$d/bot-" + [guid]::NewGuid().ToString('N')
$p = Start-Process -FilePath $Python -ArgumentList "-B `"$entry`"" -WorkingDirectory $d -Environment $vars -WindowStyle Hidden -PassThru -RedirectStandardOutput "$log.out" -RedirectStandardError "$log.err"
for ($i=0; $i -lt 30; $i++) {
    Start-Sleep 1
    if ($p.HasExited) { throw 'Не удалось запустить бота. Проверь настройки Telegram.' }
    $line = Get-Content "$log.out" -First 1
    if ($line -like 'Ready @*') { Write-Output "$line PID $($p.Id)"; return }
}
throw 'Бот ещё не подтвердил подключение. Проверь сетевой доступ к Telegram.'
