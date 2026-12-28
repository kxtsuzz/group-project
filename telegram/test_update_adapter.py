import json
import tempfile
import threading
import unittest
from pathlib import Path
from unittest.mock import patch

from update_adapter import handle_update


class UpdateDelivery(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.db = Path(self.tmp.name) / "ledger.sqlite"
        self.msg = {"update_id": 42, "message": {"chat": {"type":"private","id":7},
                    "from":{"id":7}, "text":"/create project-0 1 2 Title\nDetail"}}
        self.session = {"resource_subject":"subject","access_token":"fixture-token"}
        self.time = 1000

    def send(self):
        return handle_update(self.msg,"http://127.0.0.1:8181",lambda _: self.session,
                             self.db,"fixture-bot",now=lambda:self.time)

    def test_parallel_and_restart(self):
        began, release = threading.Event(), threading.Event()
        def slow(origin,token,route,body,*,idempotency_key):
            self.assertEqual(route,"/project-0/boards/1/tasks")
            self.assertEqual(json.loads(body),{"title":"Title","description":"Detail","column":2})
            self.assertTrue(idempotency_key.startswith("tg-"))
            began.set()
            if not release.wait(3):
                raise RuntimeError("test worker timed out")
            return {"id":9}
        with patch("update_adapter.request_json",side_effect=slow) as send:
            replies=[]
            first=threading.Thread(target=lambda:replies.extend(self.send()))
            first.start()
            try:
                self.assertTrue(began.wait(3))
                self.assertIn("обрабатывается",self.send()[0])
            finally:
                release.set()
                first.join(3)
            self.assertEqual(replies,["Карточка №9 создана."])
            self.assertEqual(self.send(),replies)
            self.assertEqual(send.call_count,1)
            self.session["resource_subject"]="different"
            self.assertIn("другие данные",self.send()[0])
            self.assertEqual(send.call_count,1)
        self.assertNotIn(b"fixture-token",self.db.read_bytes())

    def test_recovery_after_server_commit_before_ack(self):
        seen={}
        keys=[]
        def endpoint(origin,token,route,body,*,idempotency_key):
            keys.append(idempotency_key)
            row=seen.setdefault(idempotency_key,{"id":1})
            if len(keys)==1:
                raise SystemExit("simulated process death after remote commit")
            return row
        with patch("update_adapter.request_json",side_effect=endpoint):
            with self.assertRaises(SystemExit):
                self.send()
            self.assertIn("обрабатывается",self.send()[0])
            self.time+=31
            self.assertEqual(self.send(),["Карточка №1 создана."])
            self.assertEqual(self.send(),["Карточка №1 создана."])
        self.assertEqual(len(keys),2)
        self.assertEqual(keys[0],keys[1])
        self.assertEqual(len(seen),1)

    def test_different_payload_and_unbound_sender(self):
        with patch("update_adapter.request_json",return_value={"id":4}) as send:
            self.send()
            self.msg["message"]["text"]="/create project-0 1 2 Other"
            self.assertIn("другие данные",self.send()[0])
            self.msg["message"]["chat"]["id"]=99
            self.assertIn("личный чат",self.send()[0])
            self.assertEqual(send.call_count,1)
