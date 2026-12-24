package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/guard"
)

// check exits 0 when done, 1 when another project's session is open
// or the scan is partial, 2 on usage mistakes.
func TestCheckExitCodes(t *testing.T) {
	v := sessionFixture(t)
	wantExit(t, 0, "check", "--json")
	wantExit(t, 2, "check", "stray")
	wantExit(t, 2, "check", "--project", "")
	wantExit(t, 0, "start", "--project", v.project, "--json")
	wantExit(t, 1, "check", "--project", filepath.Join(v.f.Home, "code"), "--json")
	// --quiet doesn't hide a named project's mismatch
	out, _ := wantExit(t, 1, "check", "--quiet", "--project", filepath.Join(v.f.Home, "code"), "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil {
		t.Fatalf("quiet mismatch JSON: %s", out)
	}
	wantExit(t, 1, "check", "--quiet", "--project", filepath.Join(v.f.Home, "code"))
	wantExit(t, 0, "check", "--quiet", "--project", v.project)
	partialScans(t)
	wantExit(t, 1, "check", "--project", v.project)
}

// now takes --budget 0 (no limit); a partial scan exits 1 with JSON
// ok false; usage and config mistakes exit 2.
func TestNowBudgetAndPartial(t *testing.T) {
	f := cacheFixture(t)
	out, _ := wantExit(t, 0, "now", "--budget", "0", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] == false {
		t.Fatalf("now --budget 0: %.300s", out)
	}
	wantExit(t, 2, "now", "--budget", "-1s")
	wantExit(t, 2, "now", "stray")
	wantExit(t, 2, "now", "--config", filepath.Join(f.Home, "missing.yaml"))
	partialScans(t)
	out, _ = wantExit(t, 1, "now", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil || m["error"] == "" {
		t.Fatalf("partial now JSON: %.300s", out)
	}
	wantExit(t, 1, "now")
}

// map takes an optional folder; blank folders and blank file
// values exit 2, --depth 0 exits 2, --budget 0 means no limit.
func TestMapArguments(t *testing.T) {
	f := cacheFixture(t)
	for _, bad := range [][]string{{"map", ""}, {"map", "  "}, {"map", "--out", ""}, {"map", "--png", ""}, {"map", "--html", ""},
		{"map", "--depth", "0"}, {"map", "--budget", "-1s"}, {"map", f.Home, "extra"}, {"map", filepath.Join(f.Home, "nope"), "--json"}} {
		wantExit(t, 2, bad...)
	}
	out, _ := wantExit(t, 0, "map", f.Home, "--budget", "0", "--json", "--no-scan")
	var m diskmap.Map
	if json.Unmarshal([]byte(out), &m) != nil || !m.OK || m.Incomplete || m.Error != "" {
		t.Fatalf("map --budget 0: %.300s", out)
	}
}

// A root folder that can't be listed is a
// failure (exit 1) in map's terminal output, its JSON (ok false, error) and
// its page, and in tree and storage. A partial walk is exit 1 too.
func TestUnreadableRootAndPartialWalk(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	f := cacheFixture(t)
	locked := filepath.Join(f.Home, "locked")
	os.MkdirAll(locked, 0o755)
	os.Chmod(locked, 0o000)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	out, _ := wantExit(t, 1, "map", locked, "--json", "--no-scan")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || !strings.Contains(m["error"].(string), "could not list") {
		t.Fatalf("map JSON on an unreadable root: %.400s", out)
	}
	page := filepath.Join(f.Root, "page.html")
	wantExit(t, 1, "map", locked, "--no-scan", "--out", page)
	if exists(page) {
		t.Fatal("map wrote a page for a root it could not list")
	}
	wantExit(t, 1, "map", locked, "--no-scan", "--no-open")
	_, errOut := wantExit(t, 1, "tree", locked)
	if !strings.Contains(errOut, "could not list") {
		t.Fatalf("tree on an unreadable root: %s", errOut)
	}

	// A partial walk (the budget ran out, or it was cancelled).
	partialScans(t)
	out, _ = wantExit(t, 1, "map", f.Home, "--json", "--no-scan")
	if m, _ := oneJSONObject(out); m["ok"] != false || m["incomplete"] != true || m["error"] == nil {
		t.Fatalf("partial map JSON: %.300s", out)
	}
	_, errOut = wantExit(t, 1, "map", f.Home, "--no-scan", "--no-open")
	if !strings.Contains(errOut, "partial") {
		t.Fatalf("partial map text: %s", errOut)
	}
	_, errOut = wantExit(t, 1, "tree", f.Home)
	if !strings.Contains(errOut, "partial") {
		t.Fatalf("partial tree: %s", errOut)
	}
	out, _ = wantExit(t, 1, "storage", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["incomplete"] != true || m["error"] == nil {
		t.Fatalf("partial storage JSON: %.300s", out)
	}
	_, errOut = wantExit(t, 1, "storage")
	if !strings.Contains(errOut, "partial") {
		t.Fatalf("partial storage text: %s", errOut)
	}
}

// Moves from the live page run rm with the map's own --config and
// --roots: under a config with no categories, the map's pick no longer
// resolves, so nothing moves. Paths outside the map's scan never reach rm.
func TestLiveMovesUseMapConfig(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	cfg := filepath.Join(f.Home, "none.yaml")
	os.WriteFile(cfg, []byte("version: 1\nworktree_roots: ['~/none']\ncategories: []\n"), 0o644)
	mapScanArgs = []string{"--config", cfg, "--roots", filepath.Join(f.Home, "none")}
	ls, items := liveFor(t)
	mapScanArgs = nil
	if strings.Join(ls.mover.scanArgs, " ") != "--config "+cfg+" --roots "+filepath.Join(f.Home, "none") {
		t.Fatalf("mover scan args: %v", ls.mover.scanArgs)
	}
	p := firstRemovable(t, items, ".cache/yarn")
	_, out := ls.do(t, liveReq{body: rmBody([]string{p}, typedPhrase(1), false)})
	if out["ok"] == true || !exists(p) {
		t.Fatalf("moved under a config that has no such rule: %v", out)
	}
	_, out = ls.do(t, liveReq{body: rmBody([]string{filepath.Join(f.Home, "Documents/x")}, typedPhrase(1), false)})
	if raw, _ := json.Marshal(out); out["ok"] == true || !strings.Contains(string(raw), "not in this map's scan") {
		t.Fatalf("path outside the scan: %s", raw)
	}
}

// Undo names its batch and restores that batch only; a later move (as
// from another tab) does not change what an Undo for the first batch does,
// and a batch this map did not make is refused.
func TestLiveUndoNamesItsBatch(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, items := liveFor(t)
	yarn := firstRemovable(t, items, ".cache/yarn")
	bun := firstRemovable(t, items, ".bun/install/cache")
	_, first := ls.do(t, liveReq{body: rmBody([]string{yarn}, typedPhrase(1), false)})
	_, second := ls.do(t, liveReq{body: rmBody([]string{bun}, typedPhrase(1), false)})
	b1, _ := first["batch"].(string)
	b2, _ := second["batch"].(string)
	if b1 == "" || b2 == "" || b1 == b2 || exists(yarn) || exists(bun) {
		t.Fatalf("moves: %v %v", first, second)
	}
	_, out := ls.do(t, liveReq{path: "api/undo", body: map[string]any{"batch": b1}})
	if out["ok"] != true || out["batch"] != b1 || !exists(yarn) || exists(bun) {
		t.Fatalf("undo %s: %v (yarn back %v, bun back %v)", b1, out, exists(yarn), exists(bun))
	}
	_, out = ls.do(t, liveReq{path: "api/undo", body: map[string]any{"batch": "20000101T000000Z"}})
	if out["ok"] == true || !strings.Contains(out["error"].(string), "not made by this map") || exists(bun) {
		t.Fatalf("foreign batch: %v", out)
	}
	page, _ := os.ReadFile("../../internal/diskmap/template.html")
	if !strings.Contains(string(page), `post("undo",{batch:batch})`) || !strings.Contains(string(page), "Undo batch ") {
		t.Fatal("the page's Undo does not name its batch")
	}
}

// A partial move is reported item by item, moved and skipped,
// with Undo offered for what moved, never "Nothing moved".
func TestLivePartialMoveItemByItem(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, items := liveFor(t)
	yarn := firstRemovable(t, items, ".cache/yarn")
	bun := firstRemovable(t, items, ".bun/install/cache")
	withAfterPlan(t, func() { guard.PinPath(bun) })
	_, out := ls.do(t, liveReq{body: rmBody([]string{yarn, bun}, typedPhrase(2), false)})
	moved, _ := out["moved"].([]any)
	skipped, _ := out["skipped"].([]any)
	if out["ok"] != false || len(moved) != 1 || len(skipped) != 1 || out["batch"] == "" {
		t.Fatalf("partial move: %v", out)
	}
	page, _ := os.ReadFile("../../internal/diskmap/template.html")
	js := string(page)
	for _, want := range []string{"(some were not moved)", `(r.skipped||[]).forEach`, `if(moved.length){`, `data-a="undo">Undo batch `, `(r.failed||[]).forEach`} {
		if !strings.Contains(js, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

// The live page gets the configured holding_days and never promises a
// fixed 14 days; it says only bb empty deletes.
func TestLivePageHoldingDays(t *testing.T) {
	f := cacheFixture(t)
	f.Write(f.Home, ".busboy/settings.json", `{"holding_days": 30}`)
	ls, _ := liveFor(t)
	if !strings.Contains(string(ls.page), `"holding_days":30`) {
		t.Fatal("page lacks the configured holding_days")
	}
	page, _ := os.ReadFile("../../internal/diskmap/template.html")
	js := string(page)
	live := js[strings.Index(js, "live page only"):]
	if strings.Contains(live, "14 day") || strings.Contains(live, "14-day") {
		t.Error("live page still promises 14 days")
	}
	if !strings.Contains(live, "only <code>busboy empty</code> deletes them") {
		t.Error("live page does not say only busboy empty deletes")
	}
}

// tree takes an optional folder, blank exits 2, --budget 0 means no
// limit, and --rows sets the treemap height in frame captures.
func TestTreeArguments(t *testing.T) {
	f := cacheFixture(t)
	wantExit(t, 2, "tree", "")
	wantExit(t, 2, "tree", "--rows", "-1")
	wantExit(t, 2, "tree", f.Home, "extra")
	wantExit(t, 0, "tree", f.Home, "--budget", "0")
	small, _ := wantExit(t, 0, "tree", f.Home, "--frame", "100x40", "--rows", "10")
	big, _ := wantExit(t, 0, "tree", f.Home, "--frame", "100x40")
	if n, m := strings.Count(small, "\n"), strings.Count(big, "\n"); n >= m || n > 16 {
		t.Fatalf("--rows 10 did not set the frame height: %d lines vs %d", n, m)
	}
}

// tree has no --json; its help points to bb map --json and says tree
// uses the built-in rules while map --json loads the user config.
func TestTreeHasNoJSON(t *testing.T) {
	cacheFixture(t)
	_, errOut := wantExit(t, 2, "tree", "--json")
	if !strings.Contains(errOut, "json") {
		t.Fatalf("tree --json: %s", errOut)
	}
	_, help, _ := bb(t, "help", "tree")
	if !strings.Contains(help, "map --json") || !strings.Contains(help, "built-in rules") || !strings.Contains(help, "loads your config") {
		t.Fatalf("tree help:\n%s", help)
	}
}

// --quick skips the safety scan and the home treemap (help says so),
// and --quick --by-type runs by-type.
func TestStorageQuick(t *testing.T) {
	cacheFixture(t)
	_, help, _ := bb(t, "help", "storage")
	if !strings.Contains(help, "skip the safety scan and the home treemap") || !strings.Contains(help, "Works with --by-type") {
		t.Fatalf("storage help:\n%s", help)
	}
	out, _ := wantExit(t, 0, "storage", "--quick", "--by-type", "--json")
	if m, one := oneJSONObject(out); !one || m["schema"] != "busboy.storage.bytype.v1" || m["groups"] == nil {
		t.Fatalf("--quick --by-type: %.300s", out)
	}
	out, _ = wantExit(t, 0, "storage", "--quick", "--json")
	if m, _ := oneJSONObject(out); m["schema"] != "busboy.storage.v1" || m["busboy"] != nil {
		t.Fatalf("--quick walked home: %.300s", out)
	}
}

// storage failures with --json are one object with ok
// false; --by-type --json has its own schema; exit codes 0, 1, 2.
func TestStorageJSONAndExitCodes(t *testing.T) {
	f := cacheFixture(t)
	out, _ := wantExit(t, 0, "storage", "--by-type", "--json")
	if m, one := oneJSONObject(out); !one || m["schema"] != "busboy.storage.bytype.v1" || m["ok"] != true {
		t.Fatalf("by-type JSON: %.300s", out)
	}
	out, _ = wantExit(t, 2, "storage", "--json", "--config", filepath.Join(f.Home, "missing.yaml"))
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil {
		t.Fatalf("config error JSON: %.300s", out)
	}
	wantExit(t, 2, "storage", "stray")
	wantExit(t, 2, "storage", "--by-type", "--rows", "3")
}

// volumes allow and deny need exactly one non-blank path
// (exit 2); help says which mounts are listed; a settings write that fails
// exits 1.
func TestVolumesArguments(t *testing.T) {
	f := cacheFixture(t)
	mnt := fakeVolume(t)
	for _, bad := range [][]string{{"volumes", "allow"}, {"volumes", "allow", ""}, {"volumes", "deny", " "}, {"volumes", "deny", mnt, mnt}, {"volumes", "allow", "--json", mnt}} {
		wantExit(t, 2, bad...)
	}
	_, help, _ := bb(t, "help", "volumes")
	if !strings.Contains(help, "mounts macOS reports under /Volumes, excluding hidden helper mounts") {
		t.Fatalf("volumes help:\n%s", help)
	}
	wantExit(t, 0, "volumes", "--json")
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o755)
	f.Write(f.Home, ".busboy/settings.json", `{}`)
	if os.Getuid() != 0 {
		os.Chmod(dir, 0o500)
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
		wantExit(t, 1, "volumes", "allow", mnt)
		os.Chmod(dir, 0o755)
	}
	wantExit(t, 0, "volumes", "allow", mnt)
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); !strings.Contains(string(b), mnt) {
		t.Fatalf("settings: %s", b)
	}
}
