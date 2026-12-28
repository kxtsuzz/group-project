"""Run one Telegram long poller with a durable inbox and a private login store."""
import os
import sys
import threading
import time
from pathlib import Path

from device_login import Login
from ingress_queue import Queue
from transport import Telegram, TransportError
from update_adapter import handle_update
from admin_panel import panel
from menu import clear, choice, navigate, render
from notifications import Assignments, notice_choice

HELP = """TaskCloud · личный кабинет

/login — привязать аккаунт по коду
/status — проверить подключение
/logout — отвязать аккаунт от Telegram

/projects — выбрать проект, доску и задачу
/boards, /tasks, /task — открыть меню выбора
/create — создать задачу
/edit — изменить карточку
/move — перенести задачу"""


def reply(job, event, login, queue):
    text = event["message"]["text"].strip()
    actor = job.actor
    if text == "/logout":
        clear(queue, actor)
        login.save(actor, {})
        return ["Привязка этого чата удалена. Другие устройства остались в системе."]
    if text == "/login":
        if login.session(actor):
            return ["Аккаунт уже привязан. Для смены аккаунта сначала нажми /logout."]
        return [login.begin(actor)]
    session = login.session(actor)
    subject = session.get("resource_subject", "")
    if text == "/admin":
        return panel(queue, actor, subject, ["appearance", "list", 0])
    if event.get("button"):
        action = choice(queue, actor, subject, event["button"])
        if not action and session and isinstance(login, Login):
            action = notice_choice(login, actor, subject, event["button"])
        if not action:
            return ["Это меню устарело. Открой /projects или /start."]
        if action[0] == "appearance":
            return panel(queue, actor, subject, action, event.get("draft_text"))
        if action == ["login"] and not session:
            clear(queue, actor)
            return [login.begin(actor)]
        if session:
            if action[0]=="create" and event.get("draft_text"):
                title,_,description=event["draft_text"].partition("\n")
                if not 1<=len(title.strip())<=120 or len(description.strip())>1500:
                    return ["Название должно содержать от 1 до 120 символов, описание — до 1500. Попробуй ещё раз."]
                _,pid,bid,col=action
                event["message"]["text"]=f"/create {pid} {bid} {col} {title.strip()}\n{description}"
                result=handle_update(event,login.origin,login.session,queue.path,queue.namespace)
                return render(queue,actor,subject,result[0],[[("К задачам",["tasks",pid,bid,0])]])
            if action[0]=="commit" and not queue.mark(job,"manual"):
                return []
            return navigate(queue, actor, session, login.origin, action, event.get("draft_text"))
    if not session:
        hint = HELP if text in ("/start", "/help") else "Для доступа к доскам привяжи аккаунт TaskCloud."
        return render(queue, actor, "", hint, [[("Привязать аккаунт", ["login"])]])
    if text in ("/start", "/help", "/status"):
        hint = {"/start": "☁️ TaskCloud\n\nОткрой проект или создай задачу.", "/status": "✅ Аккаунт TaskCloud подключён."}.get(text, HELP)
        return render(queue, actor, subject, hint, [[("Мои проекты", ["projects", 0])], [("Создать задачу", ["projects:create", 0])]])
    if text in ("/projects", "/boards", "/tasks", "/task", "/create", "/move", "/edit"):
        mode = "projects:"+text[1:] if text in ("/create","/move","/edit") else "projects"
        return navigate(queue, actor, session, login.origin, [mode, 0])
    return handle_update(event, login.origin, login.session, queue.path, queue.namespace)


def send(bot, actor, messages):
    for text in messages:
        args = text if isinstance(text, tuple) else (text,)
        try:
            bot.send(actor, *args)
        except TransportError as exc:
            if exc.status == 429:
                time.sleep(exc.delay)
                bot.send(actor, *args)
            else:
                raise


def work(bot, queue, login):
    notices = Assignments(login, bot)
    while True:
        try:
            for actor in login.due():
                try:
                    notice = login.poll(actor)
                    if notice:
                        state = login.load(actor)
                        action = ("Мои проекты", ["projects", 0]) if state else ("Новый код", ["login"])
                        send(bot, actor, render(queue, actor, state.get("resource_subject", ""), notice, [[action]]))
                except Exception as exc:
                    print("Device poll:", type(exc).__name__, flush=True)
                    time.sleep(2)
            job = queue.claim()
            if job is None:
                notices.tick()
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
    for attempt in range(3):
        try:
            me = bot.call("getMe")
            if bot.call("getWebhookInfo")["url"]:
                raise RuntimeError("Webhook configured")
            break
        except TransportError as exc:
            if attempt == 2 or exc.status != "network":
                raise
            time.sleep(2)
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
