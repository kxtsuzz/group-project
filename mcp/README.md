# TaskCloud MCP (C++17, Windows)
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
