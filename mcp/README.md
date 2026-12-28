# TaskCloud MCP (C++17, Windows)

## Вход по коду устройства на локальном компьютере

Запусти локальный TaskCloud с HTTPS на 127.0.0.1:9443. Для этого варианта нужен
PowerShell 7.4 и Python с pywin32 и PyJWT с поддержкой cryptography, как у Telegram.
Собери сервер по инструкции ниже и положи копию под именем
`../taskcloud-mcp-fields.exe` относительно корня app. В существующей установке из app выполни

    $python = "$HOME/TaskCloud-MCP-SDK-2.4.1/venv/Scripts/python.exe"
    ./mcp/register-local.ps1
    & $python -B mcp/local.py --login
    & $python -B mcp/local.py --check

Регистрация нужна один раз. Введи код на https://127.0.0.1:9443/login/device,
проверь название TaskCloud MCP и подтверди вход. Проверка читает список проектов
без вывода содержимого. Для подключения по stdio укажи полный путь к Python
как команду, а отдельными аргументами передай `-B` и абсолютный путь к
`app/mcp/local.py`. Токены в настройках клиента не нужны.

Данные входа защищены Windows DPAPI в папке local-https рядом с app.
При истечении токена запускатель обновляет сессию перед очередным запросом.
После выхода со всех устройств повтори вход и перезапусти подключение MCP.
Для одного профиля Windows используй один запущенный экземпляр клиента.
Отдельный локальный процесс для MCP-клиента: stdio, JSON-RPC 2.0, протокол 2025-11-25. Он не публикует HTTP-страницу и не читает файлы доски. Транспорт в оригинале не выбран (details/MCP/placeholder.md). См. [stdio](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) и [tools](https://modelcontextprotocol.io/specification/2025-11-25/server/tools).

## Сборка без автоматической установки
Нужны уже доступные CMake ≥3.16, C++17 toolchain с Windows SDK/WinHTTP и пакет nlohmann_json ≥3.11 с конфигурацией CMake. CMakeLists.txt не обращается к сети. Пример из корня app:

    cmake -S mcp -B build-mcp
    cmake --build build-mcp --config Release

В MCP-клиенте укажите абсолютный путь к собранному taskcloud-mcp.exe как команду **stdio**, без аргументов. Передайте конфигурацию через закрытое окружение дочернего процесса: TASKCLOUD_MCP_AUTH_ORIGIN, TASKCLOUD_MCP_RESOURCE_ORIGIN, TASKCLOUD_MCP_CLIENT_ID, при необходимости TASKCLOUD_MCP_CLIENT_SECRET и TASKCLOUD_MCP_SUBJECT_TOKEN (действительный исходный access для MCP). Не помещайте их значения в репозиторий, чат, аргументы команд или логи. Профиль не выполняет вход; истекшую сессию должен обновить вызывающий клиент. Оба origin должны быть доверенными; HTTP допустим только для явного тестового loopback.

## Возможности
list_projects, list_boards, list_tasks, get_task, create_task, update_task, move_task. ID проекта берётся из каталога, номера доски, задачи и колонки — из результата API, не из названий. Для изменений клиент обязан сначала запросить согласие пользователя на конкретное действие, затем передать confirmed=true: поле не является самостоятельным подтверждением. После неопределённого результата запись автоматически не повторять. Права проверяет ядро; каждый запрос выполняется после обмена AUT‑30, от имени пользователя. Открытые токены не входят в результаты инструментов.

## Проверка процесса
    python -B mcp/protocol_smoke.py PATH_TO_COMPILED_EXE

Сценарий запускает реальный бинарник, проверяет initialize/initialized, tools/list, отказ изменения без подтверждения и ошибки протокола. Опция --live-read добавляет один list_projects и требует настроенной тестовой сессии/сервисов. Обычный smoke не изменяет данные и не доказывает подключение к resource API. Чтение и изменение через настоящий MCP-клиент не считать принятыми до успешного сквозного прогона.

### Проверенная portable-сборка для Windows x64
Собрано и проверено на KXTSU без MSI, CMake и системной настройки PATH. Использованы официальный Zig 0.15.2 (архив Windows x64, SHA‑256 3a0ed1e8799a2f8ce2a6e6290a9ff22e6906f8227865911fb7ddedc3cc14cb0c) и заголовок nlohmann/json 3.12.0 (SHA‑256 aaf127c04cb31c406e5b04a63f1ae89369fccde6d8fa7cdda1ed4f32dfc5de63). Сверяйте с [индексом Zig](https://ziglang.org/download/index.json) и [релизом JSON](https://github.com/nlohmann/json/releases/tag/v3.12.0) до распаковки/сборки. Нижеприведённый пример предполагает, что уже проверенные файлы лежат в отдельном каталоге:

    $tools = Join-Path $env:USERPROFILE 'TaskCloud-Cpp-Portable-0.15.2'
    $env:ZIG_GLOBAL_CACHE_DIR = Join-Path $tools 'cache'
    $env:ZIG_LOCAL_CACHE_DIR = Join-Path $tools 'local-cache'
    & "$tools\zig-x86_64-windows-0.15.2\zig.exe" c++ -std=c++17 -O1 -I "$tools\include" mcp/server.cpp mcp/http_client.cpp -lwinhttp -o "$tools\taskcloud-mcp.exe"
    python -B mcp/protocol_smoke.py "$tools\taskcloud-mcp.exe"

Результат запуска реального бинарника: stdio smoke прошёл. Он подтверждает согласование версии, список инструментов и поведение RPC, но сам по себе не проверяет сетевую часть.
