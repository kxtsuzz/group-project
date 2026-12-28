"""Exercise a compiled TaskCloud MCP process via newline-delimited JSON-RPC."""
import argparse
import json
import os
import subprocess
import sys

def main():
    cli = argparse.ArgumentParser()
    cli.add_argument("exe")
    cli.add_argument("--live-read", action="store_true",
                     help="one read-only list_projects call using an explicitly configured synthetic session")
    args = cli.parse_args()
    def request(i, method, params=None):
        obj = {"jsonrpc": "2.0", "id": i, "method": method}
        if params is not None:
            obj["params"] = params
        return obj
    sequence = [
        request(0,"tools/list"),
        request(1,"initialize",{"protocolVersion":"2025-11-25","clientInfo":{"name":"fixture-client","version":"1"},"capabilities":{}}),
        {"jsonrpc":"2.0","method":"notifications/initialized"},
        request("tools","tools/list"),
        request(3,"tools/call",{"name":"move_task","arguments":{"project":"1"*64+"-0","board":0,"task":1,"column":0,"confirmed":False}}),
        request(4,"unknown/method"), request(5,"ping"),
    ]
    if args.live_read:
        sequence.append(request(6,"tools/call",{"name":"list_projects","arguments":{}}))
    binary = os.path.abspath(args.exe)
    payload = "".join(json.dumps(x)+"\n" for x in sequence)
    proc = subprocess.run([binary], input=payload.encode(), stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, timeout=30, check=False)
    if proc.returncode != 0:
        raise RuntimeError("MCP process failed; raw output not logged")
    replies = [json.loads(line) for line in proc.stdout.splitlines()]
    assert len(replies) == len(sequence)-1
    by_id = {r["id"]:r for r in replies}
    assert by_id[0]["error"]["code"] == -32002
    assert by_id[1]["result"]["protocolVersion"] == "2025-11-25"
    assert "tools" in by_id[1]["result"]["capabilities"]
    declared = {t["name"]:t for t in by_id["tools"]["result"]["tools"]}
    assert set(declared) == {"list_projects","list_boards","list_tasks","get_task","create_task","update_task","move_task"}
    for name, tool in declared.items():
        schema = tool["inputSchema"]
        for field, spec in schema["properties"].items():
            assert spec.get("description", "").strip(), (name, field)
        assert set(schema["required"]) <= schema["properties"].keys(), name
    for key in ("create_task","update_task","move_task"):
        assert "confirmed" in declared[key]["inputSchema"]["required"]
    assert by_id[3]["error"]["code"] == -32602
    assert by_id[4]["error"]["code"] == -32601
    assert by_id[5]["result"] == {}
    if args.live_read:
        result = by_id[6]["result"]
        assert not result["isError"]
        assert isinstance(json.loads(result["content"][0]["text"])["projects"],list)
    print("MCP stdio smoke passed.")
if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        sys.exit("MCP smoke failed: " + type(exc).__name__)
