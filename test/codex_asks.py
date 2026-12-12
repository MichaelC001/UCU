#!/usr/bin/env python3
"""Whether Codex itself asks before it runs a UCU tool.

Runs the real Codex (codex app-server) with its own settings folder and a stand-in for the
model on this machine, which calls one UCU tool; needs no sign-in and reads nothing of yours.
Prints CODEX ASKS for a question of Codex's own, then the tool's result. The app named in the
call does not exist, so UCU does nothing and shows no banner.

    codex_asks.py <ucu command> [tool] [a line for UCU's table in Codex's settings]...
    codex_asks.py bin/ucu drag
    codex_asks.py bin/ucu drag 'default_tools_approval_mode = "approve"'

Tried with Codex 0.177.0, 2026-12-12.
"""
import http.server, json, os, queue, subprocess, sys, tempfile, threading

ucu = os.path.abspath(sys.argv[1])
tool = sys.argv[2] if len(sys.argv) > 2 else "drag"


class Model(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["content-length"])))
        if body["input"][-1].get("type") == "function_call_output":
            item = {"type": "message", "role": "assistant", "id": "m1", "content": [{"type": "output_text", "text": "done"}]}
        else:
            item = {"type": "function_call", "id": "f1", "call_id": "c1", "namespace": "mcp__ucu", "name": tool,
                    "arguments": json.dumps({"app": "NoSuchApp"})}
        usage = {"input_tokens": 1, "input_tokens_details": None, "output_tokens": 1, "output_tokens_details": None, "total_tokens": 2}
        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.end_headers()
        for e in ({"type": "response.created", "response": {"id": "r1"}},
                  {"type": "response.output_item.done", "output_index": 0, "item": item},
                  {"type": "response.completed", "response": {"id": "r1", "usage": usage}}):
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n".encode())


# Short: UCU's socket is in it.
with tempfile.TemporaryDirectory(prefix="ucu", dir="/tmp" if os.path.isdir("/tmp") else None, ignore_cleanup_errors=True) as home:
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    with open(os.path.join(home, "config.toml"), "w", encoding="utf-8") as f:
        f.write(f"""model = "gpt-5.5"
model_provider = "local"
[model_providers.local]
name = "local"
base_url = "http://127.0.0.1:{server.server_port}/v1"
wire_api = "responses"
[mcp_servers.ucu]
command = {json.dumps(ucu)}
args = ["mcp"]
env = {{ UCU_HOME = {json.dumps(home)} }}
""" + "\n".join(sys.argv[3:]) + "\n")
    codex = subprocess.Popen(["codex", "app-server"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                             text=True, encoding="utf-8", env=dict(os.environ, CODEX_HOME=home))
    messages = queue.Queue()
    threading.Thread(target=lambda: [messages.put(json.loads(line)) for line in codex.stdout], daemon=True).start()

    def send(**message):
        codex.stdin.write(json.dumps(message) + "\n")
        codex.stdin.flush()

    def until(done):
        while True:
            m = messages.get(timeout=60)
            if "method" in m and "id" in m:
                print("CODEX ASKS:", m["params"].get("message") or m["method"])
                send(id=m["id"], result={"action": "accept", "content": {}})
            elif m.get("method") == "item/completed" and m["params"]["item"]["type"] == "mcpToolCall":
                print("UCU:", json.dumps(m["params"]["item"].get("error") or m["params"]["item"].get("result"))[:200])
            elif "error" in m:
                sys.exit(m["error"])
            if done(m):
                return m

    try:
        send(id=1, method="initialize", params={"clientInfo": {"name": "codex_asks", "version": "1"}})
        until(lambda m: m.get("id") == 1)
        send(method="initialized")
        send(id=2, method="thread/start", params={"cwd": home, "approvalPolicy": "on-request", "sandbox": "read-only"})
        thread = until(lambda m: m.get("id") == 2)["result"]["thread"]["id"]
        send(id=3, method="turn/start", params={"threadId": thread, "input": [{"type": "text", "text": "go"}]})
        until(lambda m: m.get("method") == "turn/completed")
    finally:
        codex.terminate()
        codex.wait()
        subprocess.run([ucu, "stop"], env=dict(os.environ, UCU_HOME=home), stdout=subprocess.DEVNULL)
