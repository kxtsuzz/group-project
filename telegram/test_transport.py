import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock
from ingress_queue import Queue
from transport import accept, Telegram, TransportError


class TransportTest(unittest.TestCase):
    def test_inbox(self):
        with tempfile.TemporaryDirectory() as tmp:
            q = Queue(Path(tmp) / "inbox", "unit")
            msg = {"chat": {"id": 18, "type": "private"}, "from": {"id": 18}, "text": "/projects"}
            for changed in ({"from": {"id": 22}}, {"forward_origin": {}},
                            {"chat": {"id": 18, "type": "group"}}, {"from": {"id": 18, "is_bot": True}}):
                accept(q, {"update_id": 1, "message": msg | changed})
            self.assertIsNone(q.claim())
            for _ in range(2):
                accept(q, {"update_id": 2, "message": msg})
            job = q.claim()
            self.assertEqual(q.event(job)["message"]["text"], "/projects")
            q.mark(job, "done")
            self.assertIsNone(q.claim())
            accept(q, {"update_id": 3, "message": msg | {"text": "private text"}})
            self.assertEqual(q.event(q.claim())["message"]["text"], "/help")

    def test_redact_transport_error(self):
        token = "123456:" + "x" * 36
        tg = Telegram(token)
        tg.opener = Mock()
        tg.opener.open.side_effect = OSError(token)
        with self.assertRaises(TransportError) as caught:
            tg.send(18, "test")
        self.assertNotIn(token, str(caught.exception))
