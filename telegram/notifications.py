"""Private assignment notices. Read only the current subject's active assignments."""
import hashlib
from appearance import button, palette
import json
import secrets
import time
from contextlib import closing

from catalog_adapter import label, request_json


class Assignments:
    def __init__(self, login, bot):
        self.login, self.bot = login, bot
        self.next_check = 0
        with closing(login.db()) as db:
            db.execute("""CREATE TABLE IF NOT EXISTS notified(
                       event TEXT PRIMARY KEY, sent_at INTEGER NOT NULL)""")
            db.execute("""CREATE TABLE IF NOT EXISTS notice_buttons(
                key TEXT PRIMARY KEY, ns TEXT, actor INTEGER, subject TEXT, action TEXT, expires INTEGER)""")

    def tick(self):
        if time.monotonic() < self.next_check:
            return
        self.next_check = time.monotonic() + 15
        with closing(self.login.db()) as db:
            actors = db.execute("SELECT actor FROM links WHERE ns=? AND due IS NULL",
                                (self.login.ns,)).fetchall()
        for actor, in actors:
            try:
                self.check(actor)
            except Exception as exc:
                print("Assignment check:", type(exc).__name__, flush=True)

    def check(self, actor):
        session = self.login.session(actor)
        if not session:
            return
        subject = session["resource_subject"]
        data = request_json(self.login.origin, session["access_token"], "?assignments=mine")
        for project in data["projects"]:
            for board in project["boards"]:
                for task in board.get("assignments", []):
                    if task["at"] < session.get("linked_at", 0):
                        continue
                    identity = (self.login.ns, actor, subject, project["id"], board["id"], task["id"], task["at"])
                    event = hashlib.sha256(repr(identity).encode()).hexdigest()
                    with closing(self.login.db()) as db:
                        if db.execute("SELECT 1 FROM notified WHERE event=?", (event,)).fetchone():
                            continue
                        text = (f"Тебе назначили задачу\n\n{label(task['title'])}\n"
                                f"{label(project['name'])} › {label(board['name'])}")
                        if task.get("due"):
                            text += "\nСрок: " + task["due"]
                        key = "nav:" + secrets.token_urlsafe(12)
                        action = ["task", project["id"], str(board["id"]), str(task["id"]), 0]
                        db.execute("INSERT INTO notice_buttons VALUES(?,?,?,?,?,?)",
                                   (key, self.login.ns, actor, subject, json.dumps(action), int(time.time())+86400))
                        self.bot.send(actor, text, [[button(palette(db), "Открыть задачу", key)]])
                        db.execute("INSERT OR IGNORE INTO notified VALUES(?,?)", (event, int(time.time())))


def notice_choice(login, actor, subject, key):
    with closing(login.db()) as db:
        row = db.execute("SELECT action FROM notice_buttons WHERE key=? AND ns=? AND actor=? AND subject=? AND expires>?",
                         (key,login.ns,actor,subject,time.time())).fetchone()
    return json.loads(row[0]) if row else None
