"""Opt-in independent SDK acceptance. Reads only synthetic fixture settings over stdin."""
import asyncio
import json
import os
import sys
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

async def check(cfg):
    env = dict(cfg["env"])
    params = StdioServerParameters(command=cfg["exe"], args=[], env=env)
    with open(os.devnull, "w") as quiet:
        async with stdio_client(params, errlog=quiet) as (reader, writer):
            async with ClientSession(reader, writer) as client:
                await client.initialize()
                names = {x.name for x in (await client.list_tools()).tools}
                if not {"get_task", "update_task"} <= names:
                    raise ValueError("discovery")
                args = {"project": cfg["project"], "board": 1, "task": 1}
                async def call(name, values):
                    obj = await client.call_tool(name, values)
                    if obj.is_error or len(obj.content) != 1:
                        raise ValueError("tool")
                    return json.loads(obj.content[0].text)
                row = await call("get_task", args)
                if row["id"] != 1 or row["title"] != cfg["title"] or row["description"] != cfg["before"]:
                    raise ValueError("source mismatch")
                await call("update_task", dict(args, description=cfg["after"], confirmed=True))
                row = await call("get_task", args)
                if row["description"] != cfg["after"] or row["column"] != 2:
                    raise ValueError("edit mismatch")

if __name__ == "__main__":
    try:
        asyncio.run(check(json.load(sys.stdin)))
    except Exception:
        sys.exit("SDK acceptance failed (details redacted)")
    print("OFFICIAL SDK E2E PASS")
