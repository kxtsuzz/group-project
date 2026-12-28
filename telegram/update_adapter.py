"""Synthetic/private Telegram update ingress. No Telegram network or bot token."""
import hashlib
import json

import re
import sqlite3
import sys
import time
from contextlib import closing

from catalog_adapter import CatalogError, TemporaryError, PROJECT, endpoint, handle, number, request_json


class RetryDelivery(Exception):
    pass


def _hash(*values):
    return hashlib.sha256(json.dumps(values, separators=(",", ":"), ensure_ascii=False).encode()).hexdigest()


def _ledger(path):
    if not path or str(path) == ":memory:":
        raise ValueError("persistent ledger path required")
    db = sqlite3.connect(path, timeout=8, isolation_level=None)
    db.execute("PRAGMA synchronous=FULL")
    db.execute("""CREATE TABLE IF NOT EXISTS deliveries(
        delivery TEXT PRIMARY KEY, fingerprint TEXT NOT NULL,
        lease_until REAL NOT NULL, task_id INTEGER)""")
    return db


def handle_update(update, origin, lookup_session, db_path, bot_namespace, *, now=time.time, retry_transient=False):
    """lookup_session(sender_id) is trusted; it is not derived from message text."""
    endpoint(origin)
    if not isinstance(bot_namespace,str) or not re.fullmatch(r"[a-zA-Z0-9_-]{1,80}",bot_namespace):
        raise ValueError("configure a stable bot namespace (not a bot token)")
    if not isinstance(update,dict):
        return ["Некорректное обновление."]
    uid = update.get("update_id")
    msg = update.get("message")
    if type(uid) is not int or not 0 <= uid < 2**63 or not isinstance(msg,dict):
        return ["Некорректное обновление."]
    sender, chat, text = msg.get("from"), msg.get("chat"), msg.get("text")
    if not isinstance(sender,dict) or not isinstance(chat,dict) or not isinstance(text,str):
        return ["Поддерживаются только текстовые сообщения."]
    actor = sender.get("id")
    if type(actor) is not int or actor < 1 or chat.get("type") != "private" or type(chat.get("id")) is not int or chat["id"] != actor:
        return ["Используй личный чат."]
    session = lookup_session(actor) or {}
    token = session.get("access_token")
    subject = session.get("resource_subject")
    first, _, description = text.partition("\n")
    parts = first.split(maxsplit=4)
    if not parts or parts[0] != "/create":
        try:
            return handle(text,origin,token,retry_transient=retry_transient)
        except TemporaryError:
            raise RetryDelivery() from None
    if (len(parts)!=5 or not PROJECT.fullmatch(parts[1]) or not number(parts[2]) or not number(parts[3])
            or not 1<=len(parts[4].strip())<=120 or len(description.strip())>1500):
        return ["Формат: /create ПРОЕКТ ДОСКА КОЛОНКА НАЗВАНИЕ. Описание — со следующей строки."]
    if not token or not isinstance(subject,str) or not subject:
        return ["Нужен вход в TaskCloud."]
    _,pid,bid,column,title=parts
    payload={"title":title.strip(),"description":description.strip(),"column":int(column)}
    route=f"/{pid}/boards/{bid}/tasks"
    delivery=_hash(bot_namespace,origin.rstrip("/"),uid)
    fingerprint=_hash(actor,subject,route,payload)
    try:
        with closing(_ledger(db_path)) as db:
            db.execute("BEGIN IMMEDIATE")
            row=db.execute("SELECT fingerprint,lease_until,task_id FROM deliveries WHERE delivery=?",(delivery,)).fetchone()
            clock=now()
            if row and row[0]!=fingerprint:
                db.rollback()
                return ["Повтор обновления содержит другие данные. Запрос не отправлен."]
            if row and row[2] is not None:
                db.rollback()
                return [f"Карточка №{row[2]} создана."]
            if row and row[1]>clock:
                db.rollback()
                if retry_transient:
                    raise RetryDelivery()
                return ["Это обновление уже обрабатывается. Повтори доставку позже."]
            db.execute("""INSERT INTO deliveries(delivery,fingerprint,lease_until) VALUES(?,?,?)
                          ON CONFLICT(delivery) DO UPDATE SET lease_until=excluded.lease_until""",
                       (delivery,fingerprint,clock+30))
            db.commit()
            try:
                data=request_json(origin,token,route,json.dumps(payload,separators=(",",":"),ensure_ascii=False).encode(),
                                  idempotency_key="tg-"+delivery)
                task_id=data.get("id") if isinstance(data,dict) else None
                if type(task_id) is not int or task_id<=0:
                    raise CatalogError("Ответ не подтверждает создание карточки.")
            except CatalogError as err:
                db.execute("UPDATE deliveries SET lease_until=0 WHERE delivery=? AND task_id IS NULL",(delivery,))
                if retry_transient and isinstance(err,TemporaryError):
                    raise RetryDelivery() from None
                return [str(err)]
            db.execute("UPDATE deliveries SET task_id=?,lease_until=0 WHERE delivery=?",(task_id,delivery))
            return [f"Карточка №{task_id} создана."]
    except sqlite3.Error:
        if retry_transient:
            raise RetryDelivery() from None
        return ["Не удалось подтвердить состояние доставки. Не создавай новое сообщение: повтори исходное обновление."]


if __name__=="__main__":
    if len(sys.argv)!=4 or sys.stdin.isatty():
        sys.exit("use: update_adapter.py ORIGIN DB_PATH BOT_NAMESPACE; pipe a synthetic envelope via stdin")
    envelope=json.load(sys.stdin)
    session=envelope["session"]
    print("\n\n".join(handle_update(envelope["update"],sys.argv[1],
        lambda sender:session if session.get("telegram_user_id")==sender else None,
        sys.argv[2],sys.argv[3])))
