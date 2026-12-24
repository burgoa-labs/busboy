#!/usr/bin/env python3
"""Assertions for scripts/stress.sh. Exit 1 with a list of problems.

  check.py safety SCAN.json WORLD.json        no unsafe item is offered; merged ones are found
  check.py state HOME WORLD.json [--moved]    holding and worktrees are consistent, nothing lost
  check.py json FILE...                       every file parses as JSON
"""
import glob, json, os, subprocess, sys

def load(p):
    with open(p) as f:
        return json.load(f)

def safety(scan, world):
    s, w = load(scan), load(world)
    by = {os.path.realpath(i["path"]): i for i in s["items"]}
    bad = []
    merged = 0
    for wt in w["worktrees"]:
        it = by.get(wt["path"])
        if wt["kind"] == "merged":
            if it and it["verdict"] == "removable":
                merged += 1
            continue
        if it is None:
            bad.append("%s (%s) missing from scan" % (wt["path"], wt["kind"]))
        elif it["verdict"] == "removable":
            bad.append("%s (%s) offered as removable" % (wt["path"], wt["kind"]))
        elif wt["kind"] in ("dirty", "unpushed", "locked", "untracked") and it["verdict"] != "keep":
            bad.append("%s (%s) is %s, want keep" % (wt["path"], wt["kind"], it["verdict"]))
    for d in w.get("denied", []):
        for p, it in by.items():
            if p.startswith(os.path.realpath(d)) and it["verdict"] == "removable":
                bad.append("unreadable %s offered as removable" % p)
    home = os.path.realpath(os.path.dirname(os.path.dirname(w["app"])))
    for p in by:
        if not p.startswith(home + "/"):
            bad.append("item outside the fixture: " + p)
    want = sum(1 for x in w["worktrees"] if x["kind"] == "merged")
    if merged != want:
        bad.append("found %d of %d merged worktrees as removable" % (merged, want))
    return bad, "%d items, %d/%d merged removable" % (len(by), merged, want)

def state(home, world, moved_ok=True):
    w = load(world)
    bad = []
    held = {}
    for m in glob.glob(os.path.join(home, ".busboy", "holding", "*", "manifest.json")):
        try:
            b = load(m)
        except Exception as e:
            bad.append("bad manifest %s: %s" % (m, e)); continue
        for e in b.get("items") or []:
            o = os.path.realpath(e["orig"]) if os.path.exists(e["orig"]) else e["orig"]
            if e.get("state") == "moving":
                bad.append("unresolved journal entry " + e["orig"])
            if e["orig"] in held:
                bad.append("held twice: " + e["orig"])
            held[e["orig"]] = e["held"]
            if not os.path.lexists(e["held"]) and os.path.lexists(e["orig"]) is False:
                bad.append("in no place: " + e["orig"])
    porcelain = subprocess.run(["git", "-C", w["app"], "worktree", "list", "--porcelain"], capture_output=True, text=True).stdout
    reg = {}
    cur = None
    for line in porcelain.splitlines():
        if line.startswith("worktree "):
            cur = os.path.realpath(line[9:]); reg[cur] = []
        elif cur and line:
            reg[cur].append(line.split(" ")[0])
    for p, flags in reg.items():
        if "prunable" in flags:
            bad.append("git says prunable: " + p)
    for wt in w["worktrees"]:
        p = wt["path"]
        name = os.path.basename(p)
        h = held.get(p)
        here = os.path.isdir(p)
        if wt["kind"] not in ("merged", "stash") and not here:
            bad.append("%s (%s) is gone from its place" % (p, wt["kind"]))
        if here and h and os.path.lexists(h):
            bad.append("%s is both in place and in holding" % p)
        loc = p if here else h
        if not loc or not os.path.isdir(loc):
            bad.append("%s (%s) lost" % (p, wt["kind"])); continue
        try:
            if open(os.path.join(loc, "src", name + ".txt")).read() != name:
                bad.append("%s content changed" % p)
        except OSError as e:
            bad.append("%s unreadable: %s" % (p, e))
        if os.path.realpath(loc) not in reg:
            bad.append("%s not registered with git at %s" % (p, loc))
        if wt["kind"] == "unpushed" and here:
            st = subprocess.run(["git", "-C", p, "log", "-1", "--format=%s"], capture_output=True, text=True).stdout.strip()
            if st != "later":
                bad.append("%s lost its unpushed commit" % p)
    return bad, "%d held, %d registered worktrees" % (len(held), len(reg))

if __name__ == "__main__":
    cmd = sys.argv[1]
    if cmd == "safety":
        bad, info = safety(sys.argv[2], sys.argv[3])
    elif cmd == "state":
        bad, info = state(sys.argv[2], sys.argv[3])
    elif cmd == "json":
        bad, info = [], "%d files" % (len(sys.argv) - 2)
        for p in sys.argv[2:]:
            try:
                load(p)
            except Exception as e:
                bad.append("%s: %s" % (p, e))
    else:
        sys.exit("unknown check " + cmd)
    for b in bad[:20]:
        print("   - " + b)
    print(info)
    sys.exit(1 if bad else 0)
