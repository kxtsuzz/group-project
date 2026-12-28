"""Native Telegram styles for the fixed actions of one bot."""
DEFAULTS = {
    "Мои проекты": ("📂 Мои проекты", "success"),
    "Создать задачу": ("➕ Создать задачу", "success"),
    "Изменить": ("✏️ Изменить", "primary"),
    "Перенести": ("↗️ Перенести", "primary"),
    "Открыть задачу": ("📋 Открыть задачу", "success"),
    "Привязать аккаунт": ("🔗 Привязать аккаунт", "success"),
    "Новый код": ("🔑 Новый код", "primary"),
    "Обновить": ("🔄 Обновить", "primary"),
    "Название": ("✏️ Название", "primary"),
    "Описание": ("📝 Описание", ""),
    "Срок": ("📅 Срок", ""),
    "Метки": ("🏷️ Метки", ""),
    "Исполнители": ("👥 Исполнители", ""),
    "Изменить ещё": ("✏️ Изменить ещё", "primary"),
    "Очистить": ("🧹 Очистить", "danger"),
    "Отмена": ("🚫 Отмена", "danger"),
    "Все проекты": ("📂 Все проекты", "primary"),
    "К доскам": ("↩️ К доскам", "danger"),
    "К задачам": ("↩️ К задачам", "danger"),
    "К карточке": ("↩️ К карточке", "danger"),
    "К полям": ("↩️ К полям", "danger"),
    "Назад": ("‹ Назад", ""),
    "Дальше": ("Дальше ›", "primary"),
}


def palette(db):
    db.execute("""CREATE TABLE IF NOT EXISTS button_styles(
        name TEXT PRIMARY KEY, caption TEXT NOT NULL, style TEXT NOT NULL)""")
    current = DEFAULTS.copy()
    for name, caption, style in db.execute("SELECT name,caption,style FROM button_styles"):
        if name in current:
            current[name] = (caption, style)
    return current


def button(styles, title, key, override=None):
    if override is None:
        title, style = styles.get(title, (title, ""))
    else:
        style = override
    data = {"text": title[:55], "callback_data": key}
    if style:
        data["style"] = style
    return data
