"""Private appearance editor. Every action requires the configured Telegram owner."""
import os
import unicodedata
from contextlib import closing

from appearance import DEFAULTS, palette
from menu import render

COLORS = {"success": "Зелёный", "primary": "Синий", "danger": "Красный", "": "Как в Telegram"}
PAGE = 6


def panel(queue, actor, subject, action, draft=None):
    if not subject or str(actor) != os.getenv("TASKCLOUD_TG_ADMIN_ID"):
        return ["Нет доступа к настройкам бота."]

    def show(text, rows, pending=None):
        return render(queue, actor, subject, text, rows, pending)

    def control(text, op, *args, style=""):
        return (text, ["appearance", op, *args], style)

    _, op, value, *args = action
    with closing(queue.open()) as db:
        styles = palette(db)
        names = list(styles)
        if op == "list":
            start = value * PAGE
            rows = [[control(styles[k][0], "view", k, style=styles[k][1])]
                    for k in names[start:start+PAGE]]
            arrows = []
            if start:
                arrows.append(control("‹ Назад", "list", value-1))
            if start + PAGE < len(names):
                arrows.append(control("Дальше ›", "list", value+1, style="primary"))
            if arrows:
                rows.append(arrows)
            rows.append([("📂 К проектам", ["projects", 0], "")])
            count = (len(names)+PAGE-1)//PAGE
            return show(f"🎨 Кнопки TaskCloud  ·  {value+1}/{count}\n\nВыбери кнопку. Изменения увидят все в новых сообщениях.", rows)

        name = value
        caption, color = styles[name]
        notice = ""
        if op == "rename":
            text = (draft or "").strip()
            if (not 1 <= len(text) <= 32 or not text.isprintable()
                    or not any(unicodedata.category(c)[0] in "LNS" for c in text)):
                return show("✏️ Отправь новую подпись одной строкой, от 1 до 32 символов. Можно с эмодзи.",
                            [[control("🚫 Отмена", "view", name, style="danger")]],
                            ["appearance", "rename", name])
            caption = text
        elif op == "color" and args[0] in COLORS:
            color = args[0]
        elif op == "reset":
            caption, color = DEFAULTS[name]
        if op in ("rename", "color", "reset"):
            db.execute("INSERT OR REPLACE INTO button_styles VALUES (?,?,?)", (name, caption, color))
            notice = "✅ Сохранено.\n\n"

    picks = [control(("✓ " if key == color else "") + title, "color", name, key, style=key)
             for key, title in COLORS.items()]
    return show(f"{notice}🎨 {name}\n\nТак выглядит кнопка. Выбери цвет или измени подпись.", [
        [control(caption, "view", name, style=color)],
        picks[:2], picks[2:],
        [control("✏️ Переименовать", "rename", name, style="primary")],
        [control("↺ Вернуть исходный вид", "reset", name)],
        [control("↩️ К списку", "list", names.index(name)//PAGE, style="danger")],
    ])
