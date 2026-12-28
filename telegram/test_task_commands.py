import json
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Thread

from catalog_adapter import handle


class TaskTransport(unittest.TestCase):
    def test_http_read_move_and_denial(self):
        calls = []
        row = {"id": 7, "title": "Review", "column": 0, "description": "Check",
               "labels": ["work"], "assignees": [], "files": [{"name": "note.txt"}]}
        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass
            def reply(self, code, obj):
                self.send_response(code)
                self.end_headers()
                self.wfile.write(json.dumps(obj).encode())
            def do_GET(self):
                calls.append((self.command, self.path))
                if self.headers.get("Authorization") != "Bearer fixture":
                    return self.reply(401, {})
                self.reply(200, {"tasks": [row]} if self.path.endswith("/tasks") else row)
            def do_POST(self):
                calls.append((self.command, self.path))
                if self.headers.get("Authorization") != "Bearer fixture":
                    return self.reply(403, {})
                patch = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                if patch != {"column": 2}:
                    return self.reply(400, {})
                row["column"] = 2
                self.reply(200, row)
        with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as srv:
            th = Thread(target=srv.serve_forever, daemon=True)
            th.start()
            url = f"http://127.0.0.1:{srv.server_port}"
            base = "/api/v1/projects/a-0/boards/1/tasks"
            try:
                self.assertIn("/task a-0 1 7", handle("/tasks a-0 1",url,"fixture")[0])
                self.assertIn("note.txt", handle("/task a-0 1 7",url,"fixture")[0])
                self.assertIn("колонке 2",handle("/move a-0 1 7 2",url,"fixture")[0])
                self.assertEqual(calls,[("GET",base),("GET",base+"/7"),("POST",base+"/7/move")])
                self.assertIn("недействительна",handle("/task a-0 1 7",url,"expired")[0])
                self.assertIn("Нет доступа",handle("/move a-0 1 7 2",url,"viewer")[0])
                for c in ("/task ../other 1 7", "/move a-0 1 7 02", "/task a-0 1 0"):
                    self.assertIn("Формат:",handle(c,url,"fixture")[0])
                self.assertEqual(len(calls),5)
            finally:
                srv.shutdown()
                th.join(3)
