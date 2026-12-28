"""Run one Telegram long poller with a durable inbox and a private login store."""
import os
import sqlite3
import sys
import threading
import time
from pathlib import Path

from device_login import Login
from ingress_queue import Queue
from transport import Telegram, TransportError
from update_adapter import handle_update

HELP = """TaskCloud · личный кабинет

/login — привязать аккаунт по коду
/status — проверить подключение
/logout — отвязать аккаунт от Telegram

/projects — мои проекты
/boards ПРОЕКТ — доски
/tasks ПРОЕКТ ДОСКА — задачи
/task ПРОЕКТ ДОСКА ЗАДАЧА — карточка
/create ПРОЕКТ ДОСКА КОЛОНКА НАЗВАНИЕ — создать
/move ПРОЕКТ ДОСКА ЗАДАЧА КОЛОНКА — перенести"""


def reply(job, event, login, queue):
    text = event["message"]["text"].strip()
    actor = job.actor
    if text in ("/start", "/help"):
        return [HELP]
    if text == "/logout":
        login.save(actor, {})
        return ["Привязка этого чата удалена. Другие устройства остались в системе."]
    if text == "/login":
        if login.session(actor):
            return ["Аккаунт уже привязан. Для смены аккаунта сначала нажми /logout."]
        return [login.begin(actor)]
    if not login.session(actor):
        return ["Привяжи аккаунт TaskCloud командой /login."]
    if text == "/status":
        return ["Аккаунт TaskCloud подключён. Проекты — /projects"]
    return handle_update(event, login.origin, login.session, queue.path, queue.namespace)


def send(bot, actor, messages):
    for text in messages:
        try:
            bot.send(actor, text)
        except TransportError as exc:
            if exc.status == 429:
                time.sleep(exc.delay)
                bot.send(actor, text)
            else:
                raise


def work(bot, queue, login):
    while True:
        try:
            for actor in login.due():
                try:
                    notice = login.poll(actor)
                    if notice:
                        send(bot, actor, [notice])
                except Exception as exc:
                    print("Device poll:", type(exc).__name__, flush=True)
                    time.sleep(2)
            job = queue.claim()
            if job is None:
                time.sleep(0.5)
                continue
            event = queue.event(job)
            # Do not silently repeat a move if the process exits between request and response.
            if event["message"]["text"].startswith("/move ") and not queue.mark(job, "manual"):
                continue
            try:
                messages = reply(job, event, login, queue)
            except Exception as exc:
                print("Command:", type(exc).__name__, flush=True)
                messages = ["Не удалось выполнить команду. Проверь /status и попробуй снова."]
            if queue.mark(job, "done"):
                send(bot, job.actor, messages)
        except Exception as exc:
            print("Worker:", type(exc).__name__, flush=True)
            time.sleep(2)


def main():
    directory = Path(os.environ["TASKCLOUD_TG_DIR"])
    bot = Telegram(os.environ.pop("TASKCLOUD_BOT_TOKEN"))
    me = bot.call("getMe")
    if bot.call("getWebhookInfo")["url"]:
        raise RuntimeError("Webhook configured")
    namespace = "telegram-" + str(me["id"])
    queue = Queue(directory / (namespace + ".sqlite"), namespace)
    login = Login(queue.path, namespace, os.environ["TASKCLOUD_TG_ORIGIN"],
                  os.environ["TASKCLOUD_TG_ID"], os.environ.pop("TASKCLOUD_TG_SECRET"))
    threading.Thread(target=work, args=(bot, queue, login), daemon=True).start()
    print("Ready @" + me["username"], flush=True)
    bot.poll(queue)


if __name__ == "__main__":
    try:
        main()
    except TransportError as exc:
        sys.exit(str(exc))
    except Exception as exc:
        sys.exit("Startup: " + type(exc).__name__)
