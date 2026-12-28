"""Short Telegram callback keys bound to the current account and private chat."""
import json
import secrets
from contextlib import closing

from catalog_adapter import CatalogError, label, read_projects, request_json, task_command
from editing import edit_card
from appearance import palette, button

SIZE = 7


def clear(queue, actor):
    with closing(queue.open()) as db:
        db.execute("UPDATE menus SET choices='{}',expires=0 WHERE ns=? AND actor=?", (queue.ns, actor))


def choice(queue, actor, subject, key):
    with closing(queue.open()) as db:
        row = db.execute("SELECT choices FROM menus WHERE ns=? AND actor=? AND subject=? AND expires>?",
                         (queue.ns, actor, subject, queue.now())).fetchone()
    return json.loads(row[0]).get(key) if row else None


def render(queue, actor, subject, text, rows, draft=None):
    with closing(queue.open()) as db:
        styles = palette(db)
    choices, buttons = {}, []
    if draft:
        key = "draft:" + secrets.token_urlsafe(12)
        choices.update({"draft":key, key:draft})
    for row in rows:
        buttons.append([])
        for title, action, *override in row:
            key = "nav:" + secrets.token_urlsafe(12)
            choices[key] = action
            buttons[-1].append(button(styles, label(title), key, *override))
    with closing(queue.open()) as db:
        db.execute("INSERT OR REPLACE INTO menus VALUES (?,?,?,?,?)",
                   (queue.ns, actor, subject, queue.now()+1800, json.dumps(choices)))
    return [(text, buttons)]


def listing(title, items, path, page, back=None):
    page = min(page, max(0, (len(items)-1)//SIZE))
    rows = [[(*item, "")] for item in items[page*SIZE:(page+1)*SIZE]]
    arrows = []
    if page:
        arrows.append(("Назад", path+[page-1]))
    if (page+1)*SIZE < len(items):
        arrows.append(("Дальше", path+[page+1]))
    if arrows:
        title += f"  ·  {page+1}/{(len(items)+SIZE-1)//SIZE}"
        rows.append(arrows)
    if back:
        rows.append([back])
    return title, rows


def navigate(queue, actor, session, origin, action, draft_text=None):
    subject, token = session["resource_subject"], session["access_token"]
    def show(text, rows, draft=None):
        return render(queue, actor, subject, text, rows, draft=draft)
    home = ("Все проекты", ["projects", 0])
    try:
        projects = read_projects(origin, token)
        op, *args = action
        intent = op.partition(":")[2]
        op = op.split(":")[0]
        def mode(name):
            return name + ":" + intent if intent else name
        if op == "projects":
            items = [(p["name"], [mode("boards"), p["id"], 0]) for p in projects]
            title, rows = listing("📂 Мои проекты\n\nВыбери проект" if items else "📂 Мои проекты\n\nДоступных проектов пока нет.", items, [mode("projects")], args[0])
            return show(title, rows or [[("Обновить", action)]])
        pid = args[0]
        project = next((p for p in projects if p["id"] == pid), None)
        if not project:
            return show("Проект больше недоступен.", [[home]])
        if op == "boards":
            items = [(b["name"], [mode("tasks"), pid, str(b["id"]), 0]) for b in project["boards"]]
            title = "📁 " + label(project["name"]) + ("\n\nВыбери доску" if items else " · Нет досок")
            return show(*listing(title, items, [mode("boards"), pid], args[1], home))
        bid = args[1]
        board = next((b for b in project["boards"] if str(b["id"]) == bid), None)
        back = ("К доскам", ["boards", pid, 0])
        if not board:
            return show("Доска больше недоступна.", [[back]])
        board_path = ["tasks", pid, bid]
        editable = project.get("role") in ("Владелец","Администратор","Участник")
        columns = {c["id"]: label(c["name"]) for c in board.get("columns", [])}
        if intent=="create" and op=="tasks":
            op, args = "new", [pid,bid,0]
        if intent=="move" and op=="task":
            op, args = "move", args+[0]
        if intent=="edit" and op=="task":
            op="edit"
        if op in ("new","move","write","commit","edit","field","save","toggle") and not editable:
            return show("Нет прав на изменение задач.", [[("К задачам", board_path+[0])]])
        if op in ("edit","field","save","toggle"):
            return edit_card(origin,token,op,args,project.get("people",{}),show,listing,draft_text)
        if op == "new":
            items = [(name, ["write", pid, bid, col]) for col,name in columns.items()]
            return show(*listing("Новая задача · Выбери колонку", items, ["new",pid,bid], args[2],
                                 ("Отмена",board_path+[0])))
        if op == "write":
            col = args[2]
            if col not in columns:
                return show("Колонка больше недоступна.", [[back]])
            return render(queue, actor, subject,
                          f"Новая задача · {label(board['name'])} › {columns[col]}\n\nПришли название одним сообщением. Описание можно добавить со второй строки.",
                          [[("Отмена",board_path+[0])]], draft=["create",pid,bid,col])
        if op == "move":
            tid, page, index = args[2:]
            task = request_json(origin,token,f"/{pid}/boards/{bid}/tasks/{tid}")
            items = [(name, ["commit",pid,bid,tid,page,col]) for col,name in columns.items()
                     if col!=task["column"]]
            text = f"Перенести «{label(task['title'])}»" if items else "Других активных колонок нет."
            return show(*listing(text,items,["move",pid,bid,tid,page],index,
                                 ("Отмена",["task",pid,bid,tid,page])))
        if op == "commit":
            tid,page,col = args[2:]
            if col not in columns:
                return show("Колонка больше недоступна.", [[back]])
            result = task_command(["/move",pid,bid,tid,str(col)],origin,token)
            return show(result[0].replace(f"в колонке {col}:",f"в колонке «{columns[col]}»:"),
                        [[("Открыть задачу",["task",pid,bid,tid,page]), ("К задачам",board_path+[page])]])
        if op == "tasks":
            data = request_json(origin, token, f"/{pid}/boards/{bid}/tasks")
            items = [(f"{label(t['title'])} · {columns.get(t['column'], '—')}", [mode("task"), pid, bid, str(t["id"]), args[2]])
                     for t in (data.get("tasks") or [])]
            title = "🗂 " + label(project["name"]) + "  ›  " + label(board["name"])
            text, rows = listing(title + ("" if items else "\nПока нет задач."), items, [mode("tasks"),pid,bid], args[2], back)
            if editable:
                rows.insert(-1,[("Создать задачу",["new",pid,bid,0])])
            return show(text, rows)
        if op == "task":
            parts = task_command(["/task", pid, bid, args[2]], origin, token)
            rows = [[("К задачам", board_path+[args[3]])], [home]]
            if editable and parts[0].startswith("№"):
                rows.insert(0,[("Перенести",["move",pid,bid,args[2],args[3],0])])
                rows.insert(0,[("Изменить",["edit",pid,bid,args[2],args[3]])])
            for col,name in columns.items():
                parts[0]=parts[0].replace(f"\nКолонка: {col}\n",f"\nКолонка: {name}\n",1)
            return parts[:-1] + show(parts[-1], rows)
        return show("Выбери проект заново.", [[home]])
    except CatalogError as exc:
        return show(str(exc), [[home]])
