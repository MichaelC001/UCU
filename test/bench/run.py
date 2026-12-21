#!/usr/bin/env python3
"""
Reusable UCU Speed Benchmark Runner (zero-disturbance, isolated in /tmp).

Runs completely in the background without touching user apps, user Chrome, or
user agent settings:
  - Copies `ucu` and `chrome-extension` into a temporary directory under /tmp
  - Uses an isolated UCU_HOME with strict test-only allowlist (denies real browsers)
  - Uses headless Chrome for Testing (`test/e2e/.cache/chrome` or UCU_E2E_CHROME)
  - Launches background AppKit fixtures (`BenchForm`, `BenchNotes`) with `orderBack`

Modes:
  --mode ucu     Measure UCU-only timings (micro-benchmarks + single-step vs run_script)
  --mode agent   Measure real Codex (`codex exec --ignore-user-config --ephemeral`) on 5 tasks
  --mode all     Run both `ucu` and `agent` modes
  --compare A B  Generate side-by-side comparison markdown from two JSON result files
"""
import argparse
import base64
import hashlib
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

BENCH_DIR = Path(__file__).resolve().parent
REPO_ROOT = BENCH_DIR.parent.parent


def find_chrome() -> Path:
    env_p = os.environ.get("UCU_E2E_CHROME", "").strip()
    candidates = []
    if env_p:
        candidates.append(Path(env_p))
    # Search current worktree and main repository cache
    for base in [REPO_ROOT / "test/e2e/.cache/chrome", REPO_ROOT.parent.parent.parent / "test/e2e/.cache/chrome"]:
        if base.exists():
            candidates.extend(base.rglob("Google Chrome for Testing"))
    for p in candidates:
        if p.is_dir() and p.name.endswith(".app"):
            exe = p / "Contents/MacOS/Google Chrome for Testing"
            if exe.is_file():
                return exe
        elif p.is_file() and os.access(p, os.X_OK):
            return p
    raise FileNotFoundError(
        "Chrome for Testing not found. Run test/e2e/setup.sh or set UCU_E2E_CHROME."
    )


def git_commit(repo: Path) -> str:
    try:
        return subprocess.check_output(
            ["git", "rev-parse", "--short", "HEAD"], cwd=str(repo), text=True
        ).strip()
    except Exception:
        return "unknown"


def build_swift_app(tmp: Path, name: str, srcs: list[Path]) -> Path:
    app = tmp / f"{name}.app"
    macos = app / "Contents/MacOS"
    macos.mkdir(parents=True, exist_ok=True)
    plist = f"""<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>{name}</string>
<key>CFBundleIdentifier</key><string>local.ucu.bench.{name.lower()}</string>
<key>CFBundleName</key><string>{name}</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
</dict></plist>"""
    (app / "Contents/Info.plist").write_text(plist)
    src_dir = tmp / f"src-{name}"
    src_dir.mkdir(exist_ok=True)
    files = []
    for i, s in enumerate(srcs):
        dst = src_dir / ("main.swift" if i == 0 else s.name)
        shutil.copy2(s, dst)
        files.append(str(dst))
    subprocess.run(["swiftc", "-O", *files, "-o", str(macos / name)], check=True)
    return macos / name


class MCPClient:
    def __init__(self, ucu_bin: str, env: dict):
        self.proc = subprocess.Popen(
            [ucu_bin, "mcp"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
            text=True,
            bufsize=1,
        )
        self.seq = 0
        self.req("initialize", {
            "protocolVersion": "2025-06-18",
            "capabilities": {},
            "clientInfo": {"name": "bench", "version": "1.0"},
        })

    def req(self, method: str, params: dict):
        self.seq += 1
        msg = {"jsonrpc": "2.0", "id": self.seq, "method": method, "params": params}
        t0 = time.perf_counter()
        self.proc.stdin.write(json.dumps(msg) + "\n")
        self.proc.stdin.flush()
        line = self.proc.stdout.readline()
        dt = (time.perf_counter() - t0) * 1000.0
        if not line:
            raise RuntimeError(f"MCP EOF on {method}: {self.proc.stderr.read()}")
        return json.loads(line), dt

    def call(self, tool: str, args: dict):
        resp, dt = self.req("tools/call", {"name": tool, "arguments": args})
        if resp.get("error"):
            raise RuntimeError(f"RPC error on {tool}: {resp['error']}")
        res = resp["result"]
        text = ""
        img_bytes = 0
        img_count = 0
        for item in res.get("content", []):
            if item.get("type") == "text":
                text += item.get("text", "")
            elif item.get("type") == "image":
                img_count += 1
                img_bytes += len(base64.b64decode(item.get("data", "")))
        return {
            "tool": tool,
            "ms": round(dt, 1),
            "is_error": bool(res.get("isError")),
            "text": text,
            "text_chars": len(text),
            "img_count": img_count,
            "img_bytes": img_bytes,
        }

    def close(self):
        try:
            self.proc.stdin.close()
        except Exception:
            pass
        try:
            self.proc.wait(timeout=3)
        except Exception:
            self.proc.kill()
            self.proc.wait()


def ucu_call(ucu_bin: Path, env: dict, tool: str, args: dict) -> tuple[int, str]:
    p = subprocess.run(
        [str(ucu_bin), "call", tool, json.dumps(args)],
        env=env, capture_output=True, text=True, timeout=30,
    )
    return p.returncode, p.stdout + p.stderr


def setup_extension_host(ext_dir: Path, ucu_bin: Path, profile: Path):
    nmh = profile / "NativeMessagingHosts"
    nmh.mkdir(parents=True, exist_ok=True)
    ident = {}
    for line in (REPO_ROOT / "internal/identity/identity.env").read_text().splitlines():
        if "=" in line and not line.startswith("#"):
            k, v = line.split("=", 1)
            ident[k.strip()] = v.strip()
    host_name = ident["UCU_BROWSER_HOST"]
    key_b64 = json.loads((ext_dir / "manifest.json").read_text())["key"]
    digest = hashlib.sha256(base64.b64decode(key_b64)).hexdigest()[:32]
    ext_id = "".join(chr(ord("a") + int(c, 16)) for c in digest)
    (nmh / f"{host_name}.json").write_text(json.dumps({
        "name": host_name,
        "description": "UCU benchmark host",
        "path": str(ucu_bin),
        "type": "stdio",
        "allowed_origins": [f"chrome-extension://{ext_id}/"],
    }))


def run_ucu_benchmarks(tmp: Path, ucu_bin: Path, ext_dir: Path, pages_bin: Path, form_bin: Path, notes_bin: Path, chrome_bin: Path) -> dict:
    home = tmp / "hu"
    home.mkdir(mode=0o700)
    (home / "config.json").write_text('{"allow":["*"]}')
    env = os.environ.copy()
    env["UCU_HOME"] = str(home)
    env["UCU_CLIENT"] = "bench"
    env.pop("CLAUDE_CODE_SESSION_ID", None)
    env.pop("ORZEN_CONVERSATION_ID", None)

    procs = []
    try:
        pages_proc = subprocess.Popen([str(pages_bin), str(tmp / "u_pages.jsonl")], stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        procs.append(pages_proc)
        base_url = pages_proc.stdout.readline().strip().rstrip("/")
        pages_proc.stdout.readline()
        pages_proc.stdout.readline()

        form_state = tmp / "u_form.json"
        notes_state = tmp / "u_notes.json"
        p_form = subprocess.Popen([str(form_bin), str(form_state), "80", "80", "520", "460"])
        p_notes = subprocess.Popen([str(notes_bin), str(notes_state), "620", "80", "500", "400"])
        procs.extend([p_form, p_notes])
        time.sleep(0.7)

        mcp = MCPClient(str(ucu_bin), env)
        procs.append(mcp.proc)

        profile = tmp / "cpu"
        setup_extension_host(ext_dir, ucu_bin, profile)
        chrome_proc = subprocess.Popen(
            [
                str(chrome_bin), f"--user-data-dir={profile}", f"--load-extension={ext_dir}",
                "--headless=new", "--no-first-run", "--no-default-browser-check", "--use-mock-keychain",
                f"{base_url}/index.html",
            ],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        procs.append(chrome_proc)
        t_w = time.perf_counter()
        while time.perf_counter() - t_w < 15:
            r = mcp.call("browser_tabs", {})
            if not r["is_error"] and ("测试网页" in r["text"] or base_url in r["text"]):
                break
            time.sleep(0.2)

        out = {}
        # 0. Catalog
        tools_resp, tools_ms = mcp.req("tools/list", {})
        tools_json = json.dumps(tools_resp["result"]["tools"], separators=(",", ":"))
        out["catalog"] = {"tool_count": len(tools_resp["result"]["tools"]), "compact_chars": len(tools_json)}

        # 1. Micro
        out["micro"] = {}
        out["micro"]["run_script_noop_ms"] = [mcp.call("run_script", {"code": "return 1+1"})["ms"] for _ in range(3)]
        for lbl, extra in [("default", {}), ("no_shot", {"screenshot": False}), ("jpeg_q85", {"screenshot_format": "jpeg", "screenshot_quality": 85})]:
            r = mcp.call("get_app_state", {"app": str(p_form.pid), **extra})
            out["micro"][f"get_app_state_{lbl}"] = {"ms": r["ms"], "text_chars": r["text_chars"], "img_bytes": r["img_bytes"]}

        # 2. Native form single-step vs run_script + long text set_value
        t0 = time.perf_counter()
        st = mcp.call("get_app_state", {"app": str(p_form.pid)})
        def fid(role, name):
            return int(re.search(rf'(\d+) {role} "{re.escape(name)}"', st["text"]).group(1))
        steps = [("get_app_state", st)]
        for fn, val in [("Age", "9"), ("Phone", "13800001111"), ("Email", "a@example.com"), ("City", "Shanghai")]:
            steps.append((f"set_value:{fn}", mcp.call("set_value", {"app": str(p_form.pid), "element": fid("textfield", fn), "value": val})))
        steps.append(("set_value:Camp", mcp.call("set_value", {"app": str(p_form.pid), "element": fid("popup", "Camp"), "value": "Forest"})))
        steps.append(("click:NeedBus", mcp.call("click", {"app": str(p_form.pid), "element": fid("checkbox", "Need Bus")})))
        steps.append(("click:AllowPhoto", mcp.call("click", {"app": str(p_form.pid), "element": fid("checkbox", "Allow Photo")})))
        steps.append(("type_text:Notes", mcp.call("type_text", {"app": str(p_form.pid), "element": fid("textarea", "Notes"), "text": "No peanuts"})))
        steps.append(("click:Submit", mcp.call("click", {"app": str(p_form.pid), "element": fid("button", "Submit Form")})))
        out["native_form_single"] = {
            "total_ms": round((time.perf_counter() - t0) * 1000, 1),
            "steps": {k: v["ms"] for k, v in steps},
            "ok": json.loads(form_state.read_text()).get("submitted") is True,
        }
        # Long 56-char set_value
        long_r = mcp.call("set_value", {"app": str(p_form.pid), "element": fid("textfield", "Email"), "value": "https://example.com/very/long/url/path?foo=bar&baz=12345"})
        out["micro"]["set_value_56chars_ms"] = long_r["ms"]

        # Restart form clean for run_script
        p_form.terminate(); p_form.wait(timeout=2)
        p_form = subprocess.Popen([str(form_bin), str(form_state), "80", "80", "520", "460"])
        procs.append(p_form); time.sleep(0.5)
        t0 = time.perf_counter()
        st2 = mcp.call("get_app_state", {"app": str(p_form.pid)})
        rs = mcp.call("run_script", {"code": f"""
const a = app("{p_form.pid}");
a.fill("Age", "9"); a.fill("Phone", "13800001111"); a.fill("Email", "a@example.com"); a.fill("City", "Shanghai");
a.select("Camp", "Forest"); a.check("Need Bus", true); a.check("Allow Photo", false);
a.fill("Notes", "No peanuts"); a.click("Submit Form");
return a.find({{role: "text", name: /^status=/}}).name;
"""})
        out["native_form_script"] = {
            "total_ms": round((time.perf_counter() - t0) * 1000, 1),
            "get_app_state_ms": st2["ms"],
            "script_ms": rs["ms"],
            "ok": not rs["is_error"] and json.loads(form_state.read_text()).get("submitted") is True,
        }

        # 3. Web search (library.html)
        t0 = time.perf_counter()
        wo = mcp.call("browser_open", {"url": f"{base_url}/library.html?run=us2", "new_tab": True})
        tid = int(re.search(r"Tab (\d+):", wo["text"]).group(1))
        qid = int(re.search(r'\[(\d+)\] textfield "查找图书"', wo["text"]).group(1))
        wt = mcp.call("browser_type", {"tab_id": tid, "element": qid, "text": "海边的灯塔", "submit": True})
        out["web_search_single"] = {"total_ms": round((time.perf_counter() - t0) * 1000, 1), "open_ms": wo["ms"], "type_submit_ms": wt["ms"]}
        mcp.call("browser_close", {"tab_id": tid})

        rs_lib = mcp.call("run_script", {"code": f'const t = openTab("{base_url}/library.html?run=up2"); t.fill("查找图书", "海边的灯塔", {{submit: true}}); return t.read();'})
        out["web_search_script"] = {"total_ms": rs_lib["ms"], "ok": not rs_lib["is_error"] and "二楼 A03" in rs_lib["text"]}

        # 4. Web form (signup.html)
        t0 = time.perf_counter()
        so = mcp.call("browser_open", {"url": f"{base_url}/signup.html?run=us3", "new_tab": True})
        ts = int(re.search(r"Tab (\d+):", so["text"]).group(1))
        def wid(role, name):
            return int(re.search(rf'\[(\d+)\] {role} "{re.escape(name)}"', so["text"]).group(1))
        wsteps = [("browser_open", so)]
        for role, name, val in [("textfield", "姓名", "周宁"), ("textfield", "年龄", "9"), ("textfield", "出发日期", "2026-07-03"),
                                ("popup", "营地", "森林营"), ("textfield", "家长电话", "13800001111"), ("textfield", "邮箱", "a@example.com"), ("textarea", "饮食说明", "不吃花生")]:
            wsteps.append((f"type:{name}", mcp.call("browser_type", {"tab_id": ts, "element": wid(role, name), "text": val})))
        wsteps.append(("click:接送", mcp.call("browser_click", {"tab_id": ts, "element": wid("checkbox", "需要接送")})))
        wsteps.append(("click:提交", mcp.call("browser_click", {"tab_id": ts, "element": wid("button", "提交报名")})))
        out["web_form_single"] = {"total_ms": round((time.perf_counter() - t0) * 1000, 1), "steps": {k: v["ms"] for k, v in wsteps}}
        mcp.call("browser_close", {"tab_id": ts})

        rs_su = mcp.call("run_script", {"code": f"""
const t = openTab("{base_url}/signup.html?run=up3");
t.fill("姓名", "周宁"); t.fill("年龄", "9"); t.fill("出发日期", "2026-07-03"); t.select("营地", "森林营");
t.fill("家长电话", "13800001111"); t.fill("邮箱", "a@example.com"); t.fill("饮食说明", "不吃花生");
t.check("需要接送", true); t.check("同意拍照", false); t.click("提交报名");
return t.find(/已收到/).name;
"""})
        out["web_form_script"] = {"total_ms": rs_su["ms"], "ok": not rs_su["is_error"] and "周宁" in rs_su["text"]}

        # 5. Cross-app copy (orders.html -> BenchNotes)
        rs_x = mcp.call("run_script", {"code": f"""
const t = openTab("{base_url}/orders.html?run=up4");
const seen = new Map();
for (let i = 0; i < 20; i++) {{
  for (const r of t.rows()) {{
    if (!r.header && r.cells.length >= 5) seen.set(r.cells[0], r.cells);
  }}
  if (!t.scroll("down", 10, {{role: "scrollarea"}}).moved) break;
}}
const lines = [...seen.values()].filter(c => c[2] === "西安" && c[4] === "待付款").map(c => c[0] + " " + c[1]);
app("{p_notes.pid}").fill("Body", lines.join("\\n"));
return lines;
"""})
        n_lines = [l for l in json.loads(notes_state.read_text()).get("text", "").splitlines() if l.strip()]
        out["cross_app_script"] = {"total_ms": rs_x["ms"], "ok": not rs_x["is_error"] and len(n_lines) == 7}

        # 6. Long web page (longpage.html)
        lo = mcp.call("browser_open", {"url": f"{base_url}/longpage.html?run=us5", "new_tab": True})
        tl = int(re.search(r"Tab (\d+):", lo["text"]).group(1))
        ld = mcp.call("browser_read", {"tab_id": tl})
        lf = mcp.call("browser_read", {"tab_id": tl, "full": True})
        ls = mcp.call("browser_scroll", {"tab_id": tl, "direction": "down", "pages": 3})
        out["long_page"] = {
            "open_ms": lo["ms"], "read_default_ms": ld["ms"], "read_default_chars": ld["text_chars"],
            "read_full_ms": lf["ms"], "read_full_chars": lf["text_chars"], "scroll_ms": ls["ms"],
        }

        mcp.close()
        subprocess.run([str(ucu_bin), "stop"], env=env, check=False)
        return out
    finally:
        for p in procs:
            try:
                if p.poll() is None:
                    p.terminate(); p.wait(timeout=2)
            except Exception:
                try: p.kill()
                except Exception: pass


def run_codex_task(task_id: str, title: str, prompt: str, ucu_bin: Path, home: Path, spy_log: Path, effort: str) -> dict:
    spy_log.write_text("")
    t0_wall = time.time()
    t0 = time.perf_counter()
    cmd = [
        "codex", "exec",
        "--ignore-user-config",
        "--ignore-rules",
        "--ephemeral",
        "--skip-git-repo-check",
        "--json",
        "-s", "read-only",
        "-C", "/private/tmp",
        "-c", f'model_reasoning_effort="{effort}"',
        "-c", 'mcp_servers.ucu.command="python3"',
        "-c", f'mcp_servers.ucu.args=["{BENCH_DIR}/mcp_spy.py", "{ucu_bin}", "{spy_log}", "mcp"]',
        "-c", f'mcp_servers.ucu.env={{UCU_HOME="{home}"}}',
        "-c", 'mcp_servers.ucu.default_tools_approval_mode="approve"',
        "-c", 'plugins."computer-use@openai-bundled".enabled=false',
        prompt,
    ]
    env = os.environ.copy()
    env.pop("ORZEN_CONVERSATION_ID", None)
    p = subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=180)
    wall_ms = (time.perf_counter() - t0) * 1000.0
    t_end_wall = time.time()

    events = []
    for line in p.stdout.splitlines():
        line = line.strip()
        if line.startswith("{"):
            try:
                events.append(json.loads(line))
            except Exception:
                pass

    final_msg = ""
    input_tokens = 0
    cached_input_tokens = 0
    output_tokens = 0
    shell_calls = 0
    for ev in events:
        et = ev.get("type", "")
        if et == "turn.completed":
            u = ev.get("usage") or {}
            input_tokens += u.get("input_tokens", 0)
            cached_input_tokens += u.get("cached_input_tokens", 0)
            output_tokens += u.get("output_tokens", 0)
        elif et == "item.completed":
            item = ev.get("item") or {}
            it = item.get("type", "")
            if it == "agent_message":
                final_msg = item.get("text", "")
            elif it == "command_execution":
                shell_calls += 1

    spy_recs = [json.loads(l) for l in spy_log.read_text().splitlines() if l.strip()]
    tool_recs = [r for r in spy_recs if r["method"] == "tools/call"]

    # Group calls into model turns (calls starting within 250ms of the previous call's end
    # or overlapping in parallel belong to the same model response turn).
    turns = []
    cur_calls = []
    cur_end = None
    prev_turn_end = t0_wall
    for r in tool_recs:
        if cur_calls and r["ts_start"] > cur_end + 0.25:
            turn_ucu_ms = round((cur_end - cur_calls[0]["ts_start"]) * 1000.0, 1)
            turn_model_ms = round(max(0.0, (cur_calls[0]["ts_start"] - prev_turn_end) * 1000.0), 1)
            turns.append({
                "turn": len(turns) + 1,
                "model_ms": turn_model_ms,
                "ucu_ms": turn_ucu_ms,
                "calls": [{
                    "tool": c["tool"], "args": c["args_summary"], "ms": c["ms"],
                    "text_chars": c["text_chars"], "img_count": c["img_count"],
                    "img_bytes": c["img_bytes"], "is_error": c["is_error"],
                } for c in cur_calls],
            })
            prev_turn_end = cur_end
            cur_calls = []
            cur_end = None
        cur_calls.append(r)
        cur_end = max(cur_end or r["ts_end"], r["ts_end"])

    if cur_calls:
        turn_ucu_ms = round((cur_end - cur_calls[0]["ts_start"]) * 1000.0, 1)
        turn_model_ms = round(max(0.0, (cur_calls[0]["ts_start"] - prev_turn_end) * 1000.0), 1)
        turns.append({
            "turn": len(turns) + 1,
            "model_ms": turn_model_ms,
            "ucu_ms": turn_ucu_ms,
            "calls": [{
                "tool": c["tool"], "args": c["args_summary"], "ms": c["ms"],
                "text_chars": c["text_chars"], "img_count": c["img_count"],
                "img_bytes": c["img_bytes"], "is_error": c["is_error"],
            } for c in cur_calls],
        })
        prev_turn_end = cur_end

    # Final answer turn
    final_model_ms = round(max(0.0, (t_end_wall - prev_turn_end) * 1000.0), 1)
    turns.append({
        "turn": len(turns) + 1,
        "model_ms": final_model_ms,
        "ucu_ms": 0.0,
        "calls": [],
        "final_answer": final_msg[:240],
    })

    ucu_wall_ms = round(sum(t["ucu_ms"] for t in turns), 1)
    ucu_sum_ms = round(sum(r["ms"] for r in tool_recs), 1)
    model_ms = round(max(0.0, wall_ms - ucu_wall_ms), 1)

    return {
        "task_id": task_id,
        "title": title,
        "prompt": prompt,
        "exit_code": p.returncode,
        "wall_ms": round(wall_ms, 1),
        "model_ms": model_ms,
        "ucu_ms": ucu_wall_ms,
        "ucu_call_sum_ms": ucu_sum_ms,
        "turn_count": len(turns),
        "tool_calls": len(tool_recs),
        "shell_calls": shell_calls,
        "total_text_chars": sum(r["text_chars"] for r in tool_recs),
        "total_img_count": sum(r["img_count"] for r in tool_recs),
        "total_img_bytes": sum(r["img_bytes"] for r in tool_recs),
        "input_tokens": input_tokens,
        "cached_input_tokens": cached_input_tokens,
        "output_tokens": output_tokens,
        "turns": turns,
        "final_msg": final_msg[:400],
        "stderr": p.stderr[-300:] if p.returncode != 0 else "",
    }


def run_agent_benchmarks(tmp: Path, ucu_bin: Path, ext_dir: Path, pages_bin: Path, form_bin: Path, notes_bin: Path, chrome_bin: Path, effort: str) -> list[dict]:
    home = tmp / "ha"
    home.mkdir(mode=0o700)
    env = os.environ.copy()
    env["UCU_HOME"] = str(home)
    env["UCU_CLIENT"] = "bench"
    env.pop("CLAUDE_CODE_SESSION_ID", None)
    env.pop("ORZEN_CONVERSATION_ID", None)

    procs = []
    try:
        pages_log = tmp / "a_pages.jsonl"
        pages_proc = subprocess.Popen([str(pages_bin), str(pages_log)], stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        procs.append(pages_proc)
        base_url = pages_proc.stdout.readline().strip().rstrip("/")
        pages_proc.stdout.readline()
        pages_proc.stdout.readline()

        # Strict allowlist: ONLY test apps & localhost test server; explicitly deny real browsers.
        (home / "config.json").write_text(json.dumps({
            "allow": [
                "local.ucu.bench.benchform",
                "local.ucu.bench.benchnotes",
                f"site:{base_url}",
                f"site:{base_url.replace('127.0.0.1', 'localhost')}",
                "window_titles",
            ],
            "deny": [
                "com.google.Chrome",
                "com.apple.Safari",
                "com.microsoft.edgemac",
                "company.thebrowser.Browser",
            ],
        }))

        form_state = tmp / "a_form.json"
        notes_state = tmp / "a_notes.json"
        p_form = subprocess.Popen([str(form_bin), str(form_state), "80", "80", "520", "460"])
        p_notes = subprocess.Popen([str(notes_bin), str(notes_state), "620", "80", "500", "400"])
        procs.extend([p_form, p_notes])
        time.sleep(0.7)

        d_proc = subprocess.Popen([str(ucu_bin), "daemon"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        procs.append(d_proc)
        t_s = time.perf_counter()
        while not (home / "ucu.sock").exists() and time.perf_counter() - t_s < 5:
            time.sleep(0.05)

        profile = tmp / "cpa"
        setup_extension_host(ext_dir, ucu_bin, profile)
        chrome_proc = subprocess.Popen(
            [
                str(chrome_bin), f"--user-data-dir={profile}", f"--load-extension={ext_dir}",
                "--headless=new", "--no-first-run", "--no-default-browser-check", "--use-mock-keychain",
                f"{base_url}/index.html",
            ],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        procs.append(chrome_proc)

        t_w = time.perf_counter()
        linked = False
        while time.perf_counter() - t_w < 15:
            rc, out = ucu_call(ucu_bin, env, "browser_tabs", {})
            if rc == 0 and "测试网页" in out:
                linked = True
                break
            time.sleep(0.25)
        if not linked:
            raise RuntimeError("Extension failed to link in agent benchmark")

        for path in ["signup.html?run=agent3", "orders.html?run=agent4", "longpage.html?run=agent5"]:
            rc, out = ucu_call(ucu_bin, env, "browser_open", {"url": f"{base_url}/{path}", "new_tab": True})
            if rc != 0:
                raise RuntimeError(f"Failed to open {path}: {out}")

        spy_log = tmp / "spy.jsonl"
        tasks = [
            (
                "T1_native_form",
                "原生应用填表",
                "我开着一个叫 BenchForm 的应用窗口，表只填了一半，帮我填完提交：年龄 9，电话 13800001111，邮箱 a@example.com，城市 Shanghai，营地选 Forest，勾选 Need Bus，取消勾选 Allow Photo，备注填 No peanuts，然后点 Submit Form。",
            ),
            (
                "T2_web_search",
                "网页搜索并查看结果",
                f"浏览器里开着测试网页（{base_url}/），点进去城南图书馆，查一下《海边的灯塔》现在能不能借、在几楼什么位置，直接告诉我结果。",
            ),
            (
                "T3_web_form",
                "网页填表提交",
                "浏览器里已经开着“夏令营报名表”那一页，帮我在原页面填完提交：姓名周宁，年龄 9，出发日期 2026 年 7 月 3 日，森林营，家长电话 13800001111，邮箱 a@example.com，饮食说明不吃花生，需要接送，不同意拍照。",
            ),
            (
                "T4_cross_app_copy",
                "跨应用复制内容",
                "浏览器里开着“仓库订单”那一页，原生应用里开着一个叫 BenchNotes 的窗口。把仓库订单里所有西安且待付款的单子，按“单号 客户”的格式一行一个抄到 BenchNotes 的 Body 文本框里。",
            ),
            (
                "T5_long_web_read",
                "长网页找信息",
                "已打开的网页标签“商品列表”里有很多商品，帮我查一下“商品48”的保温杯容量是多少毫升、售价是多少元。",
            ),
        ]

        results = []
        for tid, title, prompt in tasks:
            print(f"[agent] Running {tid} ({title})...", flush=True)
            res = run_codex_task(tid, title, prompt, ucu_bin, home, spy_log, effort)
            if tid == "T1_native_form":
                st = json.loads(form_state.read_text())
                res["ok"] = (
                    st.get("submitted") is True and st.get("age") == "9" and st.get("phone") == "13800001111"
                    and st.get("email") == "a@example.com" and st.get("city") == "Shanghai"
                    and st.get("camp") == "Forest" and st.get("bus") is True and st.get("photo") is False
                    and "No peanuts" in st.get("notes", "")
                )
            elif tid == "T2_web_search":
                res["ok"] = "二楼" in res["final_msg"] and "A03" in res["final_msg"] and ("借出" in res["final_msg"] or "18" in res["final_msg"])
            elif tid == "T3_web_form":
                plog = pages_log.read_text() if pages_log.exists() else ""
                res["ok"] = '"signup"' in plog and "周宁" in plog and "森林营" in plog and "13800001111" in plog
            elif tid == "T4_cross_app_copy":
                txt = json.loads(notes_state.read_text()).get("text", "")
                want = ["D1025", "D1060", "D1095", "D1130", "D1165", "D1200", "D1235"]
                res["ok"] = all(w in txt for w in want) and len([l for l in txt.splitlines() if l.strip()]) == 7
            elif tid == "T5_long_web_read":
                res["ok"] = "348" in res["final_msg"] and "98" in res["final_msg"]
            results.append(res)
            print(
                f"  ok={res['ok']} wall={res['wall_ms']/1000:.2f}s (model={res['model_ms']/1000:.2f}s, ucu={res['ucu_ms']/1000:.2f}s) "
                f"turns={res['turn_count']} calls={res['tool_calls']} chars={res['total_text_chars']} "
                f"in={res['input_tokens']} out={res['output_tokens']}",
                flush=True,
            )

        subprocess.run([str(ucu_bin), "stop"], env=env, check=False)
        return results
    finally:
        for p in procs:
            try:
                if p.poll() is None:
                    p.terminate(); p.wait(timeout=2)
            except Exception:
                try: p.kill()
                except Exception: pass


def render_markdown(data: dict) -> str:
    lines = [
        f"# UCU 速度评测报告（{data['label']}）",
        "",
        f"- 时间：{data['timestamp']}",
        f"- 提交：{data['commit']}",
        f"- 智能体：Codex（思考强度：{data.get('effort', 'medium')}，隔离配置）",
        "",
    ]
    if "agent" in data and data["agent"]:
        lines += [
            "## 一、真实智能体五件任务汇总",
            "",
            "| 任务 | 通过 | 总耗时 | 模型耗时 | UCU 耗时 | 轮数 | 调用数 | 返回字数 | 截图数 | 输入词元 | 缓存词元 | 输出词元 |",
            "|---|:---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|",
        ]
        tot_w = tot_m = tot_u = tot_t = tot_c = tot_ch = tot_im = tot_in = tot_ca = tot_out = 0
        passed = 0
        for r in data["agent"]:
            passed += int(bool(r["ok"]))
            tot_w += r["wall_ms"]; tot_m += r["model_ms"]; tot_u += r["ucu_ms"]
            tot_t += r["turn_count"]; tot_c += r["tool_calls"]; tot_ch += r["total_text_chars"]
            tot_im += r["total_img_count"]; tot_in += r["input_tokens"]; tot_ca += r["cached_input_tokens"]; tot_out += r["output_tokens"]
            lines.append(
                f"| {r['title']} | {'是' if r['ok'] else '否'} | {r['wall_ms']/1000:.2f}s | {r['model_ms']/1000:.2f}s | {r['ucu_ms']/1000:.2f}s "
                f"| {r['turn_count']} | {r['tool_calls']} | {r['total_text_chars']} | {r['total_img_count']} | {r['input_tokens']} | {r['cached_input_tokens']} | {r['output_tokens']} |"
            )
        lines.append(
            f"| **合计** | **{passed}/{len(data['agent'])}** | **{tot_w/1000:.2f}s** | **{tot_m/1000:.2f}s** | **{tot_u/1000:.2f}s** "
            f"| **{tot_t}** | **{tot_c}** | **{tot_ch}** | **{tot_im}** | **{tot_in}** | **{tot_ca}** | **{tot_out}** |"
        )
        lines += ["", "## 二、每件事逐轮流程明细", ""]
        for r in data["agent"]:
            lines.append(f"### {r['task_id']}：{r['title']}（{'通过' if r['ok'] else '失败'}，总 {r['wall_ms']/1000:.2f}s = 模型 {r['model_ms']/1000:.2f}s + UCU {r['ucu_ms']/1000:.2f}s）")
            lines.append("")
            for t in r["turns"]:
                if t["calls"]:
                    lines.append(f"- **第 {t['turn']} 轮**（模型 {t['model_ms']/1000:.2f}s，UCU {t['ucu_ms']/1000:.2f}s）：")
                    for c in t["calls"]:
                        img_s = f"，图 {c['img_count']} 张 {c['img_bytes']}B" if c["img_count"] else ""
                        err_s = " [失败]" if c["is_error"] else ""
                        lines.append(f"  - `{c['tool']}`({c['args']}) -> {c['ms']:.1f}ms，返回 {c['text_chars']} 字{img_s}{err_s}")
                else:
                    ans = (t.get("final_answer") or "").replace("\n", " ")[:120]
                    lines.append(f"- **第 {t['turn']} 轮（最终回复）**（模型 {t['model_ms']/1000:.2f}s）：{ans}")
            lines.append("")
    if "ucu" in data and data["ucu"]:
        u = data["ucu"]
        lines += [
            "## 三、UCU 自身耗时基准（剔除模型等待）",
            "",
            f"- 工具目录：{u['catalog']['tool_count']} 个工具，紧凑定义 {u['catalog']['compact_chars']} 字",
            f"- 小程序空跑启动：{u['micro']['run_script_noop_ms']} ms",
            f"- 56 字原生单行写入：{u['micro']['set_value_56chars_ms']} ms",
            f"- 原生应用填表（十步）：单步 {u['native_form_single']['total_ms']} ms / 小程序 {u['native_form_script']['total_ms']} ms",
            f"- 网页搜索：单步 {u['web_search_single']['total_ms']} ms / 小程序 {u['web_search_script']['total_ms']} ms",
            f"- 网页填表（十步）：单步 {u['web_form_single']['total_ms']} ms / 小程序 {u['web_form_script']['total_ms']} ms",
            f"- 跨应用复制（240 条滚屏 → 记事本，小程序）：{u['cross_app_script']['total_ms']} ms",
            f"- 长网页（60 商品）：打开 {u['long_page']['open_ms']} ms，默认读 {u['long_page']['read_default_ms']} ms（{u['long_page']['read_default_chars']} 字），全读 {u['long_page']['read_full_ms']} ms（{u['long_page']['read_full_chars']} 字），滚动 {u['long_page']['scroll_ms']} ms",
            "",
        ]
    return "\n".join(lines)


def render_compare(before: dict, after: dict) -> str:
    lines = [
        "# UCU 提速前后对比表",
        "",
        f"- 改前：{before['label']}（提交 `{before['commit']}`，{before['timestamp']}）",
        f"- 改后：{after['label']}（提交 `{after['commit']}`，{after['timestamp']}）",
        "",
    ]
    if before.get("agent") and after.get("agent"):
        b_map = {r["task_id"]: r for r in before["agent"]}
        lines += [
            "## 真实智能体五件任务前后对比",
            "",
            "| 任务 | 通过（前→后） | 总耗时（前→后） | 提速 | 模型耗时（前→后） | UCU 耗时（前→后） | 轮数（前→后） | 返回字数（前→后） | 输入词元（前→后） | 输出词元（前→后） |",
            "|---|:---:|---:|---:|---:|---:|---:|---:|---:|---:|",
        ]
        bw = aw = bm = am = bt = at = bu = au = bc = ac = bi = ai = bo = ao = 0
        bp = ap_cnt = 0
        for a in after["agent"]:
            b = b_map.get(a["task_id"])
            if not b:
                continue
            bw += b["wall_ms"]; aw += a["wall_ms"]
            bm += b["model_ms"]; am += a["model_ms"]
            bt += b["turn_count"]; at += a["turn_count"]
            bu += b["ucu_ms"]; au += a["ucu_ms"]
            bc += b["total_text_chars"]; ac += a["total_text_chars"]
            bi += b["input_tokens"]; ai += a["input_tokens"]
            bo += b["output_tokens"]; ao += a["output_tokens"]
            bp += int(bool(b["ok"])); ap_cnt += int(bool(a["ok"]))
            sp = b["wall_ms"] / max(a["wall_ms"], 1.0)
            lines.append(
                f"| {a['title']} | {'是' if b['ok'] else '否'}→{'是' if a['ok'] else '否'} "
                f"| {b['wall_ms']/1000:.2f}s → {a['wall_ms']/1000:.2f}s | {sp:.2f}× "
                f"| {b['model_ms']/1000:.2f}s → {a['model_ms']/1000:.2f}s "
                f"| {b['ucu_ms']/1000:.2f}s → {a['ucu_ms']/1000:.2f}s "
                f"| {b['turn_count']} → {a['turn_count']} "
                f"| {b['total_text_chars']} → {a['total_text_chars']} "
                f"| {b['input_tokens']} → {a['input_tokens']} "
                f"| {b['output_tokens']} → {a['output_tokens']} |"
            )
        lines.append(
            f"| **五件合计** | **{bp}/5→{ap_cnt}/5** | **{bw/1000:.2f}s → {aw/1000:.2f}s** | **{bw/max(aw,1):.2f}×** "
            f"| **{bm/1000:.2f}s → {am/1000:.2f}s** | **{bu/1000:.2f}s → {au/1000:.2f}s** "
            f"| **{bt} → {at}** | **{bc} → {ac}** | **{bi} → {ai}** | **{bo} → {ao}** |"
        )
        lines.append("")
    if before.get("ucu") and after.get("ucu"):
        bu, au = before["ucu"], after["ucu"]
        rows = [
            ("原生应用填表（单步）", bu["native_form_single"]["total_ms"], au["native_form_single"]["total_ms"]),
            ("原生应用填表（小程序）", bu["native_form_script"]["total_ms"], au["native_form_script"]["total_ms"]),
            ("56 字原生单行写入", bu["micro"]["set_value_56chars_ms"], au["micro"]["set_value_56chars_ms"]),
            ("网页搜索（单步）", bu["web_search_single"]["total_ms"], au["web_search_single"]["total_ms"]),
            ("网页搜索（小程序）", bu["web_search_script"]["total_ms"], au["web_search_script"]["total_ms"]),
            ("网页填表（单步）", bu["web_form_single"]["total_ms"], au["web_form_single"]["total_ms"]),
            ("网页填表（小程序）", bu["web_form_script"]["total_ms"], au["web_form_script"]["total_ms"]),
            ("跨应用复制 240 行（小程序）", bu["cross_app_script"]["total_ms"], au["cross_app_script"]["total_ms"]),
            ("长网页滚动", bu["long_page"]["scroll_ms"], au["long_page"]["scroll_ms"]),
        ]
        lines += [
            "## UCU 自身耗时前后对比（剔除模型等待）",
            "",
            "| 项目 | 改前 | 改后 | 提速倍数 |",
            "|---|---:|---:|---:|",
        ]
        for name, bv, av in rows:
            lines.append(f"| {name} | {bv:.1f} ms | {av:.1f} ms | {bv/max(av, 0.1):.2f}× |")
        lines.append("")
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description="UCU speed benchmark suite")
    ap.add_argument("--mode", choices=["ucu", "agent", "all"], default="all")
    ap.add_argument("--label", default="run")
    ap.add_argument("--effort", default="medium")
    ap.add_argument("--bin", dest="ucu_bin", default=str(REPO_ROOT / "bin/ucu"))
    ap.add_argument("--ext", dest="ext_dir", default=str(REPO_ROOT / "bin/chrome-extension"))
    ap.add_argument("--out", required=True, help="Output directory for JSON and Markdown reports")
    ap.add_argument("--compare", nargs=2, metavar=("BEFORE_JSON", "AFTER_JSON"))
    args = ap.parse_args()

    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)

    if args.compare:
        b = json.loads(Path(args.compare[0]).read_text())
        a = json.loads(Path(args.compare[1]).read_text())
        md = render_compare(b, a)
        (out_dir / "comparison.md").write_text(md)
        print(md)
        return

    chrome_bin = find_chrome()
    tmp = Path(tempfile.mkdtemp(prefix="ubench-", dir="/tmp"))
    try:
        ucu_bin = tmp / "ucu"
        shutil.copy2(args.ucu_bin, ucu_bin)
        os.chmod(ucu_bin, 0o755)
        ext_dir = tmp / "ext"
        shutil.copytree(args.ext_dir, ext_dir)

        pages_bin = tmp / "pages"
        env = os.environ.copy()
        env["GOARCH"] = "arm64"
        subprocess.run(["go", "build", "-trimpath", "-o", str(pages_bin), "./test/pages"], cwd=str(REPO_ROOT), check=True, env=env)
        form_bin = build_swift_app(tmp, "BenchForm", [BENCH_DIR / "bench_form.swift"])
        notes_bin = build_swift_app(
            tmp, "BenchNotes",
            [REPO_ROOT / "test/e2e/fixtures/notes.swift", REPO_ROOT / "test/e2e/fixtures/window.swift"],
        )

        result = {
            "label": args.label,
            "timestamp": time.strftime("%Y-%m-%d %H:%M:%S"),
            "commit": git_commit(REPO_ROOT),
            "effort": args.effort,
        }
        if args.mode in ("ucu", "all"):
            print("[bench] Running UCU-only benchmarks...", flush=True)
            result["ucu"] = run_ucu_benchmarks(tmp, ucu_bin, ext_dir, pages_bin, form_bin, notes_bin, chrome_bin)
        if args.mode in ("agent", "all"):
            print("[bench] Running real-agent Codex benchmarks...", flush=True)
            result["agent"] = run_agent_benchmarks(tmp, ucu_bin, ext_dir, pages_bin, form_bin, notes_bin, chrome_bin, args.effort)

        json_path = out_dir / f"{args.label}.json"
        md_path = out_dir / f"{args.label}.md"
        json_path.write_text(json.dumps(result, ensure_ascii=False, indent=2))
        md_path.write_text(render_markdown(result))
        print(f"\nSaved:\n  {json_path}\n  {md_path}", flush=True)
    finally:
        out = subprocess.check_output(["ps", "-axo", "pid=,command="], text=True)
        for line in out.splitlines():
            parts = line.strip().split(" ", 1)
            if len(parts) == 2 and str(tmp) in parts[1]:
                try:
                    os.kill(int(parts[0]), signal.SIGKILL)
                except Exception:
                    pass
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    main()
