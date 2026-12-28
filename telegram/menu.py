"""Short Telegram callback keys bound to the current account and private chat."""
import json
import secrets
from contextlib import closing

from catalog_adapter import CatalogError, label, read_projects, request_json, task_command

SIZE = 7


def clear(queue, actor):
    with closing(queue.open()) as db:
        db.execute("UPDATE menus SET choices='{}',expires=0 WHERE ns=? AND actor=?", (queue.ns, actor))


def choice(queue, actor, subject, key):
    with closing(queue.open()) as db:
        row = db.execute("SELECT choices FROM menus WHERE ns=? AND actor=? AND subject=? AND expires>?",
                         (queue.ns, actor, subject, queue.now())).fetchone()
    return json.loads(row[0]).get(key) if row else None


def render(queue, actor, subject, text, rows):
    choices, buttons = {}, []
    for row in rows:
        buttons.append([])
        for title, action in row:
            key = "nav:" + secrets.token_urlsafe(12)
            choices[key] = action
            buttons[-1].append({"text": label(title)[:55], "callback_data": key})
    with closing(queue.open()) as db:
        db.execute("INSERT OR REPLACE INTO menus VALUES (?,?,?,?,?)",
                   (queue.ns, actor, subject, queue.now()+1800, json.dumps(choices)))
    return [(text, buttons)]


def listing(title, items, path, page, back=None):
    page = min(page, max(0, (len(items)-1)//SIZE))
    rows = [[item] for item in items[page*SIZE:(page+1)*SIZE]]
    arrows = []
    if page:
        arrows.append(("‹ Назад", path+[page-1]))
    if (page+1)*SIZE < len(items):
        arrows.append(("Дальше ›", path+[page+1]))
    if arrows:
        title += f"  ·  {page+1}/{(len(items)+SIZE-1)//SIZE}"
        rows.append(arrows)
    if back:
        rows.append([back])
    return title, rows


def navigate(queue, actor, session, origin, action):
    subject, token = session["resource_subject"], session["access_token"]
    def show(text, rows):
        return render(queue, actor, subject, text, rows)
    home = ("Все проекты", ["projects", 0])
    try:
        projects = read_projects(origin, token)
        op, *args = action
        if op == "projects":
            items = [(p["name"], ["boards", p["id"], 0]) for p in projects]
            title, rows = listing("Мои проекты" if items else "Доступных проектов пока нет.", items, ["projects"], args[0])
            return show(title, rows or [[("Обновить", action)]])
        pid = args[0]
        project = next((p for p in projects if p["id"] == pid), None)
        if not project:
            return show("Проект больше недоступен.", [[home]])
        if op == "boards":
            items = [(b["name"], ["tasks", pid, str(b["id"]), 0]) for b in project["boards"]]
            title = label(project["name"]) + (" · Выбери доску" if items else " · Нет досок")
            return show(*listing(title, items, ["boards", pid], args[1], home))
        bid = args[1]
        board = next((b for b in project["boards"] if str(b["id"]) == bid), None)
        back = ("‹ К доскам", ["boards", pid, 0])
        if not board:
            return show("Доска больше недоступна.", [[back]])
        board_path = ["tasks", pid, bid]
        if op == "tasks":
            data = request_json(origin, token, f"/{pid}/boards/{bid}/tasks")
            columns = {c["id"]: label(c["name"]) for c in board.get("columns", [])}
            items = [(f"{label(t['title'])} · {columns.get(t['column'], '—')}", ["task", pid, bid, str(t["id"]), args[2]])
                     for t in (data.get("tasks") or [])]
            title = label(project["name"]) + "  ›  " + label(board["name"])
            text, rows = listing(title + ("" if items else "\nПока нет задач."), items, board_path, args[2], back)
            return show(text, rows)
        if op == "task":
            parts = task_command(["/task", pid, bid, args[2]], origin, token)
            return parts[:-1] + show(parts[-1], [[("‹ К задачам", board_path+[args[3]]), home]])
        return show("Выбери проект заново.", [[home]])
    except CatalogError as exc:
        return show(str(exc), [[home]])
