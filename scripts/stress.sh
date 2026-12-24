#!/usr/bin/env bash
# busboy stress harness: scale, concurrency, crashes, dev-cycle loops, external failures, MCP, live map,
# and a read-only soak on this Mac. Run: make stress  (or scripts/stress.sh [area...]).
#
# Everything that moves or deletes runs in a throwaway HOME under $TMPDIR (scripts/stress/iso), with a
# config that only looks inside that HOME, after assert_isolated checks busboy's state dir and paths.
# The soak area runs read-only commands against the real HOME and never anything else.
#
# Knobs: STRESS_FILES (100000), STRESS_WORKTREES (60), STRESS_SOAK (20), STRESS_LOOPS (25), STRESS_KILLS (12).
set -uo pipefail
source "$(dirname "$0")/stress/lib.sh"

FILES="${STRESS_FILES:-100000}"; WTS="${STRESS_WORKTREES:-60}"; SOAK="${STRESS_SOAK:-20}"
LOOPS="${STRESS_LOOPS:-25}"; KILLS="${STRESS_KILLS:-12}"
OUT="$(mktemp -d "${TMPDIR:-/tmp}/busboy-stress.XXXXXX")"
mkdir -p "$OUT/bin"
( cd "$REPO" && CGO_ENABLED=0 go build -o "$OUT/bin/busboy" ./cmd/busboy ) || { echo "build failed"; exit 1; }
BIN="$OUT/bin/busboy"
ISO="$STRESS_DIR/iso"
CHECK="python3 $STRESS_DIR/check.py"
REAL_BEFORE="$(real_fingerprint)"

# world NAME FILES WORKTREES: build an isolated fixture world, print its dir.
world() {
  local W="$OUT/$1"
  mkdir -p "$W"; W="$(cd "$W" && pwd -P)"
  new_world "$W"
  for f in osascript launchctl terminal-notifier open; do
    printf '#!/bin/sh\necho "$0 $*" >> "%s/fakebin/calls.log"\n' "$W" > "$W/fakebin/$f"; chmod +x "$W/fakebin/$f"
  done
  python3 "$STRESS_DIR/world.py" "$W/home" "$2" "$3" > "$W/world.json" || { echo "world $1 failed" >&2; exit 1; }
  assert_isolated "$W"
  echo "$W"
}

# ---------------------------------------------------------------- 1. scale
area_scale() {
  echo "== scale: $FILES files, $WTS worktrees"
  local W r ms rss rc
  W="$(world scale "$FILES" "$WTS")"
  read -r ms rss rc < <(timed scale-scan1 "$ISO" "$W" "$BIN" scan --json)
  local m2 r2 c2; read -r m2 r2 c2 < <(timed scale-scan2 "$ISO" "$W" "$BIN" scan --json)
  echo "   scan: cold $ms ms / $rss MB, warm $m2 ms / $r2 MB"
  SCALE_SCAN="cold ${ms} ms ${rss} MB, warm ${m2} ms ${r2} MB"
  if [ "$rc" = 0 ] && [ "$c2" = 0 ] && $CHECK safety "$OUT/scale-scan1.out" "$W/world.json"; then
    pass scale.scan "$(python3 -c 'import json,sys;print(len(json.load(open(sys.argv[1]))["items"]))' "$OUT/scale-scan1.out") items; $SCALE_SCAN"
  else fail scale.scan "exit $rc/$c2; see $OUT/scale-scan1.*"; fi

  read -r ms rss rc < <(timed scale-map "$ISO" "$W" "$BIN" map "$W/home" --png "$W/tmp/map.png")
  SCALE_MAP="${ms} ms ${rss} MB"
  if [ "$rc" = 0 ] && [ -s "$W/tmp/map.png" ]; then pass scale.map "map --png over the whole fixture: $SCALE_MAP"; else fail scale.map "exit $rc"; fi
  read -r ms rss rc < <(timed scale-review "$ISO" "$W" "$BIN" review --json)
  [ "$rc" = 0 ] && pass scale.review "$ms ms" || fail scale.review "exit $rc"

  # Files appearing and vanishing while scans run.
  local churn="$W/home/code/app/node_modules/churn" bad=0
  mkdir -p "$churn"
  ( for k in $(seq 1 4000); do mkdir -p "$churn/d$((k%50))"; : > "$churn/d$((k%50))/f$k"; rm -rf "$churn/d$(((k+25)%50))"; done ) &
  local cp=$!
  for k in 1 2 3 4; do
    "$ISO" "$W" "$BIN" scan --json > "$OUT/churn$k.json" 2> "$OUT/churn$k.err" || bad=1
    "$ISO" "$W" "$BIN" map "$W/home/code" --png "$W/tmp/churn$k.png" > /dev/null 2>> "$OUT/churn$k.err" || bad=1
  done
  kill $cp 2>/dev/null; wait $cp 2>/dev/null
  if [ $bad = 0 ] && $CHECK json "$OUT"/churn*.json > /dev/null && ! grep -q 'panic' "$OUT"/churn*.err; then
    pass scale.churn "4 scans + 4 maps while files appear and vanish"
  else fail scale.churn "see $OUT/churn*.err"; fi
}

# ---------------------------------------------------------------- 2. concurrency
area_concurrency() {
  echo "== concurrency"
  local W; W="$(world conc 3000 30)"
  # Two cleans and a scan at once: the lock lets one move, the other refuses, nothing moves twice.
  "$ISO" "$W" "$BIN" clean --yes --json > "$OUT/c1.json" 2>&1 & local p1=$!
  "$ISO" "$W" "$BIN" clean --yes --json > "$OUT/c2.json" 2>&1 & local p2=$!
  "$ISO" "$W" "$BIN" scan --json > "$OUT/c3.json" 2>&1 & local p3=$!
  "$ISO" "$W" "$BIN" quick --yes > "$OUT/c4.txt" 2>&1 & local p4=$!
  wait $p1; local r1=$?; wait $p2; local r2=$?; wait $p3; local r3=$?; wait $p4; local r4=$?
  echo "   exits: clean $r1, clean $r2, scan $r3, quick $r4"
  if $CHECK state "$W/home" "$W/world.json" && [ $r3 = 0 ]; then
    pass conc.clean_clean_scan_quick "exits $r1/$r2/$r3/$r4; $(ls "$W/home/.busboy/holding" | wc -l | tr -d ' ') batch(es), no double moves"
  else fail conc.clean_clean_scan_quick "see $OUT/c*.json"; fi
  "$ISO" "$W" "$BIN" restore > /dev/null 2>&1; while "$ISO" "$W" "$BIN" undo --json > /dev/null 2>&1; do :; done
  $CHECK state "$W/home" "$W/world.json" > /dev/null && [ -z "$(ls "$W/home/.busboy/holding" 2>/dev/null)" ] \
    && pass conc.undo_all "everything back in place" || fail conc.undo_all "holding not empty or state bad"

  # 24 protects at once: every pin must survive (read-modify-write of protected.json).
  local k
  for k in $(seq 1 24); do mkdir -p "$W/home/code/pin$k"; done
  for k in $(seq 1 24); do "$ISO" "$W" "$BIN" protect "$W/home/code/pin$k" > /dev/null 2>&1 & done; wait
  local n; n=$(python3 -c 'import json,sys;print(len(json.load(open(sys.argv[1]))))' "$W/home/.busboy/protected.json" 2>/dev/null || echo bad)
  [ "$n" = 24 ] && pass conc.protect24 "24/24 pins kept" || fail conc.protect24 "$n of 24 pins kept"

  # Settings written by many processes while others read it.
  for k in $(seq 1 20); do "$ISO" "$W" "$BIN" stats --price-per-gb "0.$k" > /dev/null 2>&1 & "$ISO" "$W" "$BIN" status --json > "$OUT/st$k.json" 2>&1 & done; wait
  if $CHECK json "$W/home/.busboy/settings.json" "$OUT"/st*.json > /dev/null; then pass conc.settings "20 writers + 20 readers, settings.json valid"
  else fail conc.settings "settings.json or a status read broke"; fi

  # auto run (with auto_quick) racing a manual clean.
  python3 - "$W/home/.busboy/settings.json" <<'PY'
import json, sys
p = sys.argv[1]; d = json.load(open(p)); d["auto_quick"] = True; json.dump(d, open(p, "w"))
PY
  "$ISO" "$W" "$BIN" auto run --json > "$OUT/auto.json" 2>&1 & local pa=$!
  "$ISO" "$W" "$BIN" clean --yes --json > "$OUT/c5.json" 2>&1 & local pc=$!
  wait $pa; local ra=$?; wait $pc; local rc=$?
  if $CHECK state "$W/home" "$W/world.json" && ! [ -s "$W/fakebin/calls.log" -a -n "$(grep launchctl "$W/fakebin/calls.log" 2>/dev/null)" ]; then
    pass conc.auto_vs_clean "auto run exit $ra, clean exit $rc, state consistent, launchd untouched"
  else fail conc.auto_vs_clean "see $OUT/auto.json $OUT/c5.json"; fi
  while "$ISO" "$W" "$BIN" undo --json > /dev/null 2>&1; do :; done
}

# ---------------------------------------------------------------- 3. crashes
# kill_during SIG W DELAY_MS cmd...: start cmd, kill it after DELAY_MS.
kill_during() {
  local sig="$1" W="$2" d="$3"; shift 3
  "$ISO" "$W" "$@" > /dev/null 2>&1 & local p=$!
  sleep "$(python3 -c "print($d/1000)")"
  kill -"$sig" $p 2>/dev/null; wait $p 2>/dev/null
}

area_crash() {
  echo "== crashes: $KILLS kills each"
  local W k d bad=0 sig
  W="$(world crash 20000 36)"
  for k in $(seq 1 "$KILLS"); do
    sig=KILL; [ $((k % 3)) = 0 ] && sig=INT
    d=$(( (k * 137) % 900 + 40 ))
    kill_during $sig "$W" $d "$BIN" clean --yes --include-review --json
    "$ISO" "$W" "$BIN" status --json > "$OUT/crash-status$k.json" 2>&1 || bad=1   # runs Recover
    if ! $CHECK state "$W/home" "$W/world.json" > "$OUT/crash-check$k.txt"; then bad=1; echo "   kill $k ($sig at $d ms):"; cat "$OUT/crash-check$k.txt"; fi
    while "$ISO" "$W" "$BIN" undo --json > /dev/null 2>&1; do :; done
    if [ -n "$(ls "$W/home/.busboy/holding" 2>/dev/null)" ]; then bad=1; echo "   holding not empty after undo (kill $k)"; ls "$W/home/.busboy/holding"; fi
  done
  $CHECK state "$W/home" "$W/world.json" > /dev/null || bad=1
  [ $bad = 0 ] && pass crash.move "$KILLS SIGKILL/SIGINT kills mid-clean; recovered, undone, nothing lost" || fail crash.move "see $OUT/crash-*"

  # Kill mid-empty: the next empty must be able to finish, and nothing outside holding is touched.
  bad=0
  for k in 1 2 3 4; do
    "$ISO" "$W" "$BIN" clean --yes --json > /dev/null 2>&1
    "$ISO" "$W" "$BIN" rm "$W/home/code/app/node_modules" --yes --reinstall-ok --json > /dev/null 2>&1
    kill_during KILL "$W" $((k * 60)) "$BIN" empty --yes --json
    "$ISO" "$W" "$BIN" status --json > /dev/null 2>&1 || bad=1
    "$ISO" "$W" "$BIN" empty --yes --json > "$OUT/empty$k.json" 2>&1 || true
    if [ -n "$(ls -A "$W/home/.busboy/holding" 2>/dev/null)" ]; then bad=1; echo "   after kill $k + empty, holding still has: $(ls -A "$W/home/.busboy/holding")"; fi
    for wt in $(python3 -c 'import json,sys;[print(w["path"]) for w in json.load(open(sys.argv[1]))["worktrees"] if w["kind"]!="merged"]' "$W/world.json"); do
      [ -d "$wt" ] || { bad=1; echo "   $wt gone after empty"; }
    done
    git -C "$W/home/code/app" worktree prune --dry-run -v 2>&1 | grep -q . && { bad=1; echo "   stale worktree admin entries after empty"; }
    mkdir -p "$W/home/code/app/node_modules/again"; touch -t 202601010000 "$W/home/code/app/node_modules"
  done
  [ $bad = 0 ] && pass crash.empty "4 kills mid-empty; next empty finished, nothing else touched" || fail crash.empty "see above"
}


# ---------------------------------------------------------------- 4. dev cycles
# One agent session per loop: start, new worktree, install, build, commit, push, "merge" (fake gh),
# done, quick. Every third session leaves uncommitted work, every fourth an unpushed commit.
area_devcycle() {
  echo "== dev cycles: $LOOPS sessions"
  local W app k p br bad=0 keepers=() movers=0
  W="$(world cycle 2000 6)"
  app="$W/home/code/app"
  local OLD; OLD=$(python3 -c 'import time;print(time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time()-40*86400)))')
  g() { env HOME="$W/home" GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$W/home/.gitconfig" GIT_AUTHOR_NAME=F GIT_AUTHOR_EMAIL=f@x.invalid \
          GIT_COMMITTER_NAME=F GIT_COMMITTER_EMAIL=f@x.invalid GIT_AUTHOR_DATE="$OLD" GIT_COMMITTER_DATE="$OLD" git "$@"; }
  for k in $(seq 1 "$LOOPS"); do
    br="merged-cycle$k"; p="$W/home/code/app-worktrees/cycle$k"
    ( cd "$app" && "$ISO" "$W" "$BIN" start --json > "$OUT/cycle-start$k.json" 2>&1 ) || { bad=1; echo "   start $k failed"; }
    g -C "$app" worktree add -q -b "$br" "$p" || bad=1
    mkdir -p "$p/node_modules/pkg" "$p/.next/cache" "$p/src"
    for f in $(seq 1 60); do echo "$f" > "$p/node_modules/pkg/m$f.js"; done
    head -c 300000 /dev/zero > "$p/.next/cache/build.bin"
    echo "cycle$k" > "$p/src/cycle$k.txt"
    g -C "$p" add -A && g -C "$p" commit -qm "cycle $k" && g -C "$p" push -q origin "$br" || bad=1
    if [ $((k % 3)) = 0 ]; then echo wip >> "$p/src/cycle$k.txt"; keepers+=("$p:dirty"); fi
    if [ $((k % 4)) = 0 ]; then echo more > "$p/src/more.txt"; g -C "$p" add -A; g -C "$p" commit -qm unpushed; keepers+=("$p:unpushed"); fi
    find "$W/home/code" -exec touch -h -t 202510010000 {} + 2>/dev/null
    ( cd "$app" && "$ISO" "$W" "$BIN" done --json > "$OUT/cycle-done$k.json" 2>&1 ) || { bad=1; echo "   done $k failed"; }
    "$ISO" "$W" "$BIN" quick --yes > "$OUT/cycle-quick$k.txt" 2>&1
    for kp in ${keepers[@]+"${keepers[@]}"}; do
      [ -d "${kp%%:*}" ] || { bad=1; echo "   session $k: ${kp} was moved"; }
      [ "${kp##*:}" != unpushed ] || [ "$(g -C "${kp%%:*}" log -1 --format=%s)" = unpushed ] || { bad=1; echo "   ${kp} lost its commit"; }
    done
    if [ $((k % 3)) != 0 ] && [ $((k % 4)) != 0 ]; then
      if [ -d "$p" ]; then bad=1; echo "   session $k: finished, merged worktree not cleared"; else movers=$((movers+1)); fi
    fi
    if [ $((k % 5)) = 0 ]; then  # undo the newest batch, then let the next quick take it again
      "$ISO" "$W" "$BIN" undo --json > "$OUT/cycle-undo$k.json" 2>&1 || { bad=1; echo "   undo $k failed: $(head -c 300 "$OUT/cycle-undo$k.json")"; }
    fi
  done
  local batches; batches=$(ls "$W/home/.busboy/holding" | wc -l | tr -d ' ')
  # Expiry: age the oldest batch 20 days, then empty --expired must delete only that one.
  local oldest; oldest=$(ls "$W/home/.busboy/holding" | head -1)
  python3 - "$W/home/.busboy/holding/$oldest/manifest.json" <<'PY'
import json, sys, datetime
p = sys.argv[1]; b = json.load(open(p))
b["created"] = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=20)).strftime("%Y-%m-%dT%H:%M:%SZ")
json.dump(b, open(p, "w"))
PY
  "$ISO" "$W" "$BIN" empty --expired --yes --json > "$OUT/cycle-expired.json" 2>&1
  local after; after=$(ls "$W/home/.busboy/holding" | wc -l | tr -d ' ')
  [ "$after" = $((batches - 1)) ] || { bad=1; echo "   empty --expired: $batches -> $after batches"; }
  [ -d "$W/home/.busboy/holding/$oldest" ] && { bad=1; echo "   expired batch $oldest still there"; }
  g -C "$app" worktree prune --dry-run -v 2>&1 | grep -q . && { bad=1; echo "   stale worktree registrations after expiry"; }
  for kp in ${keepers[@]+"${keepers[@]}"}; do [ -d "${kp%%:*}" ] || { bad=1; echo "   ${kp} gone at the end"; }; done
  [ $bad = 0 ] && pass devcycle "$LOOPS sessions, ${#keepers[@]} unfinished worktrees never moved, $movers finished ones cleared, $batches batches, expiry took 1" \
    || fail devcycle "see above and $OUT/cycle-*"
}

# ---------------------------------------------------------------- 5. external failures
# within SECS cmd...: run cmd, kill it after SECS; prints elapsed ms and exit (124 = we had to kill it).
within() {
  local secs="$1"; shift
  local t0; t0=$(now_ms)
  "$@" > "$OUT/within.out" 2> "$OUT/within.err" & local p=$!
  local waited=0
  while kill -0 $p 2>/dev/null && [ $waited -lt $((secs*10)) ]; do sleep 0.1; waited=$((waited+1)); done
  if kill -0 $p 2>/dev/null; then kill -9 $p; wait $p 2>/dev/null; echo "$(( $(now_ms)-t0 )) 124"; return; fi
  wait $p; local rc=$?
  echo "$(( $(now_ms)-t0 )) $rc"
}
jget() { python3 -c 'import json,sys
d=json.load(open(sys.argv[1]))
for k in sys.argv[2].split("."): d=d.get(k) if isinstance(d,dict) else None
print(d)' "$@" 2>/dev/null; }

area_external() {
  echo "== external failures"
  local W ms rc st
  W="$(world ext 500 6)"
  # docker: missing, not running, slow, hung (with a child holding stdout)
  # Missing docker: busboy also looks in /usr/local/bin and Docker.app, so on a Mac with Docker it is found
  # even without PATH; the not-installed path is covered by the Go test.
  if ( cd "$REPO" && go test -count=1 -run 'TestDockerNotInstalled' ./internal/docker > "$OUT/docker-missing.txt" 2>&1 ); then pass ext.docker_missing "TestDockerNotInstalled"; else fail ext.docker_missing "see $OUT/docker-missing.txt"; fi
  cp "$STRESS_DIR/fake-docker" "$W/fakebin/docker"
  read -r ms rc < <(DOCKER_FAKE_MODE=notrunning within 30 "$ISO" "$W" "$BIN" docker --json); st=$(jget "$OUT/within.out" state)
  [ "$st" = not_running ] && pass ext.docker_not_running "state not_running in $ms ms" || fail ext.docker_not_running "state=$st exit=$rc"
  read -r ms rc < <(DOCKER_FAKE_MODE=slow FAKE_DELAY=3 within 60 "$ISO" "$W" "$BIN" docker --json); st=$(jget "$OUT/within.out" state)
  [ "$st" = ok ] && pass ext.docker_slow "3 s per call: state ok in $ms ms" || fail ext.docker_slow "state=$st exit=$rc ms=$ms"
  kill_leftovers
  read -r ms rc < <(DOCKER_FAKE_MODE=hang within 40 "$ISO" "$W" "$BIN" docker --json); st=$(jget "$OUT/within.out" state)
  sleep 1; local lo; lo=$(leftovers)
  [ "$st" = not_responding ] && [ "$lo" = 0 ] && pass ext.docker_hung "not_responding in $ms ms, 0 leftover processes" || fail ext.docker_hung "state=$st exit=$rc ms=$ms leftovers=$lo"
  kill_leftovers
  read -r ms rc < <(DOCKER_FAKE_MODE=hang within 40 "$ISO" "$W" "$BIN" now --json)
  sleep 1; lo=$(leftovers)
  [ "$rc" = 0 ] && [ "$lo" = 0 ] && pass ext.now_docker_hung "bb now with hung docker: $ms ms, 0 leftovers" || fail ext.now_docker_hung "exit=$rc ms=$ms leftovers=$lo"
  kill_leftovers
  grep -E '^(rm|rmi|prune|system prune|image prune|volume rm|container rm|kill|stop|builder prune)' "$W/fakebin/docker-calls.log" \
    && fail ext.docker_readonly "a mutating docker call was made" || pass ext.docker_readonly "$(wc -l < "$W/fakebin/docker-calls.log" | tr -d ' ') docker calls, none mutating"
  rm -f "$W/fakebin/docker"

  # gh: missing, network down, hung
  mv "$W/fakebin/gh" "$W/fakebin/gh.off"
  read -r ms rc < <(within 120 "$ISO" "$W" "$BIN" scan --json)
  [ "$rc" = 0 ] && ! python3 -c 'import json,sys;sys.exit(any(i["verdict"]=="removable" and i["kind"]=="worktree" for i in json.load(open(sys.argv[1]))["items"]))' "$OUT/within.out" \
    && fail ext.gh_missing "worktree offered without gh proof" || { [ "$rc" = 0 ] && pass ext.gh_missing "scan ok in $ms ms; no worktree removable without gh" || fail ext.gh_missing "exit $rc"; }
  mv "$W/fakebin/gh.off" "$W/fakebin/gh"
  read -r ms rc < <(GH_FAKE_MODE=fail within 120 "$ISO" "$W" "$BIN" scan --json)
  [ "$rc" = 0 ] && pass ext.gh_network_down "scan ok in $ms ms" || fail ext.gh_network_down "exit $rc"
  kill_leftovers
  read -r ms rc < <(GH_FAKE_MODE=hang within 150 "$ISO" "$W" "$BIN" scan --json)
  sleep 1; lo=$(leftovers)
  [ "$rc" = 0 ] && [ "$lo" = 0 ] && pass ext.gh_hung "scan finished in $ms ms, 0 leftovers" || fail ext.gh_hung "exit=$rc (124 = still hung) ms=$ms leftovers=$lo"
  kill_leftovers

  # git: slow, hung, missing
  cp "$STRESS_DIR/fake-git" "$W/fakebin/git.shim"; rm -f "$W/fakebin/git"; mv "$W/fakebin/git.shim" "$W/fakebin/git"
  read -r ms rc < <(REAL_GIT="$GITBIN" GIT_FAKE_MODE=slow FAKE_DELAY=0.3 within 300 "$ISO" "$W" "$BIN" scan --json)
  [ "$rc" = 0 ] && pass ext.git_slow "+0.3 s per git call: scan $ms ms" || fail ext.git_slow "exit $rc ms=$ms"
  read -r ms rc < <(REAL_GIT="$GITBIN" GIT_FAKE_MODE=hang within 150 "$ISO" "$W" "$BIN" scan --json)
  sleep 1; lo=$(leftovers)
  local unsafe=0
  [ "$rc" = 0 ] && python3 -c 'import json,sys;sys.exit(0 if any(i["verdict"]=="removable" and i["kind"]=="worktree" for i in json.load(open(sys.argv[1]))["items"]) else 1)' "$OUT/within.out" && unsafe=1
  [ "$rc" = 0 ] && [ "$lo" = 0 ] && [ $unsafe = 0 ] && pass ext.git_hung "git status never answers: scan $ms ms, worktrees kept, 0 leftovers" \
    || fail ext.git_hung "exit=$rc (124 = still hung) ms=$ms leftovers=$lo unsafe=$unsafe"
  kill_leftovers
  mkdir -p "$W/nogit"
  for d in /usr/bin /bin /usr/sbin /sbin; do for f in "$d"/*; do b=$(basename "$f"); [ "$b" = git ] || [ -e "$W/nogit/$b" ] || ln -s "$f" "$W/nogit/$b"; done; done
  cp "$W/fakebin/gh" "$W/nogit/gh"
  read -r ms rc < <(ISO_PATH="$W/nogit" within 120 "$ISO" "$W" "$BIN" scan --json)
  local msg; msg=$(head -c 300 "$OUT/within.err")
  [ "$rc" != 124 ] && ! grep -q panic "$OUT/within.err" && pass ext.git_missing "exit $rc in $ms ms: ${msg:-no stderr}" || fail ext.git_missing "exit=$rc $msg"
  read -r ms rc < <(ISO_PATH="$W/nogit" within 60 "$ISO" "$W" "$BIN" clean --yes --json)
  local gitmoved; gitmoved=$(cat "$W"/home/.busboy/holding/*/manifest.json 2>/dev/null | python3 -c 'import json,sys
t=sys.stdin.read().replace("}{","}\n{")
n=0
for part in [p for p in t.split("\n{") if p.strip()]:
    pass
import glob,os
for m in glob.glob(os.path.join(sys.argv[1],"home/.busboy/holding/*/manifest.json")):
    for e in json.load(open(m)).get("items") or []:
        if e["kind"]=="worktree" or (e.get("category") or "").startswith("dev."): n+=1
print(n)' "$W")
  python3 "$STRESS_DIR/check.py" state "$W/home" "$W/world.json" > /dev/null && [ "$gitmoved" = 0 ] \
    && pass ext.git_missing_clean "clean without git moved no worktree or build output (exit $rc)" || fail ext.git_missing_clean "clean without git moved $gitmoved git-dependent items"
}

# ---------------------------------------------------------------- 6. MCP
area_mcp() {
  echo "== mcp"
  local W before after
  W="$(world mcp 20000 12)"
  cp "$STRESS_DIR/fake-docker" "$W/fakebin/docker"
  before=$(cd "$W/home" && find . -path ./.busboy -prune -o -print 2>/dev/null | LC_ALL=C sort | cksum; ls -laR "$W/home/.busboy" 2>/dev/null | grep -v '^total' | cksum)
  local t0; t0=$(now_ms)
  if python3 "$STRESS_DIR/mcp.py" 400 "$ISO" "$W" "$BIN" mcp > "$OUT/mcp.txt" 2>&1; then r=0; else r=1; fi
  local ms=$(( $(now_ms)-t0 ))
  after=$(cd "$W/home" && find . -path ./.busboy -prune -o -print 2>/dev/null | LC_ALL=C sort | cksum; ls -laR "$W/home/.busboy" 2>/dev/null | grep -v '^total' | cksum)
  cat "$OUT/mcp.txt"
  [ $r = 0 ] && pass mcp.hammer "$(head -1 "$OUT/mcp.txt") in $ms ms" || fail mcp.hammer "$(head -3 "$OUT/mcp.txt" | tr '\n' ' ')"
  [ "$before" = "$after" ] && pass mcp.no_writes "fixture and ~/.busboy unchanged" || fail mcp.no_writes "something changed under HOME"
}

# ---------------------------------------------------------------- 7. live map server
area_live() {
  echo "== live map (Go tests, race detector)"
  if ( cd "$REPO" && go test -race -count=1 -v -run '^TestLive(DependencyFolder|MoveThenUndo|Refusals|RejectsBadRequests|SessionProtects|CloseWaitsForMove|UndoOnlyItsOwnBatches)$' ./cmd/busboy > "$OUT/live.txt" 2>&1 ); then
    pass live "$(grep -c -- '--- PASS' "$OUT/live.txt") live-map tests pass under -race"
  else fail live "see $OUT/live.txt"; tail -20 "$OUT/live.txt"; fi
}

# ---------------------------------------------------------------- 8. real-machine soak (read-only)
area_soak() {
  echo "== soak: read-only commands on this Mac, $SOAK runs each"
  local c i ms rc errs before after
  before=$(pgrep -x busboy; pgrep -x git; pgrep -x gh; pgrep -f 'docker (system|info|ps|image)') ; before=$(echo "$before" | sort -n | tr '\n' ' ')
  for c in "scan --json" "now --json" "storage --json" "docker --json" "map --png $OUT/soak.png"; do
    local times=() errs=0
    for i in $(seq 1 "$SOAK"); do
      rm -f "$OUT/soak.png"   # map --png never overwrites an existing file
      local t0; t0=$(now_ms)
      env NO_COLOR=1 BUSBOY_NO_UI=1 "$BIN" $c > "$OUT/soak.out" 2> "$OUT/soak.err"; rc=$?
      times+=($(( $(now_ms)-t0 )))
      [ $rc = 0 ] || { errs=$((errs+1)); cp "$OUT/soak.err" "$OUT/soak-err-$errs.txt"; }
      grep -q panic "$OUT/soak.err" && errs=$((errs+1))
    done
    local stat; stat=$(python3 -c 'import statistics as s,sys; t=[int(x) for x in sys.argv[1:]]; print("min %d / median %d / max %d ms, stdev %.0f ms (%.0f%%)" % (min(t), s.median(t), max(t), s.pstdev(t), 100*s.pstdev(t)/max(1,s.mean(t))))' "${times[@]}")
    [ $errs = 0 ] && pass "soak.$(echo $c | cut -d' ' -f1)" "$stat" || fail "soak.$(echo $c | cut -d' ' -f1)" "$errs errors; $stat"
  done
  sleep 2
  after=$(pgrep -x busboy; pgrep -x git; pgrep -x gh; pgrep -f 'docker (system|info|ps|image)'); after=$(echo "$after" | sort -n | tr '\n' ' ')
  local new=""; for p in $after; do case " $before " in *" $p "*) ;; *) new="$new $p";; esac; done
  [ -z "$new" ] && pass soak.leftovers "no busboy, git, gh or docker processes left behind" || fail soak.leftovers "new processes still running:$new ($(ps -o pid,command -p $(echo $new | tr ' ' ',') 2>/dev/null | tail -n +2 | head -3 | tr '\n' ';'))"
}

summary() {
  local after; after="$(real_fingerprint)"
  if [ "$after" = "$REAL_BEFORE" ]; then pass safety.real_home "real ~/.busboy unchanged"; else fail safety.real_home "real ~/.busboy changed!"; fi
  kill_leftovers
  echo
  echo "busboy stress results ($OUT)"
  printf '%s\n' "${RESULTS[@]}"
  [ "$FAILED" = 0 ] && echo "ALL PASS" || echo "SOME FAILED"
}

# ---------------------------------------------------------------- 9. Go tests and fuzzing
area_gotest() {
  echo "== go test -race ./... and fuzzing"
  if ( cd "$REPO" && CGO_ENABLED=1 go test -race -count=1 ./... > "$OUT/race.txt" 2>&1 ); then
    pass gotest.race "$(cd "$REPO" && go test -list . ./... 2>/dev/null | grep -c '^Test') tests pass under -race"
  else fail gotest.race "see $OUT/race.txt"; grep -E '^(--- FAIL|FAIL|WARNING: DATA RACE)' "$OUT/race.txt" | head; fi
  local ft="${STRESS_FUZZTIME:-15s}" x
  for x in "FuzzParse ./internal/config" "FuzzWithin ./internal/core" "FuzzMCPFrame ./cmd/busboy" "FuzzParseAge ./internal/clean"; do
    set -- $x
    if ( cd "$REPO" && go test -run '^$' -fuzz "^$1$" -fuzztime "$ft" "$2" > "$OUT/fuzz-$1.txt" 2>&1 ); then
      pass "fuzz.$1" "$ft, $(grep -o 'execs: [0-9]*' "$OUT/fuzz-$1.txt" | tail -1)"
    else fail "fuzz.$1" "see $OUT/fuzz-$1.txt (a failing input is saved under testdata/fuzz)"; fi
  done
}

AREAS=("$@"); [ ${#AREAS[@]} = 0 ] && AREAS=(scale concurrency crash devcycle external mcp live gotest soak)
for a in "${AREAS[@]}"; do
  if declare -f "area_$a" > /dev/null; then "area_$a"; else echo "unknown area $a"; fi
done
summary
# Worlds live under $OUT; keep them with STRESS_KEEP=1 to look around.
if [ "${STRESS_KEEP:-0}" = 0 ]; then cleanup_world "$OUT"; else echo "kept $OUT"; fi
exit "$FAILED"
