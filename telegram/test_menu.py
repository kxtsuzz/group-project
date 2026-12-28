import tempfile
import json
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

    def select_board(self, command):
        self.submit(command)
        self.click("Команда")
        self.click("Разработка")

    def test_create_and_cancel(self):
        self.select_board("/create")
        self.click("Готово")
        self.click("Отмена")
        self.click("Создать задачу")
        self.click("Готово")
        with patch("update_adapter.request_json", return_value={"id":25}) as create:
            self.submit("Заполнить отчёт\nПроверить срок")
            self.assertIn("№25 создана", self.result[0])
            self.assertEqual(create.call_args.args[2],f"/{self.pid}/boards/0/tasks")
            self.assertEqual(json.loads(create.call_args.args[3]),
                             {"column":3,"title":"Заполнить отчёт","description":"Проверить срок"})
            self.submit("случайный текст")
            self.assertEqual(create.call_count,1)

    def test_move(self):
        self.select_board("/move")
        self.api.return_value={"column":0,"title":"Задача 1"}
        self.click("Задача 1")
        self.detail.return_value=["Карточка №1 в колонке 3: Задача 1"]
        key=self.button("Готово")
        self.submit(key)
        self.assertIn("Готово", self.result[0])
        self.assertEqual(self.detail.call_args.args[0],["/move",self.pid,"0","1","3"])
        self.assertIn("устарело",self.submit(key))
        self.assertEqual(self.detail.call_count,1)

    def test_observer_and_commands(self):
        self.project["role"]="Наблюдатель"
        self.detail.return_value=["№1: Тест\nКолонка: 0\nОписание: тест"]
        for cmd in ("/boards","/tasks","/task","/projects"):
            self.select_board(cmd)
            self.assertNotIn("Создать",str(self.result))
            self.click("Задача 1")
            self.assertNotIn("Перенести",str(self.result))
            self.assertIn("Колонка: В работе",self.result[0])
        self.select_board("/create")
        self.assertIn("Нет прав",self.result[0])

    def test_login_and_help(self):
        self.login.session.return_value={}
        self.login.begin.return_value="code"
        self.submit("/help")
        self.assertEqual(self.click("Привязать аккаунт"),"code")
        self.assertEqual(self.submit("/login"),"code")
        self.assertIn("привяжи",self.submit("/status")[0])

    def test_patch(self):
        card={"id":1,"title":"Old","due":"2026-01-01","updated_at":"v1"}
        self.project["people"]={"u":"Катя"}
        with patch("editing.request_json",return_value=card) as api:
            self.select_board("/edit")
            self.click("Задача 1")
            self.click("Название")
            self.submit("Новое")
            self.assertEqual(json.loads(api.call_args.args[3]),{"title":"Новое"})
            self.assertEqual(api.call_args.kwargs["version"],"v1")
            self.click("Изменить ещё")
            self.click("Срок")
            self.assertIn("дату",self.submit("31.02.2027")[0])
            self.submit("17.05.2027")
            self.assertEqual(json.loads(api.call_args.args[3]),{"due":"2027-05-17"})
            self.click("Изменить ещё")
            self.click("Исполнители")
            self.click("Катя")
            self.assertEqual(json.loads(api.call_args_list[-2].args[3]),{"assignees":["u"]})
            self.click("К полям")
            self.click("Метки")
            self.click("Срочно")
            self.assertEqual(json.loads(api.call_args_list[-2].args[3]),{"labels":["urgent"]})
            self.click("К полям")
            self.click("Описание")
            card["updated_at"]="v2"
            self.assertIn("уже изменили",self.submit("Правка")[0])
            self.assertEqual(len(api.call_args.args),3)

    def test_viewer_cannot_edit(self):
        self.project["role"]="Наблюдатель"
        self.select_board("/edit")
        self.assertIn("Нет прав",self.click("Задача 1")[0])

    @patch.dict("os.environ", TASKCLOUD_TG_ADMIN_ID="17")
    def test_customize(self):
        self.assertNotIn("/admin", str(self.submit("/help")))
        self.submit("/admin")
        self.click("Мои проекты")
        self.click("Синий")
        self.click("Переименовать")
        self.assertIn("32", self.submit("x"*33)[0])
        self.submit("🚀 Рабочее место")
        self.queue = Queue(self.queue.path, "bot")
        self.submit("/start")
        self.assertEqual(self.result[1][0][0]["style"], "primary")
        self.project["name"] = "Мои проекты"
        self.click("Рабочее место")
        self.assertEqual(self.result[1][0][0]["text"], "Мои проекты")
        self.submit("/admin")
        self.click("Рабочее место")
        self.click("Вернуть исходный")
        self.submit("/start")
        self.assertEqual(self.result[1][0][0]["style"], "success")
        self.button("Мои проекты")

    def test_owner_required_on_every_click(self):
        with patch.dict("os.environ", TASKCLOUD_TG_ADMIN_ID="17"):
            self.submit("/admin")
            self.click("Мои проекты")
            key = self.button("Красный")
        with patch.dict("os.environ", TASKCLOUD_TG_ADMIN_ID="18"):
            self.assertIn("Нет доступа", self.submit(key))
            self.assertIn("Нет доступа", self.submit("/admin"))
        with patch.dict("os.environ", TASKCLOUD_TG_ADMIN_ID="17"):
            self.login.session.return_value = {}
            self.assertIn("Нет доступа", self.submit("/admin"))
