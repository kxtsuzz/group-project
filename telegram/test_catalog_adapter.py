import unittest
from unittest.mock import patch
from catalog_adapter import CatalogError, endpoint, handle, pages


class CatalogCommands(unittest.TestCase):
    def test_navigation_without_network(self):
        projects = [{"id":"a-1","name":"Demo","boards":[{"id":0,"name":"Main"}]}]
        with patch("catalog_adapter.read_projects", return_value=projects) as read:
            self.assertEqual(handle("/projects","origin","secret"), ["Проекты:\nDemo\n/boards a-1"])
            self.assertEqual(handle("/boards a-1","origin","secret"), ["Доски проекта «Demo»:\n• Main\n/tasks a-1 0"])
            self.assertEqual(read.call_count,2)
            self.assertNotIn("Demo",handle("/boards a-2","origin","secret")[0])
            self.assertNotIn("secret",handle("/invalid secret","origin","secret")[0])

    def test_no_session_no_secrets(self):
        self.assertIn("вход",handle("/projects","http://127.0.0.1","")[0])
        for bad in ("http://remote.example","https://user:pass@example.org","https://example.org/x"):
            with self.assertRaises(ValueError):
                endpoint(bad)

    def test_unicode_message_size(self):
        lines=["🧪"*250]*21
        out=pages(lines)
        self.assertGreater(len(out),1)
        self.assertTrue(all(len(s.encode("utf-16-le"))<=8000 for s in out))

    def test_http_status_and_no_redirect(self):
        # Protocol fixture only; the separate Go integration test calls the real API.
        from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
        from threading import Thread
        calls = []
        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass
            def do_GET(self):
                calls.append(self.path)
                self.send_response(self.server.code)
                if self.server.code == 302:
                    self.send_header("Location", "/not-followed")
                self.end_headers()
        with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as srv:
            thread = Thread(target=srv.serve_forever, daemon=True)
            thread.start()
            try:
                for code, text in [(401, "Сессия недействительна"), (403, "Нет доступа"), (302, "Не удалось")]:
                    srv.code = code
                    message = handle("/projects", f"http://127.0.0.1:{srv.server_port}", "synthetic")[0]
                    self.assertIn(text, message)
                    self.assertNotIn("synthetic", message)
                self.assertEqual(calls, ["/api/v1/projects"] * 3)
            finally:
                srv.shutdown()
                thread.join(3)
