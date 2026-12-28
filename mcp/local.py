"""Local Windows MCP launcher. Only the C++ server writes to stdout."""
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import win32crypt

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "telegram"))
from device_login import Login

ORIGIN = "https://127.0.0.1:9443"
PRIVATE = ROOT.parent / "local-https"


class MCPLogin(Login):
    resource = ORIGIN + "/mcp"
    display_name = "TaskCloud MCP"


def connect(login, interactive):
    state = login.session(1)
    if state or not interactive:
        return state
    print(login.begin(1), file=sys.stderr, flush=True)
    while True:
        time.sleep(login.load(1)["interval"])
        if login.poll(1):
            return login.session(1)


def serve(exe, env, login, state, source, output):
    # Keep one stdio connection. Replay only the handshake after token rotation.
    handshake = []
    proc = None

    def exchange(line):
        proc.stdin.write(line)
        proc.stdin.flush()
        answer = proc.stdout.readline()
        if not answer:
            raise EOFError()
        return answer

    def stop():
        if proc:
            proc.stdin.close()
            proc.stdout.close()
            proc.wait(timeout=5)

    try:
        while line := source.readline(262146):
            if not line.endswith(b"\n") or len(line) > 262145:
                raise ValueError("Invalid MCP frame")
            try:
                msg = json.loads(line)
            except ValueError:
                msg = None
            valid = isinstance(msg, dict) and msg.get("jsonrpc") == "2.0" and isinstance(msg.get("method"), str)
            if not proc or state["expires"] <= time.time() + 30:
                if proc:
                    stop()
                    proc = None
                    state = login.session(1, margin=30)
                    if not state:
                        return 1
                env["TASKCLOUD_MCP_SUBJECT_TOKEN"] = state["access_token"]
                proc = subprocess.Popen([str(exe)], env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
                if handshake:
                    if "result" not in json.loads(exchange(handshake[0])):
                        raise ValueError("Initialization failed")
                    if len(handshake) == 2:
                        proc.stdin.write(handshake[1])
            if valid and "id" not in msg:
                proc.stdin.write(line)
                proc.stdin.flush()
                if msg["method"] == "notifications/initialized" and len(handshake) == 1:
                    handshake.append(line)
                continue
            reply = exchange(line)
            if valid and msg["method"] == "initialize" and not handshake and "result" in json.loads(reply):
                handshake.append(line)
            output.write(reply)
            output.flush()
        return 0
    finally:
        stop()


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "--serve"
    if mode not in ("--serve", "--login", "--check"):
        return 2
    blob = bytes.fromhex((PRIVATE / "mcp-client.dpapi").read_text("ascii"))
    client = json.loads(win32crypt.CryptUnprotectData(blob, None, None, None, 1)[1].decode("utf-16-le"))
    login = MCPLogin(PRIVATE / "mcp-session.sqlite", "mcp", ORIGIN, client["id"], client["secret"])
    state = connect(login, mode == "--login")
    if not state:
        print("Нет активного входа. Запусти local.py --login и подтверди код.", file=sys.stderr)
        return 1
    if mode == "--login":
        print("Вход в TaskCloud MCP выполнен.", file=sys.stderr)
        return 0
    env = os.environ.copy()
    env.update(TASKCLOUD_MCP_CLIENT_ID=login.client, TASKCLOUD_MCP_CLIENT_SECRET=login.secret,
               TASKCLOUD_MCP_SUBJECT_TOKEN=state["access_token"],
               TASKCLOUD_MCP_AUTH_ORIGIN=ORIGIN, TASKCLOUD_MCP_RESOURCE_ORIGIN=ORIGIN)
    exe = ROOT.parent / "taskcloud-mcp-fields.exe"
    if mode == "--check":
        return subprocess.call([sys.executable, "-B", str(ROOT / "mcp/protocol_smoke.py"),
                                str(exe), "--live-read"], env=env)
    return serve(exe, env, login, state, sys.stdin.buffer, sys.stdout.buffer)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception:
        print("Ошибка MCP. Проверь локальный HTTPS, регистрацию и сборку сервера.", file=sys.stderr)
        sys.exit(1)
