#!/usr/bin/env python3
"""Hammer busboy mcp over stdio: pipelined and concurrent tool calls, malformed input, a slow scan
while calls arrive. Exit 1 if the server dies, an id goes unanswered, or a tool reports a crash.

usage: mcp.py N cmd...
"""
import json, random, subprocess, sys, threading, time

n = int(sys.argv[1])
p = subprocess.Popen(sys.argv[2:], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, bufsize=0)
answers, errors = {}, []
lock = threading.Lock()

def reader():
    for line in p.stdout:
        try:
            m = json.loads(line)
        except Exception:
            errors.append("non-JSON line from server: %r" % line[:200]); continue
        if "id" in m and m["id"] is not None:
            with lock:
                answers[m["id"]] = m
threading.Thread(target=reader, daemon=True).start()
stderr_lines = []
threading.Thread(target=lambda: stderr_lines.extend(p.stderr), daemon=True).start()

wlock = threading.Lock()
def send(obj):
    data = obj if isinstance(obj, bytes) else (json.dumps(obj) + "\n").encode()
    with wlock:
        try:
            p.stdin.write(data); p.stdin.flush()
        except BrokenPipeError:
            errors.append("server closed stdin (it exited)")

def wait_for(ids, timeout):
    end = time.time() + timeout
    while time.time() < end:
        with lock:
            if all(i in answers for i in ids):
                return True
        if p.poll() is not None:
            return False
        time.sleep(0.05)
    return False

send({"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "stress", "version": "1"}}})
if not wait_for([0], 30):
    sys.exit("no initialize answer")
send({"jsonrpc": "2.0", "method": "notifications/initialized"})
send({"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
wait_for([1], 30)
tools = [t["name"] for t in answers[1]["result"]["tools"]]

args = {
    "scan": [{}],
    "storage": [{"quick": True}, {"quick": True, "by_type": True}],
    "map": [{}, {"path": "~/code", "depth": 3}, {"path": "~/code/app/node_modules", "max_tiles": 40}, {"path": "/definitely/not/here"},
            {"path": "~/code/app/node_modules/loop", "depth": 3}, {"path": 42}, {"depth": "deep"}, {"path": "/Volumes/busboy-stress-not-mounted"}],
    "clean_plan": [{}, {"include_review": True}, {"paths": ["~/code/app/node_modules", "../../etc", "--yes"]}, {"paths": "notalist"}],
    "session_status": [{}], "stats": [{}], "docker_report": [{}], "auto_status": [{}], "volumes": [{}],
}
rid = 100
sent = []
# A slow full scan first, then a flood of calls while it runs.
send({"jsonrpc": "2.0", "id": rid, "method": "tools/call", "params": {"name": "scan", "arguments": {}}}); sent.append(rid); rid += 1
def flood(k):
    global rid
    for _ in range(k):
        name = random.choice(tools)
        a = random.choice(args.get(name, [{}]))
        with lock:
            rid += 1; i = rid
        send({"jsonrpc": "2.0", "id": i, "method": "tools/call", "params": {"name": name, "arguments": a}})
        with lock:
            sent.append(i)
threads = [threading.Thread(target=flood, args=(n // 4,)) for _ in range(4)]
[t.start() for t in threads]
# Malformed and hostile input, interleaved.
bad = [b"not json\n", b"{\"jsonrpc\":\"2.0\"\n", b"\n", b"[]\n", b"{\"jsonrpc\":\"2.0\",\"id\":\"x\",\"method\":\"nope\"}\n",
       json.dumps({"jsonrpc": "2.0", "id": 99001, "method": "tools/call", "params": {"name": "clean", "arguments": {}}}).encode() + b"\n",
       json.dumps({"jsonrpc": "2.0", "id": 99002, "method": "tools/call", "params": {"name": "scan", "arguments": "{{{"}}).encode() + b"\n",
       json.dumps({"jsonrpc": "2.0", "id": 99003, "method": "tools/call", "params": {"name": "map", "arguments": {"path": "~/" + "a" * 5000}}}).encode() + b"\n",
       json.dumps({"jsonrpc": "2.0", "id": 99004, "method": "resources/read", "params": {"uri": "ui://busboy/view.html"}}).encode() + b"\n",
       json.dumps({"jsonrpc": "2.0", "id": 99005, "method": "tools/call", "params": {"name": "empty", "arguments": {"yes": True}}}).encode() + b"\n"]
for b in bad:
    send(b); time.sleep(0.01)
[t.join() for t in threads]
ok = wait_for(sent + [99001, 99002, 99003, 99004, 99005], 600)
alive = p.poll() is None
crashes = []
writes = []
for i in sent:
    m = answers.get(i)
    if not m:
        continue
    txt = json.dumps(m)
    if "panic" in txt or "goroutine " in txt:
        crashes.append(i)
for i in (99001, 99005):
    m = answers.get(i, {})
    if "error" not in m and not m.get("result", {}).get("isError"):
        writes.append("a mutating tool name was accepted: %d" % i)
try:
    p.stdin.close()
except BrokenPipeError:
    pass
try:
    p.wait(15)
except subprocess.TimeoutExpired:
    p.kill(); errors.append("server did not exit after stdin closed")
missing = [i for i in sent if i not in answers]
print("%d calls (%d tools), %d answered, %d missing, alive=%s, crashes=%d, server exit=%s" % (len(sent), len(tools), len(sent) - len(missing), len(missing), alive, len(crashes), p.returncode))
for e in (errors + writes)[:10]:
    print("   - " + e)
if not alive or errors:
    print("   server stderr tail: " + b"".join(stderr_lines[-5:]).decode(errors="replace")[-800:])
if any("panic" in l.decode(errors="replace") for l in stderr_lines):
    print("   - panic on stderr"); sys.exit(1)
sys.exit(0 if ok and alive and not missing and not crashes and not writes and not errors else 1)
