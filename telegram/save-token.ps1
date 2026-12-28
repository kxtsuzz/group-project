#requires -Version 7.4
$ErrorActionPreference = 'Stop'
$dir = (Resolve-Path "$PSScriptRoot/../../local-https").Path
$target = Join-Path $dir 'telegram.dpapi'
if (Test-Path $target) { throw 'Токен уже настроен.' }
$Host.UI.RawUI.WindowTitle = 'TaskCloud — настройка Telegram'
Write-Host 'TaskCloud | Telegram'
Write-Host 'Вставь токен от @BotFather и нажми Enter. Символы скрыты.'
do {
    $value = Read-Host 'Токен' -AsSecureString
    $token = [Net.NetworkCredential]::new('', $value).Password.Trim()
    if ($token -match '^[0-9]{5,20}:[A-Za-z0-9_-]{25,100}$') {
        $client = [Net.Http.HttpClient]::new([Net.Http.HttpClientHandler]@{AllowAutoRedirect=$false})
        try {
            $bot = $client.GetStringAsync("https://api.telegram.org/bot$token/getMe").GetAwaiter().GetResult() | ConvertFrom-Json
            if ($bot.ok -and $bot.result.is_bot) {
                $token | ConvertTo-SecureString -AsPlainText -Force | ConvertFrom-SecureString | Set-Content -LiteralPath $target -Encoding ascii
                Write-Host "Подключён @$($bot.result.username). Токен зашифрован средствами Windows."
                Start-Sleep 3
                break
            }
        } catch { Write-Host 'Не удалось проверить токен через Telegram.' }
        finally { $client.Dispose() }
    }
    Write-Host 'Проверь токен и попробуй ещё раз.'
} while ($true)
