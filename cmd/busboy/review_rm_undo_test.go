package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// cacheFixture: a throwaway HOME with two safe caches, review logs, a review app cache and the npm cache.
func cacheFixture(t *testing.T) *testfix.Fix {
	t.Helper()
	f := testfix.New(t)
	old := time.Now().Add(-60 * 24 * time.Hour)
	put := func(rel string, n int) string {
		p := filepath.Join(f.Home, rel)
		f.SafePath(p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put(".bun/install/cache/a", 300000)
	put(".cache/yarn/a", 100000)
	put("Library/Caches/foo/a", 50000)
	put(".npm/_cacache/a", 20000)
	for _, n := range []string{"a", "b", "c"} {
		p := put("Library/Logs/old-"+n+".log", 40000)
		os.Chtimes(p, old, old)
	}
	t.Setenv("NO_COLOR", "1")
	stdinTTY = func() bool { return false }
	t.Cleanup(func() {
		stdinTTY = func() bool { fi, err := os.Stdin.Stat(); return err == nil && fi.Mode()&os.ModeCharDevice != 0 }
	})
	return f
}

func bb(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

type reviewJSON struct {
	Schema string `json:"schema"`
	OK     bool   `json:"ok"`
	Review string `json:"review"`
	Items  []struct {
		N         int    `json:"n"`
		ID        string `json:"id"`
		Tier      string `json:"tier"`
		Category  string `json:"category"`
		SizeBytes int64  `json:"size_bytes"`
		Path      string `json:"path"`
		CanRemove bool   `json:"can_remove"`
	} `json:"items"`
}

func review(t *testing.T) reviewJSON {
	t.Helper()
	code, out, errb := bb(t, "review", "--json")
	if code != 0 {
		t.Fatalf("review exit %d: %s %s", code, out, errb)
	}
	var r reviewJSON
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("review json: %v\n%s", err, out)
	}
	return r
}

func (r reviewJSON) bySuffix(t *testing.T, suf string) (int, string, string) {
	t.Helper()
	for _, it := range r.Items {
		if strings.HasSuffix(it.Path, suf) {
			return it.N, it.ID, it.Tier
		}
	}
	t.Fatalf("no item ending in %s: %+v", suf, r.Items)
	return 0, "", ""
}

func TestIDsStable(t *testing.T) {
	cacheFixture(t)
	a, b := review(t), review(t)
	if a.Schema != "busboy.review.v1" || !a.OK || len(a.Items) < 6 {
		t.Fatalf("review = %+v", a)
	}
	for i := range a.Items {
		if a.Items[i].ID != b.Items[i].ID || a.Items[i].N != b.Items[i].N || len(a.Items[i].ID) != 8 {
			t.Fatalf("ids changed between reviews: %+v vs %+v", a.Items[i], b.Items[i])
		}
		if i > 0 && a.Items[i].N != a.Items[i-1].N+1 {
			t.Fatal("numbers must be 1..n")
		}
	}
	if a.Items[0].Tier != "removable" {
		t.Fatalf("first tier = %s", a.Items[0].Tier)
	}
	_, _, tier := a.bySuffix(t, ".npm/_cacache")
	// npm may be keep (node running) or removable; either way the tier is reported.
	if tier == "" {
		t.Fatal("npm cache tier missing")
	}
	code, out, _ := bb(t, "review", "--tier", "review")
	if code != 0 || strings.Contains(out, "Safe to clear") {
		t.Fatalf("--tier review:\n%s", out)
	}
	if code, _, _ := bb(t, "review", "--tier", "bogus", "--json"); code != 2 {
		t.Fatalf("bad tier exit %d", code)
	}
	// A changed item gets a new id.
	_, id, _ := a.bySuffix(t, "install/cache")
	home, _ := os.UserHomeDir()
	os.WriteFile(filepath.Join(home, ".bun/install/cache/new"), bytes.Repeat([]byte("y"), 90000), 0o644)
	c := review(t)
	if _, id2, _ := c.bySuffix(t, "install/cache"); id2 == id {
		t.Fatal("a changed item should get a new id")
	}
}

func TestRmRefusesChangedItem(t *testing.T) {
	f := cacheFixture(t)
	r := review(t)
	n, id, _ := r.bySuffix(t, "install/cache")
	os.WriteFile(filepath.Join(f.Home, ".bun/install/cache/new"), bytes.Repeat([]byte("y"), 90000), 0o644)
	// A number or id from the listing; an explicit path is scanned fresh
	// instead.
	for _, arg := range []string{itoa(n), id} {
		args := []string{"rm", arg, "--yes", "--json"}
		if isNumber(arg) {
			args = append(args, "--review", r.Review)
		}
		code, out, errb := bb(t, args...)
		if code == 0 || !strings.Contains(out, "changed since") {
			t.Fatalf("rm %s should refuse a changed item: exit %d\n%s\n%s", arg, code, out, errb)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("changed item was moved")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("nothing should be in holding")
	}
}

func TestRmRefusesKeepAndExternal(t *testing.T) {
	f := cacheFixture(t)
	// node is running (pinned, so the test no longer depends on the host's process table).
	old := procLister
	t.Cleanup(func() { procLister = old })
	procLister = func(core.Runner) core.ProcLister {
		return core.FakeProcs{Procs: []core.Proc{{PID: 4242, Cmd: "node", Cwd: "/"}}}
	}
	r := review(t)
	n, _, tier := r.bySuffix(t, ".npm/_cacache")
	if tier != "keep" {
		t.Fatalf("npm cache should be keep while node runs, tier %s", tier)
	}
	code, out, _ := bb(t, "rm", "--review", r.Review, itoa(n), "--yes", "--json")
	if code == 0 || !strings.Contains(out, "never removes") {
		t.Fatalf("keep item: exit %d\n%s", code, out)
	}
	// Direct check on the plan logic for keep, independent of running processes.
	code, out, _ = bb(t, "rm", "/Volumes/External/anything", "--yes", "--json")
	if code == 0 || !strings.Contains(out, "another volume") {
		t.Fatalf("external volume: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".npm/_cacache")); err != nil {
		t.Fatal("npm cache moved")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("nothing should be in holding")
	}
}

func TestRmKeepPlanLogic(t *testing.T) {
	items := []core.Item{{Path: "/x/keep", Verdict: core.Keep}}
	p, _ := clean.MakePlan(items, clean.PlanOptions{Paths: []string{"/x/keep"}})
	if len(p.Items) != 0 {
		t.Fatal("keep items never enter a plan")
	}
}

func TestRmNeedsYesWithoutTTY(t *testing.T) {
	f := cacheFixture(t)
	r := review(t)
	n, _, _ := r.bySuffix(t, "install/cache")
	code, out, errb := bb(t, "rm", "--review", r.Review, itoa(n))
	if code != 2 || !strings.Contains(errb, "--yes") {
		t.Fatalf("rm without tty and without --yes: exit %d\n%s\n%s", code, out, errb)
	}
	code, out, _ = bb(t, "rm", "--review", r.Review, itoa(n), "--json")
	if code != 2 || !strings.Contains(out, "\"ok\": false") {
		t.Fatalf("json refusal: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("item moved without --yes")
	}
	if code, _, _ := bb(t, "rm", "--review", r.Review, itoa(n), "--dry-run", "--yes"); code != 2 {
		t.Fatal("--dry-run --yes should be refused")
	}
	if code, _, _ := bb(t, "rm"); code != 2 {
		t.Fatal("rm with no args should be a usage error")
	}
}

func TestRmMovesAndUndo(t *testing.T) {
	f := cacheFixture(t)
	r := review(t)
	n, _, _ := r.bySuffix(t, "install/cache")
	_, id, tier := r.bySuffix(t, "old-a.log")
	if tier != "review" {
		t.Fatalf("log tier %s", tier)
	}
	code, out, errb := bb(t, "rm", "--review", r.Review, itoa(n), id, "--yes", "--json")
	if code != 0 {
		t.Fatalf("rm exit %d\n%s\n%s", code, out, errb)
	}
	var res struct {
		OK    bool          `json:"ok"`
		Batch string        `json:"batch"`
		Moved []clean.Entry `json:"moved"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || !res.OK || len(res.Moved) != 2 || res.Batch == "" {
		t.Fatalf("rm json: %v %+v\n%s", err, res, out)
	}
	for _, p := range []string{".bun/install/cache", "Library/Logs/old-a.log"} {
		if _, err := os.Stat(filepath.Join(f.Home, p)); !os.IsNotExist(err) {
			t.Fatalf("%s still in place", p)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".cache/yarn")); err != nil {
		t.Fatal("rm moved an item that wasn't named")
	}
	code, out, errb = bb(t, "undo", "--json")
	if code != 0 {
		t.Fatalf("undo exit %d\n%s\n%s", code, out, errb)
	}
	var u struct {
		OK       bool          `json:"ok"`
		Batch    string        `json:"batch"`
		Restored []clean.Entry `json:"restored"`
	}
	if err := json.Unmarshal([]byte(out), &u); err != nil || !u.OK || u.Batch != res.Batch || len(u.Restored) != 2 {
		t.Fatalf("undo json: %v %+v\n%s", err, u, out)
	}
	for _, p := range []string{".bun/install/cache/a", "Library/Logs/old-a.log"} {
		if _, err := os.Stat(filepath.Join(f.Home, p)); err != nil {
			t.Fatalf("%s not restored", p)
		}
	}
	if code, out, _ := bb(t, "undo", "--json"); code == 0 || !strings.Contains(out, "nothing to undo") {
		t.Fatalf("undo on empty holding: exit %d\n%s", code, out)
	}
}

func TestUndoNeverOverwrites(t *testing.T) {
	f := cacheFixture(t)
	r := review(t)
	n, _, _ := r.bySuffix(t, "install/cache")
	if code, out, errb := bb(t, "rm", "--review", r.Review, itoa(n), "--yes"); code != 0 {
		t.Fatalf("rm exit %d %s %s", code, out, errb)
	}
	p := filepath.Join(f.Home, ".bun/install/cache")
	os.MkdirAll(p, 0o755)
	os.WriteFile(filepath.Join(p, "fresh"), []byte("new"), 0o644)
	code, out, _ := bb(t, "undo")
	if code == 0 || !strings.Contains(out, "not overwriting") {
		t.Fatalf("undo should refuse to overwrite: exit %d\n%s", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(p, "fresh")); string(b) != "new" {
		t.Fatal("undo overwrote")
	}
}

func TestQuickNonTTYMovesNothing(t *testing.T) {
	f := cacheFixture(t)
	// No terminal and no --yes prints the plan and refuses, exit 2.
	code, out, e := bb(t, "quick")
	if code != 2 || !strings.Contains(out, "Safe to clear") || !strings.Contains(e, "not confirmed: pass --yes or use --dry-run") {
		t.Fatalf("quick off a terminal: exit %d\n%s%s", code, out, e)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("quick moved without confirmation")
	}
	stdin = strings.NewReader("n\n")
	code, out, _ = bb(t, "quick", "--dry-run")
	if code != 0 || !strings.Contains(out, "Dry run") {
		t.Fatalf("quick --dry-run: %s", out)
	}
}

func TestJSONShapes(t *testing.T) {
	cacheFixture(t)
	check := func(args []string, keys ...string) map[string]any {
		code, out, errb := bb(t, args...)
		if code != 0 {
			t.Fatalf("%v exit %d %s %s", args, code, out, errb)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, k := range keys {
			if _, ok := m[k]; !ok {
				t.Fatalf("%v json lacks %q:\n%s", args, k, out)
			}
		}
		return m
	}
	m := check([]string{"now", "--json"}, "schema", "ok", "disk", "safe", "review", "holding", "next")
	if m["schema"] != "busboy.now.v1" {
		t.Fatal(m["schema"])
	}
	check([]string{"review", "--json"}, "schema", "ok", "items", "count")
	check([]string{"status", "--json"}, "schema", "holding", "batches")
	rv := review(t)
	check([]string{"rm", "1", "--review", rv.Review, "--dry-run", "--json"}, "schema", "ok", "dry_run", "items", "moved", "refused")
	if code, out, _ := bb(t, "now", "--bogus", "--json"); code != 2 || !strings.Contains(out, "\"ok\": false") {
		t.Fatalf("now bad flag json: %d %s", code, out)
	}
}

func TestScanReasonOncePerGroup(t *testing.T) {
	cacheFixture(t)
	_, out, _ := bb(t, "scan")
	if n := strings.Count(out, "Category logs.old is set to review"); n != 1 {
		t.Fatalf("shared reason shown %d times:\n%s", n, out)
	}
	if strings.Count(out, "old-a.log") != 1 {
		t.Fatalf("items missing:\n%s", out)
	}
}
