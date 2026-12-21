#!/usr/bin/env python3
"""A minimal MCP client (streamable HTTP), for the observability MCP server's evidence.

    obs_mcp.py <url> tools [<tool>]           print the names of the tools offered, one per line
                                              (after <tool>, its input schema)
    obs_mcp.py <url> call <tool> '<json>'     call a tool, print its text result

Exit status: 0 the tool answered, 1 the tool or the server refused (message on stderr), 2 usage.
"""
import json
import sys
import urllib.error
import urllib.request

HEADERS = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}


def post(url, body, session=None):
    headers = dict(HEADERS)
    if session:
        headers["Mcp-Session-Id"] = session
    req = urllib.request.Request(url, json.dumps(body).encode(), headers)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read().decode()
            ctype = resp.headers.get("Content-Type", "")
            sid = resp.headers.get("Mcp-Session-Id") or session
    except urllib.error.HTTPError as e:
        raise SystemExit(f"HTTP {e.code}: {e.read().decode()[:300]}") from None
    if not raw.strip():
        return sid, None
    if "text/event-stream" in ctype:
        events = [line[5:].strip() for line in raw.splitlines() if line.startswith("data:")]
        return sid, json.loads(events[-1])
    return sid, json.loads(raw)


def connect(url):
    sid, _ = post(url, {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-03-26", "capabilities": {}, "clientInfo": {"name": "evidence", "version": "1"}}})
    post(url, {"jsonrpc": "2.0", "method": "notifications/initialized"}, sid)
    return sid


def main(argv):
    if len(argv) < 3 or argv[2] not in ("tools", "call") or (argv[2] == "call" and len(argv) != 5):
        print(__doc__, file=sys.stderr)
        return 2
    url, cmd = argv[1], argv[2]
    sid = connect(url)
    if cmd == "tools":
        _, reply = post(url, {"jsonrpc": "2.0", "id": 2, "method": "tools/list"}, sid)
        for tool in reply["result"]["tools"]:
            print(tool["name"])
            if len(argv) == 4 and tool["name"] == argv[3]:
                print(json.dumps(tool.get("inputSchema", {}).get("properties", {})))
        return 0
    _, reply = post(url, {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                          "params": {"name": argv[3], "arguments": json.loads(argv[4])}}, sid)
    if "error" in reply:
        print(reply["error"].get("message", reply["error"]), file=sys.stderr)
        return 1
    result = reply["result"]
    text = "\n".join(c.get("text", "") for c in result.get("content", []))
    if result.get("isError"):
        print(text, file=sys.stderr)
        return 1
    print(text)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
