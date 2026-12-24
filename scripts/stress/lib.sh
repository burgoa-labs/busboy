# shared helpers for scripts/stress.sh. Source it; never run destructive commands outside iso().
STRESS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$STRESS_DIR/../.." && pwd)"
REAL_HOME="${REAL_HOME:-$HOME}"
BASEPATH="/usr/bin:/bin:/usr/sbin:/sbin"
GITBIN="$(command -v git)"

# new_world DIR: a temp root with home/, fakebin/ (fake gh, real git) and a config that
# only looks inside home/ (the default also looks in /tmp, /private/tmp and /private/var/folders).
new_world() {
  local W="$1"
  mkdir -p "$W/home/.busboy" "$W/fakebin" "$W/tmp"
  ln -sf "$GITBIN" "$W/fakebin/git"
  cp "$STRESS_DIR/fake-gh" "$W/fakebin/gh"
  python3 - "$REPO/internal/config/default.yaml" "$W/home/.busboy/config.yaml" <<'PY'
import re, sys
s = open(sys.argv[1]).read()
s = re.sub(r"worktree_roots:\n(  - .*\n)+", "worktree_roots:\n  - ~/code/*-worktrees\n  - ~/.codex/worktrees\n", s)
s = s.replace('"/private/tmp/*"', '"~/tmp/*"')
# The user temp folder and its cache folder stand in inside home/ too.
s = s.replace('"/private/var/folders/*/*/T/*"', '"~/var-folders/T/*"')
s = s.replace('"/private/var/folders/*/*/C/*"', '"~/var-folders/C/*"')
open(sys.argv[2], "w").write(s)
PY
}

# iso W cmd...: HOME=W/home, a minimal PATH (fake gh, real git, no docker unless W/fakebin has one).
iso() { "$STRESS_DIR/iso" "$@"; }

# assert_isolated W: busboy's state dir and every configured path must be inside W. Exits 99 otherwise.
assert_isolated() {
  local W="$1"
  iso "$W" "$BIN" status --json | python3 -c '
import json, os, sys
w = os.path.realpath(sys.argv[1])
h = os.path.realpath(json.load(sys.stdin)["holding"])
sys.exit(0 if h.startswith(w + "/") else "SAFETY: holding %s is not inside %s" % (h, w))' "$W" || exit 99
  iso "$W" "$BIN" paths --json | python3 -c '
import json, sys
d = json.load(sys.stdin)
bad = []
for c in d.get("categories", []):
    if not c.get("enabled", True): continue
    for p in (c.get("paths") or []) + (c.get("roots") or []):
        if not p.startswith("~"): bad.append(p)
for p in d.get("worktree_roots") or []:
    if not p.startswith("~"): bad.append(p)
sys.exit("SAFETY: config reaches outside HOME: %s" % bad if bad else 0)' || exit 99
}

# real_fingerprint: what must never change in the real ~/.busboy.
real_fingerprint() {
  ( cd "$REAL_HOME/.busboy" 2>/dev/null || exit 0
    ls -1 holding 2>/dev/null; for f in protected.json settings.json clean.log; do [ -f "$f" ] && cksum "$f"; done ) 2>/dev/null
}

now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }

# timed LABEL cmd...: /usr/bin/time -l; prints "ms rss_mb exit" and keeps stdout in $OUT/LABEL.out.
timed() {
  local label="$1"; shift
  local t0 t1 rc rss
  t0=$(now_ms)
  /usr/bin/time -l "$@" > "$OUT/$label.out" 2> "$OUT/$label.err"; rc=$?
  t1=$(now_ms)
  rss=$(awk '/maximum resident set size/{printf "%.0f", $1/1048576}' "$OUT/$label.err")
  echo "$((t1-t0)) ${rss:-0} $rc"
}

RESULTS=()
FAILED=0
pass() { RESULTS+=("PASS | $1 | $2"); echo "  PASS $1: $2"; }
fail() { RESULTS+=("FAIL | $1 | $2"); echo "  FAIL $1: $2"; FAILED=1; }

# processes the fakes leave if busboy doesn't kill them
leftovers() { pgrep -f "busboy-stress-marker" | wc -l | tr -d ' '; }
kill_leftovers() { pkill -f "busboy-stress-marker" 2>/dev/null; true; }

cleanup_world() { local W="$1"; chmod -R u+rwx "$W" 2>/dev/null; rm -rf "$W"; }
