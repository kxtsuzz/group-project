"""Edit one field per PATCH. Never replace unrelated card data."""
import json
from datetime import datetime

from catalog_adapter import CatalogError, label, request_json

FIELDS = {"title":"Название", "description":"Описание", "due":"Срок",
          "labels":"Метки", "assignees":"Исполнители"}
LABELS = {"urgent":"Срочно", "bug":"Ошибка", "idea":"Идея",
          "design":"Дизайн", "code":"Разработка", "review":"Проверка"}


def parse(field, text):
    value = text.strip()
    if field == "title" and (not value or len(value)>120 or "\n" in value):
        raise ValueError("Название должно занимать одну строку от 1 до 120 символов.")
    if field == "description" and len(value)>1500:
        raise ValueError("Описание длиннее 1500 символов.")
    if field == "due" and value:
        for fmt in ("%d.%m.%Y", "%Y-%m-%d"):
            try:
                return datetime.strptime(value,fmt).date().isoformat()
            except ValueError:
                continue
        raise ValueError("Укажи существующую дату в формате ДД.ММ.ГГГГ.")
    return value


def edit_card(origin, token, op, args, people, show, listing, draft_text):
    pid,bid,tid,page,*extra = args
    target = [pid,bid,tid,page]
    route = f"/{pid}/boards/{bid}/tasks/{tid}"
    card = request_json(origin,token,route)
    version = card.get("updated_at") or "initial"
    back = ("‹ К карточке", ["task"]+target)
    edit = ("‹ К полям", ["edit"]+target)
    if op == "edit":
        rows = [[(caption,["field"]+target+[name,0])] for name,caption in FIELDS.items()]
        return show("Изменить · "+label(card["title"]), rows+[[back]])
    field = extra[0]
    caption = FIELDS[field]
    options = LABELS if field=="labels" else people
    if op == "field":
        if field in ("labels","assignees"):
            selected = card.get(field) or []
            items = [(("✓ " if key in selected else "＋ ")+name,
                      ["toggle"]+target+[field,version,key,extra[1]])
                     for key,name in sorted(options.items(), key=lambda item:item[1])]
            hint = "Нажми, чтобы добавить или снять." if items else "Нет доступных вариантов."
            return show(*listing(caption+" · "+hint,items,["field"]+target+[field],extra[1],edit))
        prompt = "Пришли новое значение." if field!="due" else "Пришли дату в формате ДД.ММ.ГГГГ."
        value = card.get(field) or "не указано"
        rows = [[("Отмена",["edit"]+target)]]
        if field!="title" and card.get(field):
            rows.insert(0,[("Очистить",["save"]+target+[field,version,"clear"])])
        return show(f"{caption} · {value}\n\n{prompt}",rows,draft=["save"]+target+[field,version])
    if extra[1]!=version:
        return show("Карточку уже изменили. Проверь свежую версию.",[[back]])
    if op=="toggle":
        key=extra[2]
        if key not in options:
            return show("Вариант больше недоступен.",[[edit]])
        value=list(card.get(field) or [])
        if key in value:
            value.remove(key)
        else:
            value.append(key)
    else:
        try:
            value=parse(field, "" if len(extra)>2 else draft_text)
        except ValueError as exc:
            return show(str(exc),[[edit]],draft=["save"]+target+[field,version])
    result=request_json(origin,token,route,json.dumps({field:value}).encode(),version=version)
    if str(result.get("id"))!=tid:
        raise CatalogError("Не удалось проверить сохранение. Открой карточку заново.")
    if op=="toggle":
        return edit_card(origin,token,"field",target+[field,extra[3]],people,show,listing,None)
    return show("Изменения сохранены.",[[back,("Изменить ещё",["edit"]+target)]])
