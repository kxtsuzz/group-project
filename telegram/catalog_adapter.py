"""TaskCloud Telegram command adapter. The caller supplies a trusted session;
this module neither receives Telegram updates nor stores or obtains credentials.
"""
import argparse
import ipaddress
import json
import re
import sys
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

PROJECT = re.compile(r"[A-Za-z0-9_-]{1,160}\Z")
MAX_BODY = 2 * 1024 * 1024


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class CatalogError(Exception):
    pass


class TemporaryError(CatalogError):
    pass


def endpoint(origin):
    p = urlsplit(origin)
    if p.username is not None or p.password is not None or not p.hostname or p.path not in ("", "/") or p.query or p.fragment:
        raise ValueError("Expected a configured resource API origin")
    try:
        local = ipaddress.ip_address(p.hostname).is_loopback
    except ValueError:
        local = p.hostname == "localhost"
    if p.scheme != "https" and not (p.scheme == "http" and local):
        raise ValueError("HTTPS required except on loopback")
    return origin.rstrip("/") + "/api/v1/projects"


def request_json(origin, token, suffix='', body=None, *, idempotency_key=None, version=None):
    url = endpoint(origin) + suffix
    if not token or not token.isascii() or not token.isprintable() or any(c.isspace() for c in token):
        raise CatalogError("Нужен вход в TaskCloud.")
    req = Request(url, data=body, headers={"Authorization": "Bearer " + token, "Accept": "application/json", "Content-Type": "application/json"})
    if idempotency_key is not None:
        req.add_header("Idempotency-Key", idempotency_key)
    if version is not None:
        req.method = "PATCH"
        req.add_header("If-Match", json.dumps(version))
    try:
        with build_opener(ProxyHandler({}), NoRedirect()).open(req, timeout=8) as response:
            body = response.read(MAX_BODY + 1)
            if response.status not in (200, 201) or len(body) > MAX_BODY:
                raise CatalogError("Не удалось прочитать каталог.")
            data = json.loads(body)
    except HTTPError as e:
        e.close()
        if e.code >= 500 or e.code == 429:
            raise TemporaryError("Сервис временно недоступен.") from None
        if e.code == 401:
            raise CatalogError("Сессия недействительна. Войди в TaskCloud заново.") from None
        if e.code == 404:
            raise CatalogError("Карточка или доска не найдена среди доступных.") from None
        if e.code == 412:
            raise CatalogError("Карточку уже изменили. Открой её заново и проверь данные.") from None
        if e.code in (400, 409, 422):
            raise CatalogError("Операция отклонена. Проверь номера доски, карточки и колонки.") from None
        if e.code == 403:
            raise CatalogError("Нет доступа к запрошенному действию.") from None
        raise CatalogError("Не удалось прочитать каталог.") from None
    except (OSError, URLError, ValueError) as e:
        raise TemporaryError("Не удалось подтвердить результат. Проверь карточку перед повтором." if body is not None else "Сервис каталога недоступен.") from None
    return data


def read_projects(origin, token):
    data = request_json(origin, token)
    if not isinstance(data, dict) or not isinstance(data.get("projects"), list):
        raise CatalogError("Некорректный ответ каталога.")
    for p in data["projects"]:
        if not isinstance(p, dict) or not isinstance(p.get("id"), str) or not PROJECT.fullmatch(p["id"]) or not isinstance(p.get("name"), str) or not isinstance(p.get("boards"), list):
            raise CatalogError("Некорректный ответ каталога.")
        for b in p["boards"]:
            if not isinstance(b, dict) or not isinstance(b.get("name"), str) or not isinstance(b.get("id"), (str, int)):
                raise CatalogError("Некорректный ответ каталога.")
    return data["projects"]


def label(value):
    # Plain text only; never interpolate user content into Telegram Markdown/HTML.
    return " ".join(value.split())[:250] or "Без названия"


def pages(lines):
    chunks = []
    for line in lines:
        if not chunks or len((chunks[-1] + "\n" + line).encode("utf-16-le")) > 8000:
            chunks.append(line)
        else:
            chunks[-1] += "\n" + line
    return chunks


def number(value, minimum=0):
    return bool(re.fullmatch(r"(?:0|[1-9][0-9]{0,8})", value)) and int(value) >= minimum


def task_command(words, origin, token, *, retry_transient=False):
    cmd = words[0]
    expected = {"/tasks": 3, "/task": 4, "/move": 5}[cmd]
    if (len(words) != expected or not PROJECT.fullmatch(words[1]) or not number(words[2])
            or (expected >= 4 and not number(words[3], 1)) or (expected == 5 and not number(words[4]))):
        return ["Формат: /tasks ПРОЕКТ ДОСКА, /task ПРОЕКТ ДОСКА КАРТОЧКА или /move ПРОЕКТ ДОСКА КАРТОЧКА КОЛОНКА."]
    pid, bid = words[1:3]
    suffix = f"/{pid}/boards/{bid}/tasks"
    if cmd != "/tasks":
        suffix += "/" + words[3]
    body = None
    if cmd == "/move":
        suffix += "/move"
        body = json.dumps({"column": int(words[4])}).encode()
    try:
        data = request_json(origin, token, suffix, body)
        rows = data.get("tasks") if isinstance(data, dict) and cmd == "/tasks" else [data]
        if not isinstance(rows, list):
            raise ValueError()
        lines = []
        for row in rows:
            if (not isinstance(row, dict) or type(row.get("id")) is not int or row["id"] < 1
                    or not isinstance(row.get("title"), str) or type(row.get("column")) is not int):
                raise ValueError()
            if cmd != "/tasks" and str(row["id"]) != words[3]:
                raise ValueError()
            rowid, col, title = row["id"], row["column"], label(row["title"])
            if cmd == "/tasks":
                lines.append(f"№{rowid}: {title} · колонка {col}\n/task {pid} {bid} {rowid}")
            elif cmd == "/move":
                if col != int(words[4]):
                    raise ValueError()
                lines.append(f"Карточка №{rowid} в колонке {col}: {title}")
            else:
                lines += [f"№{rowid}: {title}", f"Колонка: {col}"]
                for field, caption in [("description", "Описание"), ("due", "Срок"), ("author_name", "Автор")]:
                    value = row.get(field)
                    if value is not None and not isinstance(value, str):
                        raise ValueError()
                    lines.append(f"{caption}: " + (value[:1600] if value else "не указано"))
                for field, caption in [("assignees", "Исполнители"), ("labels", "Метки"), ("files", "Вложения")]:
                    values = row.get(field) or []
                    if not isinstance(values, list):
                        raise ValueError()
                    lines.append(caption + ":")
                    for item in values:
                        if field == "files" and isinstance(item, dict):
                            item = item.get("name")
                        if not isinstance(item, str):
                            raise ValueError()
                        if field == "assignees":
                            names = row.get("assignee_names", {})
                            if not isinstance(names, dict):
                                raise ValueError()
                            item = names.get(item) or "Имя недоступно"
                            if not isinstance(item, str):
                                raise ValueError()
                        lines.append("• " + label(item))
                    if not values:
                        lines.append("не указано")
        return pages(lines) if lines else ["На доске пока нет активных карточек."]
    except CatalogError as e:
        if retry_transient and isinstance(e,TemporaryError):
            raise
        return [str(e)]
    except (ValueError, TypeError):
        return ["Некорректный ответ сервиса задач."]


def handle(text, origin, token, *, retry_transient=False):
    """Return plain-text messages. Never pass a token in text or parse_mode."""
    words = text.split()
    if words and words[0] in ("/tasks", "/task", "/move"):
        return task_command(words, origin, token,retry_transient=retry_transient)
    if words in (["/start"], ["/help"]):
        return ["TaskCloud\n/projects — доступные проекты\n/boards ID — доски выбранного проекта\n/tasks ПРОЕКТ ДОСКА — карточки\n/task ПРОЕКТ ДОСКА КАРТОЧКА — подробности\n/move ПРОЕКТ ДОСКА КАРТОЧКА КОЛОНКА — перенос"]
    if words != ["/projects"] and not (len(words) == 2 and words[0] == "/boards" and PROJECT.fullmatch(words[1])):
        return ["Команда не распознана. Используй /projects или /boards ID."]
    try:
        projects = read_projects(origin, token)
    except CatalogError as e:
        if retry_transient and isinstance(e,TemporaryError):
            raise
        return [str(e)]
    if words == ["/projects"]:
        if not projects:
            return ["Доступных проектов пока нет."]
        return pages(["Проекты:"] + [label(p["name"]) + "\n/boards " + p["id"] for p in projects])
    p = next((p for p in projects if p["id"] == words[1]), None)
    if p is None:
        return ["Проект не найден среди доступных."]
    if not p["boards"]:
        return ["В проекте пока нет досок."]
    return pages(["Доски проекта «" + label(p["name"]) + "»:"] + ["• " + label(b["name"]) + "\n/tasks " + p["id"] + " " + str(b["id"]) for b in p["boards"]])


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description="Local command adapter; pipe a synthetic access token through stdin.")
    cli.add_argument("origin")
    cli.add_argument("command", nargs="+")
    args = cli.parse_args()
    if sys.stdin.isatty():
        cli.error("use a trusted session provider; do not type tokens into an interactive terminal")
    print("\n\n".join(handle(" ".join(args.command), args.origin, sys.stdin.readline().strip())))
