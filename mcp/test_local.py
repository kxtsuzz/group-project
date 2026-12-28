"""Exercise the local stdio launcher with a real C++ child and synthetic credentials."""
import io
import json
import os
import unittest
from unittest.mock import Mock

import local


class LocalSessionTest(unittest.TestCase):
    def test_rotate_and_resume(self):
        login = Mock()
        login.session.return_value = {"expires": 2**32, "access_token": "second"}
        calls = [
            {"id": 1, "method": "initialize", "params": {"protocolVersion": "2025-11-25",
                "clientInfo": {"name": "test", "version": "1"}, "capabilities": {}}},
            {"method": "notifications/initialized"},
            {"id": 2, "method": "tools/list"},
        ]
        lines = [(json.dumps(dict(c, jsonrpc="2.0"))+"\n").encode() for c in calls]
        state = {"expires": 2**32, "access_token": "first"}

        class Input:
            def readline(self, limit):
                if len(lines) == 1:
                    state["expires"] = 0
                return lines.pop(0) if lines else b""

        out = io.BytesIO()
        exe = local.ROOT.parent / "taskcloud-mcp-fields.exe"
        self.assertEqual(local.serve(exe, os.environ.copy(), login, state, Input(), out), 0)
        login.session.assert_called_once_with(1, margin=30)
        replies = [json.loads(line) for line in out.getvalue().splitlines()]
        self.assertEqual([r["id"] for r in replies], [1, 2])
        self.assertEqual(len(replies[1]["result"]["tools"]), 7)
