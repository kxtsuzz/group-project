from contextlib import closing
import json
import sqlite3
import tempfile
import threading
import unittest
from pathlib import Path
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import patch
import update_adapter
from ingress_queue import Queue, work_one


class Ingress(unittest.TestCase):
    def setUp(self):
        temp=tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path=Path(temp.name)/"inbox.db"; self.ledger=Path(temp.name)/"deliveries.db"
        self.clock=1000
        self.open=lambda: Queue(self.path,"fixture",now=lambda:self.clock)
        self.q=self.open()

    def event(self,i,user,text):
        return {"update_id":i,"token":"DO_NOT_STORE","message":{"from":{"id":user,"first_name":"DO_NOT_STORE"},
                "chat":{"id":user,"type":"private"},"text":text},"session":{"access_token":"DO_NOT_STORE"}}

    def test_fifo_concurrency(self):
        for i,actor in [(101,1),(102,1),(98,2)]:
            self.assertTrue(self.q.enqueue_update(self.event(i,actor,"/projects")))
        claims=[]
        def claim():claims.append(self.open().claim())
        threads=[threading.Thread(target=claim) for _ in range(3)]
        for w in threads:w.start()
        for w in threads:w.join()
        self.assertEqual(sorted(j.update_id for j in claims if j),[98,101])
        self.clock+=61
        first=next(j for j in claims if j and j.update_id==101)
        newer=self.open().claim()
        self.assertEqual(newer.update_id,101)
        self.assertFalse(self.q.mark(first,"done"))
        self.assertTrue(self.q.mark(newer,"done"))
        self.assertEqual(self.q.claim().update_id,102)

    def test_durable_payload_real_http_retry(self):
        rows={}; headers=[]
        class Server(BaseHTTPRequestHandler):
            def log_message(self,*args):pass
            def do_POST(self):
                if self.path!="/api/v1/projects/p-0/boards/1/tasks" or self.headers.get("Authorization")!="Bearer fixture-secret":
                    self.send_error(403);return
                key=self.headers.get("Idempotency-Key");headers.append(key)
                payload=json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                rows.setdefault(key,payload)
                self.send_response(201);self.end_headers();self.wfile.write(b'{"id":17}')
        with ThreadingHTTPServer(("127.0.0.1",0),Server) as srv:
            thread=threading.Thread(target=srv.serve_forever,daemon=True);thread.start()
            try:
                event=self.event(1,7,"/create p-0 1 2 Title\nBody")
                self.q.enqueue_update(event)
                self.assertFalse(self.q.enqueue_update(event))
                with self.assertRaises(ValueError): self.q.enqueue_update(self.event(1,7,"/projects"))
                def run():
                    return work_one(self.open(),None,"http://127.0.0.1:"+str(srv.server_port),
                                    lambda actor:{"resource_subject":"s","access_token":"fixture-secret"},self.ledger)
                real=update_adapter.request_json
                def crash(*args,**kw):
                    real(*args,**kw)
                    raise SystemExit("fixture crash after HTTP 201, before local receipt")
                with patch("update_adapter.request_json",side_effect=crash):
                    with self.assertRaises(SystemExit):run()
                self.assertIsNone(run())
                self.clock+=65
                self.assertEqual(run(),(1,"done",["Карточка №17 создана."]))
                self.assertIsNone(run())
                self.assertEqual(len(headers),2);self.assertEqual(headers[0],headers[1])
                self.assertEqual(list(rows.values()),[{"title":"Title","description":"Body","column":2}])
                with closing(sqlite3.connect(self.path)) as db:
                    self.assertEqual(db.execute("SELECT phase,payload FROM incoming").fetchone(),("done",None))
                for f in (self.path,self.ledger):
                    for secret in (b"fixture-secret",b"DO_NOT_STORE"):
                        self.assertNotIn(secret,f.read_bytes())
            finally:
                srv.shutdown();thread.join(3)
