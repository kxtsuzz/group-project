@echo off
setlocal
chcp 65001 >nul
cd /d "%~dp0" || exit /b 1
echo TaskCloud - Проверка входа с имитацией GitHub, Яндекса и Redis
go test . ./cmd/authserver ./internal/authstate -count=1 -v -run "^(TestDevicePages|TestWebDevice|TestLogoutAllDevices|TestWebOAuth|TestBrowserLogin|TestOneTimeCode|TestDiscovery)$"
if errorlevel 1 (
  echo Проверка не прошла. Сохрани текст ошибки выше.
  if not "%~1"=="--auto" pause
  exit /b 1
)
echo Проверка пройдена.
if not "%~1"=="--auto" pause
exit /b 0
