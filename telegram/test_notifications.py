from pathlib import Path
from unittest import TestCase
from unittest.mock import Mock, patch
import tempfile
from device_login import Login
from notifications import Assignments, notice_choice


class NotificationTests(TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.login = Login(Path(folder.name)/"test.db","test","https://example.test","client","secret")
        self.login.save(7, {"access_token":"access","resource_subject":"subject","linked_at":100,"expires":10**11})
        self.bot = Mock()
        self.task = {"at":101,"title":"Review","id":9,"due":"2027-01-03"}
        self.board = {"id":2,"name":"Board","assignments":[self.task]}
        self.projects = [{"id":"project","name":"Project","boards":[self.board]}]
        self.api = self.enterContext(patch("notifications.request_json",return_value={"projects":self.projects}))

    def test_notices(self):
        Assignments(self.login,self.bot).tick()
        self.api.assert_called_once_with("https://example.test","access","?assignments=mine")
        self.assertEqual(self.bot.send.call_args.args[0],7)
        self.assertIn("Review",self.bot.send.call_args.args[1])
        self.assertIn("2027-01-03",self.bot.send.call_args.args[1])
        key=self.bot.send.call_args.args[2][0][0]["callback_data"]
        self.assertEqual(notice_choice(self.login,7,"subject",key),["task","project","2","9",0])
        self.assertIsNone(notice_choice(self.login,8,"subject",key))
        self.assertIsNone(notice_choice(self.login,7,"other",key))
        self.task["title"]="Changed"
        Assignments(self.login,self.bot).tick()
        self.assertEqual(self.bot.send.call_count,1)
        self.task["at"]=102
        Assignments(self.login,self.bot).tick()
        self.assertEqual(self.bot.send.call_count,2)

    def test_retry_and_logout(self):
        self.task["at"]=99
        notices=Assignments(self.login,self.bot)
        notices.check(7)
        self.bot.send.assert_not_called()
        self.task["at"]=103
        self.bot.send.side_effect=OSError()
        with self.assertRaises(OSError):
            notices.check(7)
        self.bot.send.side_effect=None
        notices.check(7)
        self.assertEqual(self.bot.send.call_count,2)
        self.login.save(7,{})
        self.task["at"]=104
        notices.check(7)
        self.assertEqual(self.bot.send.call_count,2)
