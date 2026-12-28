import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch
from bot import reply
from ingress_queue import Queue
from transport import accept


class MenuTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.queue = Queue(Path(tmp.name)/"test", "bot")
        self.login = Mock(origin="https://example.test")
        self.login.session.return_value = {"resource_subject":"user", "access_token":"token"}
        self.index = 0
        self.pid = "x"*70
        self.board = {"id": 0, "name":"Разработка", "columns":[{"id":0,"name":"В работе"},{"id":3,"name":"Готово"}]}
        self.project = {"id":self.pid, "name":"Команда", "role":"Участник", "boards":[self.board]}
        self.projects = self.enterContext(patch("menu.read_projects", return_value=[self.project]))
        self.api = self.enterContext(patch("menu.request_json", return_value={
            "tasks":[{"id":i, "title":f"Задача {i}", "column":0} for i in range(1,10)]}))
        self.detail = self.enterContext(patch("menu.task_command", return_value=["Карточка"]))

    def submit(self, text):
        self.index += 1
        chat = {"type":"private", "id":17}
        sender = {"id":17}
        if text.startswith("nav:"):
            self.assertLessEqual(len(text.encode()),64)
            update = {"callback_query":{"data":text,"from":sender,"message":{"chat":chat}}}
        else:
            update = {"message":{"text":text,"from":sender,"chat":chat}}
        accept(self.queue, dict(update, update_id=self.index))
        job = self.queue.claim()
        result = reply(job, self.queue.event(job), self.login, self.queue)
        self.queue.mark(job,"done")
        self.result = result[-1]
        return self.result

    def button(self, name):
        return next(b["callback_data"] for row in self.result[1] for b in row if name in b["text"])

    def click(self, name):
        return self.submit(self.button(name))

    def test_select(self):
        self.submit("/start")
        self.click("Мои проекты")
        self.click("Команда")
        self.click("Разработка")
        self.click("Дальше")
        self.click("Задача 8")
        self.assertEqual(self.result[0],"Карточка")
        self.assertEqual(self.detail.call_args.args[0],["/task",self.pid,"0","8"])
        self.click("К задачам")
        self.button("Задача 9")

    def test_rebind_and_expiry(self):
        self.submit("/projects")
        key = self.button("Команда")
        self.login.session.return_value["resource_subject"]="another"
        self.assertIn("устарело", self.submit(key))
        self.submit("/projects")
        key = self.button("Команда")
        self.queue.now = lambda: 10**12
        self.assertIn("устарело", self.submit(key))
