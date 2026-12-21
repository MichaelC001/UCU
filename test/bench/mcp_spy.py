#!/usr/bin/env python3
"""Transparent MCP stdio proxy that logs per-call latency, arg summaries, and payload sizes."""
import base64
import json
import subprocess
import sys
import threading
import time

real_bin = sys.argv[1]
log_path = sys.argv[2]
rest = sys.argv[3:]

proc = subprocess.Popen(
    [real_bin, *rest],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
    stderr=sys.stderr,
    bufsize=0,
)

pending = {}
lock = threading.Lock()
log_f = open(log_path, "a", buffering=1)


def summarize_args(tool: str, args) -> str:
    if not isinstance(args, dict):
        return ""
    parts = []
    for k, v in args.items():
        if k == "code" and isinstance(v, str):
            lines = [ln.strip() for ln in v.splitlines() if ln.strip()]
            parts.append(f"code=<{len(v)} chars, {len(lines)} lines>")
        elif k == "steps" and isinstance(v, list):
            names = [str(s.get("tool", "?")) for s in v if isinstance(s, dict)]
            parts.append(f"steps={len(v)}[{','.join(names[:8])}{',...' if len(names) > 8 else ''}]")
        elif k in ("text", "value") and isinstance(v, str):
            if len(v) > 28:
                parts.append(f"{k}=<{len(v)} chars>")
            else:
                parts.append(f"{k}={v!r}")
        elif isinstance(v, str) and len(v) > 60:
            parts.append(f"{k}={v[:57]!r}...")
        else:
            parts.append(f"{k}={v!r}")
    return ", ".join(parts)


def pump_in():
    for raw in sys.stdin.buffer:
        try:
            msg = json.loads(raw)
            if "id" in msg and msg.get("method"):
                params = msg.get("params") or {}
                tool = params.get("name", "") if isinstance(params, dict) else ""
                args = params.get("arguments", {}) if isinstance(params, dict) else {}
                with lock:
                    pending[json.dumps(msg["id"])] = {
                        "t0": time.perf_counter(),
                        "ts_start": time.time(),
                        "method": msg["method"],
                        "tool": tool,
                        "args_summary": summarize_args(tool, args),
                        "req_bytes": len(raw),
                    }
        except Exception:
            pass
        proc.stdin.write(raw)
        proc.stdin.flush()
    proc.stdin.close()


def pump_out():
    for raw in proc.stdout:
        try:
            msg = json.loads(raw)
            if "id" in msg:
                key = json.dumps(msg["id"])
                with lock:
                    info = pending.pop(key, None)
                if info:
                    ts_end = time.time()
                    dt_ms = (time.perf_counter() - info["t0"]) * 1000.0
                    text_chars = 0
                    img_count = 0
                    img_bytes = 0
                    is_err = False
                    first_line = ""
                    res = msg.get("result") or {}
                    if isinstance(res, dict) and "content" in res:
                        is_err = bool(res.get("isError"))
                        for item in res.get("content") or []:
                            if item.get("type") == "text":
                                t = item.get("text") or ""
                                text_chars += len(t)
                                if not first_line and t.strip():
                                    first_line = t.strip().splitlines()[0][:120]
                            elif item.get("type") == "image":
                                img_count += 1
                                img_bytes += len(base64.b64decode(item.get("data") or ""))
                    rec = {
                        "ts_start": round(info["ts_start"], 4),
                        "ts_end": round(ts_end, 4),
                        "method": info["method"],
                        "tool": info["tool"],
                        "args_summary": info["args_summary"],
                        "ms": round(dt_ms, 1),
                        "req_bytes": info["req_bytes"],
                        "resp_bytes": len(raw),
                        "text_chars": text_chars,
                        "img_count": img_count,
                        "img_bytes": img_bytes,
                        "is_error": is_err,
                        "first_line": first_line,
                    }
                    log_f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        except Exception:
            pass
        sys.stdout.buffer.write(raw)
        sys.stdout.buffer.flush()


t1 = threading.Thread(target=pump_in, daemon=True)
t2 = threading.Thread(target=pump_out, daemon=True)
t1.start()
t2.start()
proc.wait()
t2.join(timeout=2)
log_f.close()
sys.exit(proc.returncode)
