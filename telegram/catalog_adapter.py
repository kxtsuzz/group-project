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


def read_projects(origin, token):
    url = endpoint(origin)
    if not token or not token.isascii() or not token.isprintable() or any(c.isspace() for c in token):
        raise CatalogError("Нужен вход в TaskCloud.")
    req = Request(url, headers={"Authorization": "Bearer " + token, "Accept": "application/json"})
    try:
        with build_opener(ProxyHandler({}), NoRedirect()).open(req, timeout=8) as response:
            body = response.read(MAX_BODY + 1)
            if response.status != 200 or len(body) > MAX_BODY:
                raise CatalogError("Не удалось прочитать каталог.")
            data = json.loads(body)
    except HTTPError as e:
        e.close()
        if e.code == 401:
            raise CatalogError("Сессия недействительна. Войди в TaskCloud заново.") from None
        if e.code == 403:
            raise CatalogError("Нет доступа к каталогу проектов.") from None
        raise CatalogError("Не удалось прочитать каталог.") from None
    except (OSError, URLError, ValueError) as e:
        raise CatalogError("Сервис каталога недоступен.") from None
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


def handle(text, origin, token):
    """Return plain-text messages. Never pass a token in text or parse_mode."""
    words = text.split()
    if words in (["/start"], ["/help"]):
        return ["TaskCloud\n/projects — доступные проекты\n/boards ID — доски выбранного проекта"]
    if words != ["/projects"] and not (len(words) == 2 and words[0] == "/boards" and PROJECT.fullmatch(words[1])):
        return ["Команда не распознана. Используй /projects или /boards ID."]
    try:
        projects = read_projects(origin, token)
    except CatalogError as e:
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
    return pages(["Доски проекта «" + label(p["name"]) + "»:"] + ["• " + label(b["name"]) for b in p["boards"]])


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description="Local command adapter; pipe a synthetic access token through stdin.")
    cli.add_argument("origin")
    cli.add_argument("command", nargs="+")
    args = cli.parse_args()
    if sys.stdin.isatty():
        cli.error("use a trusted session provider; do not type tokens into an interactive terminal")
    print("\n\n".join(handle(" ".join(args.command), args.origin, sys.stdin.readline().strip())))
