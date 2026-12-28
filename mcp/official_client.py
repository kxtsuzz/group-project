"""Official MCP SDK stdio client for synthetic acceptance sessions."""
import asyncio
import json
import os
import sys
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

async def main():
    fixture = json.load(sys.stdin)
    allowed = {"TASKCLOUD_MCP_" + k for k in ("AUTH_ORIGIN","RESOURCE_ORIGIN","CLIENT_ID","CLIENT_SECRET","SUBJECT_TOKEN")}
    env = fixture.get("env", {})
    if not isinstance(env, dict) or not set(env).issubset(allowed):
        raise ValueError("unexpected environment")
    params = StdioServerParameters(command=os.path.abspath(sys.argv[1]), args=[], env=env)
    async with stdio_client(params) as (read, write):
        async with ClientSession(read, write) as session:
            await session.initialize()
            tools = await session.list_tools()
            names = {t.name for t in tools.tools}
            if names != {"list_projects","list_boards","list_tasks","get_task","create_task","move_task","update_task"}:
                raise ValueError("unexpected tools")
            results = []
            for call in fixture["calls"]:
                if call["name"] not in names:
                    raise ValueError("unexpected tool")
                response = await session.call_tool(call["name"], arguments=call["arguments"])
                results.append({"isError": response.is_error, "content":[v.model_dump(mode="json", exclude_none=True) for v in response.content]})
            print(json.dumps(results,ensure_ascii=True))
if __name__ == "__main__":
    try:
        asyncio.run(main())
    except Exception as error:
        sys.exit("Official SDK operation failed: " + type(error).__name__)