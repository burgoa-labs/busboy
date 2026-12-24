package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/stats"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func scopeAgeAll(t *testing.T, p string, days int) {
	t.Helper()
	old := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	_ = filepath.Walk(p, func(q string, _ os.FileInfo, _ error) error { return os.Chtimes(q, old, old) })
}

// scopeFixture: an old test folder in /private/tmp, an old go-build folder
// in the user temp folder and Chrome's on-device model, all played by the
// fixture.
func scopeFixture(t *testing.T) (f *testfix.Fix, tmpItem, goBuild, model string) {
	f = optOutFixture(t)
	tmpItem = core.Canonical(f.SysPath("/private/tmp/bb-sample"))
	goBuild = core.Canonical(f.SysPath("/private/var/folders/zz/abc0000gn/T/go-build99"))
	model = filepath.Join(f.Home, "Library/Application Support/Google/Chrome/OptGuideOnDeviceModel")
	f.Write(tmpItem, "run/out.json", strings.Repeat("t", 3000))
	f.Write(goBuild, "aa/bb-d", strings.Repeat("g", 2000))
	f.Write(model, "weights.bin", strings.Repeat("m", 5000))
	scopeAgeAll(t, tmpItem, 10)
	scopeAgeAll(t, goBuild, 10)
	return
}

// scan and review list the temp items
// and app data as review items, temp items with the macOS 3-day note and
// app data with its own reason.
func TestReviewListsTempAndAppData(t *testing.T) {
	_, tmpItem, goBuild, model := scopeFixture(t)
	r := reviewArgs(t)
	got := map[string]bool{}
	for _, it := range r.Items {
		got[it.Path] = true
	}
	for _, p := range []string{tmpItem, goBuild, model} {
		if _, ok := got[p]; !ok {
			t.Fatalf("review lacks %s", p)
		}
	}
	code, out, _ := bb(t, "review")
	if code != 0 || !strings.Contains(out, "macOS clears unused temp files after 3 days") || !strings.Contains(out, "app data: the app may download it again or lose offline content; review") {
		t.Fatalf("review text (%d):\n%s", code, out)
	}
	code, out, _ = bb(t, "scan", "--json")
	var rep struct {
		Items []core.Item `json:"items"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
		t.Fatalf("scan --json %d", code)
	}
	for _, it := range rep.Items {
		switch it.Path {
		case tmpItem, goBuild:
			if it.Group != core.GroupTemp || it.Verdict != core.Review {
				t.Errorf("%s: %s %s", it.Path, it.Group, it.Verdict)
			}
		case model:
			if it.Group != core.GroupAppData || it.Verdict != core.Review {
				t.Errorf("%s: %s %s", it.Path, it.Group, it.Verdict)
			}
		}
	}
}

// quick never moves temp items or app data, and clean
// --include-review never moves app data; only an explicit rm pick does.
func TestQuickAndCleanLeaveTempAndAppData(t *testing.T) {
	_, tmpItem, _, model := scopeFixture(t)
	if code, out, errb := bb(t, "quick", "--yes"); code != 0 {
		t.Fatalf("quick: %d %s %s", code, out, errb)
	}
	for _, p := range []string{tmpItem, model} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("quick moved %s", p)
		}
	}
	code, out, errb := bb(t, "clean", "--include-review", "--yes")
	if code != 0 {
		t.Fatalf("clean --include-review: %d %s %s", code, out, errb)
	}
	if _, err := os.Stat(model); err != nil {
		t.Fatal("clean --include-review moved app data")
	}
	if _, err := os.Stat(tmpItem); err == nil {
		t.Fatal("clean --include-review should move the opted-in temp item")
	}
	// The result says the space is not free yet, lists temp
	// items apart and explains df.
	for _, want := range []string{"space freed after", "may be cleared by macOS", "df can differ"} {
		if !strings.Contains(out, want) {
			t.Errorf("clean result lacks %q:\n%s", want, out)
		}
	}
	// Named on clean, app data is refused with the next step.
	code, out, _ = bb(t, "clean", model, "--yes", "--json")
	if _, err := os.Stat(model); err != nil || !strings.Contains(out, "only an explicit pick moves it") {
		t.Fatalf("clean %s: %d %s", model, code, out)
	}
	code, out, errb = bb(t, "rm", model, "--yes", "--json")
	if code != 0 {
		t.Fatalf("rm app data: %d %s %s", code, out, errb)
	}
	if _, err := os.Stat(model); err == nil {
		t.Fatal("an explicit rm pick with --yes should move app data")
	}
}

// stats counts temp items apart as "may be cleared by
// macOS", labels each figure (deleted for good, or moved to holding with
// space freed after empty) and explains df.
func TestStatsTempAndDFNote(t *testing.T) {
	_, tmpItem, _, _ := scopeFixture(t)
	if code, out, errb := bb(t, "rm", tmpItem, "--yes"); code != 0 {
		t.Fatalf("rm: %d %s %s", code, out, errb)
	}
	code, out, _ := bb(t, "stats")
	for _, want := range []string{"Temp items", "may be cleared by macOS", "space freed after", "Deleted for good", "df can differ"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats lacks %q (%d):\n%s", want, code, out)
		}
	}
	code, out, _ = bb(t, "stats", "--json")
	var st struct {
		OK        bool  `json:"ok"`
		TempItems int   `json:"temp_items"`
		TempBytes int64 `json:"temp_bytes"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || !st.OK || st.TempItems != 1 || st.TempBytes == 0 {
		t.Fatalf("stats --json %d: %s", code, out)
	}
	// the overall figure leaves temp items out, and the PNG names them
	// apart and carries the df note
	_, out, _ = bb(t, "stats")
	if !strings.Contains(out, "not counting temp items") || !strings.Contains(out, "not in Cleaned overall") {
		t.Errorf("stats should keep temp items out of the overall figure:\n%s", out)
	}
	full := stats.Build(time.Now())
	sub, foot := statsPNGText(full)
	if !strings.Contains(sub, "may be cleared by macOS") || foot != stats.DFNote {
		t.Errorf("PNG text lacks the temp or df caveat: %q / %q", sub, foot)
	}
}

// A batch whose manifest can't be read is listed as
// unreadable and fails status (exit 1, ok false in JSON), undo, empty,
// stats and the app's footer; it never looks like "nothing held".
func TestUnreadableHoldingIsAnError(t *testing.T) {
	f := optOutFixture(t)
	bad := filepath.Join(f.Home, ".busboy/holding/20261220T000000Z")
	f.Write(bad, "manifest.json", "{not json")
	f.Write(bad, "1-x/blob", "held")
	code, out, errb := bb(t, "status")
	if code != 1 || !strings.Contains(out, "unreadable") || strings.Contains(out, "Holding is empty") {
		t.Fatalf("status: %d %s %s", code, out, errb)
	}
	code, out, _ = bb(t, "status", "--json")
	var st struct {
		OK         bool               `json:"ok"`
		Error      string             `json:"error"`
		Unreadable []clean.Unreadable `json:"unreadable"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &st) != nil || st.OK || st.Error == "" || len(st.Unreadable) != 1 {
		t.Fatalf("status --json: %d %s", code, out)
	}
	for _, args := range [][]string{{"undo"}, {"empty", "--yes"}, {"stats"}, {"stats", "--json"}, {"restore"}} {
		if code, out, errb := bb(t, args...); code != 1 {
			t.Errorf("%v: %d %s %s", args, code, out, errb)
		}
	}
	if h := readHoldInfo(); !h.Unreadable {
		t.Error("the app shows unreadable holding as fine")
	}
}

// A crash-recovery step that fails is reported as failed,
// its journal entry is kept, and the command exits 1 (ok false in JSON).
func TestFailedRecoveryFailsTheCommand(t *testing.T) {
	f := optOutFixture(t)
	id := "20261220T000000Z"
	dir := filepath.Join(f.Home, ".busboy/holding", id)
	orig := filepath.Join(f.Home, "code", "wt")
	f.Write(orig, "file", "back at its path")
	notRepo := filepath.Join(f.Home, "not-a-repo")
	f.Write(notRepo, "x", "x")
	b := clean.Batch{ID: id, Created: time.Now().UTC(), Items: []clean.Entry{{Orig: orig, Held: filepath.Join(dir, "1-wt"), Size: 4,
		Kind: "worktree", Repo: notRepo, State: clean.StateRestoring}}}
	data, _ := json.Marshal(b)
	f.Write(dir, "manifest.json", string(data))
	code, out, errb := bb(t, "status", "--json")
	var st struct {
		OK        bool             `json:"ok"`
		Error     string           `json:"error"`
		Recovered []clean.Recovery `json:"recovered"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &st) != nil || st.OK || !strings.Contains(st.Error, "recovery") {
		t.Fatalf("status --json: %d %s %s", code, out, errb)
	}
	failed := false
	for _, r := range st.Recovered {
		failed = failed || r.Action == "failed"
	}
	if !failed {
		t.Fatalf("the failed repair is not reported: %+v", st.Recovered)
	}
	// The journal entry is kept, so the next run tries again and fails again.
	if code, _, errb := bb(t, "history"); code != 1 || !strings.Contains(errb, "crash recovery") {
		t.Fatalf("history after a failed repair: %d %s", code, errb)
	}
}

// A log that can't be read fails history and
// stats (exit 1, ok false); malformed lines are counted as skipped; a
// finished interrupted delete is shown by history --all and counted by
// stats.
func TestLogErrorsAndFinishedDeletes(t *testing.T) {
	f := optOutFixture(t)
	logp := filepath.Join(f.Home, ".busboy", "clean.log")
	now := time.Now().UTC()
	lines := []string{
		`{"time":"` + now.Add(-2*time.Hour).Format(time.RFC3339) + `","action":"move","batch":"B1","path":"/x/a","bytes":1000,"category":"caches.npm","verdict":"removable"}`,
		`not json at all`,
		`{"time":"` + now.Add(-time.Hour).Format(time.RFC3339) + `","action":"empty_item","batch":"B1","path":"/x/a","bytes":1000}`,
		`{"time":"` + now.Format(time.RFC3339) + `","action":"empty_finish","batch":"B1","bytes":1000,"items":1}`,
	}
	f.Write(filepath.Dir(logp), "clean.log", strings.Join(lines, "\n")+"\n")
	code, out, _ := bb(t, "history", "--all", "--json")
	var h struct {
		OK      bool   `json:"ok"`
		Skipped int    `json:"skipped_lines"`
		Events  []any  `json:"events"`
		Error   string `json:"error"`
	}
	// A line that can't be parsed fails history (exit 1, ok false,
	// error), is counted as skipped, and the readable events are still listed.
	if code != 1 || json.Unmarshal([]byte(out), &h) != nil || h.OK || h.Error == "" || h.Skipped != 1 || !strings.Contains(out, "finished delete") {
		t.Fatalf("history: %d %s", code, out)
	}
	if code, out, errb := bb(t, "history", "--all"); code != 1 || !strings.Contains(out, "finished delete") || !strings.Contains(errb, "could not be parsed") {
		t.Fatalf("history text: %d %s %s", code, out, errb)
	}
	code, out, _ = bb(t, "stats", "--json")
	var st struct {
		FreedBytes int64 `json:"freed_bytes"`
		Skipped    int   `json:"skipped_log_lines"`
	}
	// Totals that skipped a log line are marked incomplete (exit 1).
	if code != 1 || json.Unmarshal([]byte(out), &st) != nil || st.FreedBytes != 1000 || st.Skipped != 1 || !strings.Contains(out, "incomplete") {
		t.Fatalf("stats: %d %s", code, out)
	}
	// A log that can't be read: history and stats exit 1, ok false.
	os.Remove(logp)
	if err := os.Mkdir(logp, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, _ = bb(t, "history", "--json")
	if code != 1 || json.Unmarshal([]byte(out), &h) != nil || h.OK || h.Error == "" {
		t.Fatalf("unreadable log, history: %d %s", code, out)
	}
	if code, out, errb := bb(t, "history"); code != 1 || strings.Contains(out, "No history yet") {
		t.Fatalf("unreadable log, history text: %d %s %s", code, out, errb)
	}
	if code, out, _ := bb(t, "stats", "--json"); code != 1 || !strings.Contains(out, `"ok": false`) {
		t.Fatalf("unreadable log, stats: %d %s", code, out)
	}
}
