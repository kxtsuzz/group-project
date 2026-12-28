"""Negative transport checks only; not a substitute for the real AUT-30/PG acceptance test."""
import http.server
import json
import os
import pathlib
import subprocess
import sys
import threading
import time

def check(exe, behavior):
    visited = []
    secret = "synthetic-private-" + behavior

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *unused):
            pass

        def do_POST(self):
            visited.append(self.path)
            self.rfile.read(int(self.headers.get("Content-Length", 0)))
            if behavior == "timeout":
                time.sleep(8)
                return
            if behavior == "redirect":
                self.send_response(307)
                self.send_header("Location", "/must-not-be-followed")
            elif behavior == "oversize":
                self.send_response(200)
                self.send_header("Content-Length", str(65537))
            else:
                self.send_response(403)
            self.end_headers()
            if behavior == "denied":
                self.wfile.write(secret.encode())

    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()
    try:
        origin = "http://127.0.0.1:" + str(srv.server_port)
        env = dict(os.environ, TASKCLOUD_MCP_AUTH_ORIGIN=origin,
                   TASKCLOUD_MCP_RESOURCE_ORIGIN=origin, TASKCLOUD_MCP_CLIENT_ID="test",
                   TASKCLOUD_MCP_CLIENT_SECRET=secret, TASKCLOUD_MCP_SUBJECT_TOKEN=secret)
        payload = [
            {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"negative","version":"1"}}},
            {"jsonrpc":"2.0","method":"notifications/initialized"},
            {"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}
        ]
        result = subprocess.run([str(exe)],env=env,input="".join(json.dumps(v)+"\n" for v in payload).encode(),
                                capture_output=True,timeout=24,check=True)
        assert secret.encode() not in result.stdout + result.stderr
        replies = [json.loads(line) for line in result.stdout.splitlines()]
        assert next(v for v in replies if v.get("id")==2)["result"]["isError"] is True
        assert visited == ["/oauth2/token"]
    finally:
        srv.shutdown()
        srv.server_close()
        t.join(2)

if __name__ == "__main__":
    binary = pathlib.Path(sys.argv[1]).resolve(strict=True)
    for mode in ("denied","redirect","oversize","timeout"):
        check(binary, mode)
        print("PASS:",mode)