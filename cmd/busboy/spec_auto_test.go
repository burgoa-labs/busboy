package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/stats"
)

func autoSettings(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".busboy", "settings.json"))
	if err != nil {
		return map[string]any{}
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Unknown choices and extra words are usage errors (exit 2), one JSON
// object with ok false when --json is given to status, run or the choice.
func TestAutoChoicesAndExtraWords(t *testing.T) {
	cacheFixture(t)
	stubLaunchd(t)
	for _, args := range [][]string{
		{"auto", "bogus"}, {"auto", "status", "extra"}, {"auto", "on", "extra"},
		{"auto", "off", "extra"}, {"auto", "run", "dry-run"},
	} {
		if code, _, _ := bb(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	for _, args := range [][]string{
		{"auto", "bogus", "--json"}, {"auto", "status", "extra", "--json"}, {"auto", "run", "extra", "--json"},
	} {
		code, out, _ := bb(t, args...)
		var m map[string]any
		if code != 2 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false || m["error"] == "" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
}

// status reports the plist, launchd's loaded state and both
// times apart; "on" only when loaded; a mismatch is said and exits 1.
func TestAutoStatusThreeFacts(t *testing.T) {
	cacheFixture(t)
	fake := stubLaunchd(t)
	status := func() (int, autoStatus, string) {
		code, out, _ := bb(t, "auto", "status", "--json")
		var st autoStatus
		if err := json.Unmarshal([]byte(out), &st); err != nil {
			t.Fatalf("status json: %v %s", err, out)
		}
		_, text, _ := bb(t, "auto", "status")
		return code, st, text
	}
	if code, st, _ := status(); code != 0 || st.On || st.Loaded || st.PlistExists {
		t.Fatalf("fresh: %d %+v", code, st)
	}
	if code, out, e := bb(t, "auto", "on", "--time", "04:30"); code != 0 {
		t.Fatalf("on: %d %s %s", code, out, e)
	}
	code, st, text := status()
	if code != 0 || !st.On || !st.Loaded || !st.PlistExists || st.LaunchdTime != "04:30" || st.SettingsTime != "04:30" {
		t.Fatalf("on: %d %+v", code, st)
	}
	if !strings.Contains(text, "plist: present") || !strings.Contains(text, "launchd: loaded") || !strings.Contains(text, "launchd 04:30, settings 04:30") {
		t.Fatalf("status text lacks the three facts:\n%s", text)
	}
	// Settings changed by hand: launchd still runs at the old time.
	s := autoSettings(t)
	s["auto_time"] = "06:00"
	writeSettings(t, os.Getenv("HOME"), s)
	if code, st, text := status(); code != 1 || st.OK || !st.On || !strings.Contains(text, "launchd runs it at 04:30 but settings say 06:00") {
		t.Fatalf("time mismatch: %d %+v\n%s", code, st, text)
	}
	// launchd lost the job: the plist alone is not "on".
	fake.loaded = false
	if code, st, text := status(); code != 1 || st.On || !st.PlistExists || !strings.Contains(text, "busboy auto is off") || !strings.Contains(text, "launchd has not loaded it") {
		t.Fatalf("plist without job: %d %+v\n%s", code, st, text)
	}
	// MCP auto_status reads the same state.
	if st := readAutoStatus(); st.On || st.OK {
		t.Fatalf("auto_status view: %+v", st)
	}
}

// On writes settings and plist and loads the job; if loading fails both
// go back to what they were and it exits 1. --dry-run changes nothing.
func TestAutoOnRollsBackWhenLoadFails(t *testing.T) {
	f := cacheFixture(t)
	fake := stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"auto_time": "03:15"})
	if code, out, _ := bb(t, "auto", "on", "--time", "05:00", "--dry-run"); code != 0 || !strings.Contains(out, "<integer>5</integer>") {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if exists(autoPlistPath()) || autoSettings(t)["auto_time"] != "03:15" || len(fake.calls) != 0 {
		t.Fatalf("dry run changed something: %v %v", autoSettings(t), fake.calls)
	}
	fake.failBootstrap = true
	code, _, errOut := bb(t, "auto", "on", "--time", "05:00")
	if code != 1 || !strings.Contains(errOut, "Bootstrap failed") {
		t.Fatalf("failed load: %d %s", code, errOut)
	}
	if exists(autoPlistPath()) || autoSettings(t)["auto_time"] != "03:15" || fake.loaded {
		t.Fatalf("not rolled back: plist %v settings %v loaded %v", exists(autoPlistPath()), autoSettings(t), fake.loaded)
	}
	// An earlier good setup comes back as it was.
	if code, _, e := bb(t, "auto", "on", "--time", "04:00"); code != 0 {
		t.Fatalf("on: %d %s", code, e)
	}
	before, _ := os.ReadFile(autoPlistPath())
	fake.failBootstrap = true
	if code, _, _ := bb(t, "auto", "on", "--time", "07:00"); code != 1 {
		t.Fatalf("second failed load exit %d", code)
	}
	after, _ := os.ReadFile(autoPlistPath())
	if string(before) != string(after) || autoSettings(t)["auto_time"] != "04:00" || !fake.loaded {
		t.Fatalf("old job not restored: settings %v loaded %v", autoSettings(t), fake.loaded)
	}
}

// Off asks launchd; a job that stays loaded keeps its plist and exits 1;
// "off" only after launchd says the job is gone.
func TestAutoOffConfirmsWithLaunchd(t *testing.T) {
	cacheFixture(t)
	fake := stubLaunchd(t)
	if code, _, e := bb(t, "auto", "on"); code != 0 {
		t.Fatalf("on: %d %s", code, e)
	}
	fake.stuck = true
	code, out, errOut := bb(t, "auto", "off")
	if code != 1 || !exists(autoPlistPath()) || !strings.Contains(out+errOut, "still has the job loaded") || strings.Contains(out, "busboy auto is off") {
		t.Fatalf("stuck off: %d %s %s", code, out, errOut)
	}
	fake.stuck = false
	if code, out, e := bb(t, "auto", "off"); code != 0 || exists(autoPlistPath()) || fake.loaded || !strings.Contains(out, "off") {
		t.Fatalf("off: %d %s %s", code, out, e)
	}
	// A job loaded without its plist is still unloaded by off.
	fake.loaded, fake.plist = true, []byte(autoPlist("/x/bb", 3, 0))
	if code, _, e := bb(t, "auto", "off"); code != 0 || fake.loaded {
		t.Fatalf("off without plist: %d %s", code, e)
	}
	if code, _, _ := bb(t, "auto", "off", "--dry-run"); code != 0 {
		t.Fatalf("off dry run exit %d", code)
	}
}

// A partial scan moves nothing, says partial, exits 1.
func TestAutoRunPartialScanMovesNothing(t *testing.T) {
	f := cacheFixture(t)
	stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true})
	partialScans(t)
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || code != 1 || !r.Partial || r.OK || (r.Quick != nil && r.Quick.Moved > 0) {
		t.Fatalf("partial run: %d %s", code, out)
	}
	if !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("moved from a partial scan")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatalf("partial run made %d batches", len(bs))
	}
}

// Moved items and skips (with reasons) are listed; a skip exits 1.
func TestAutoRunListsMovedAndSkipped(t *testing.T) {
	f := cacheFixture(t)
	stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true})
	gone := filepath.Join(f.Home, ".cache/yarn")
	afterPlanHook = func() { os.RemoveAll(gone) }
	t.Cleanup(func() { afterPlanHook = nil })
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || code != 1 || r.Quick == nil || r.Quick.Moved == 0 || len(r.Quick.MovedItems) != r.Quick.Moved || r.Quick.Batch == "" {
		t.Fatalf("run: %d %s", code, out)
	}
	found := false
	for _, s := range r.Quick.SkippedItems {
		if s.Path == gone && s.Why != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("skip not listed with a reason: %s", out)
	}
	// text lists them too
	t.Run("text", func(t *testing.T) {
		f := cacheFixture(t)
		writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true})
		gone := filepath.Join(f.Home, ".cache/yarn")
		afterPlanHook = func() { os.RemoveAll(gone) }
		code, text, _ := bb(t, "auto", "run")
		if code != 1 || !strings.Contains(text, "    moved ~/") || !strings.Contains(text, ", batch ") || !strings.Contains(text, "    skipped ~/.cache/yarn: ") {
			t.Fatalf("text does not list moved and skipped items: %d\n%s", code, text)
		}
	})
}

// A batch record write that fails after a move still names the
// batch and what moved, exits 1, and never says "nothing moved".
func TestAutoRunMoveErrorStillListsMoved(t *testing.T) {
	f := cacheFixture(t)
	stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true})
	failAfterFirstMove(t)
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || code != 1 || r.OK || r.Quick == nil || r.Quick.Moved != 1 || len(r.Quick.MovedItems) != 1 || r.Quick.Batch == "" || r.Quick.Error == "" {
		t.Fatalf("failed write: %d %s", code, out)
	}
}

// The same for clean and quick, in text and JSON.
func TestCleanAndQuickMoveErrorStillListMoved(t *testing.T) {
	for _, cmd := range [][]string{{"clean", "--yes"}, {"quick", "--yes"}} {
		t.Run(cmd[0], func(t *testing.T) {
			f := cacheFixture(t)
			writeSettings(t, f.Home, map[string]any{"protect_days": -1})
			failAfterFirstMove(t)
			code, out, _ := bb(t, append(cmd, "--json")...)
			var m struct {
				OK     bool          `json:"ok"`
				Moved  []clean.Entry `json:"moved"`
				Batch  string        `json:"batch"`
				Result *clean.Result `json:"result"` // clean's shape
			}
			if json.Unmarshal([]byte(out), &m) == nil && m.Result != nil {
				m.Moved = m.Result.Moved
				if m.Result.Batch != nil {
					m.Batch = m.Result.Batch.ID
				}
			}
			if code != 1 || m.OK || len(m.Moved) != 1 || m.Batch == "" {
				t.Fatalf("json: %d %s", code, out)
			}
			f = cacheFixture(t) // a fresh HOME: recovery of the first run must not hit the hook
			writeSettings(t, f.Home, map[string]any{"protect_days": -1})
			failAfterFirstMove(t)
			code, text, errOut := bb(t, cmd...)
			if code != 1 || strings.Contains(text, "Nothing moved") || !strings.Contains(text+errOut, "batch record") || !strings.Contains(text, "Moved 1 item") || !strings.Contains(text, "Batch: ") {
				t.Fatalf("text: %d %s %s", code, text, errOut)
			}
		})
	}
}

// failAfterFirstMove makes the batch record write after this run's first
// completed move fail.
func failAfterFirstMove(t *testing.T) {
	t.Helper()
	clean.ManifestWriteHook = func(b *clean.Batch) error {
		for _, e := range b.Items {
			if e.State == "" {
				clean.ManifestWriteHook = nil
				return errors.New("disk full")
			}
		}
		return nil
	}
	t.Cleanup(func() { clean.ManifestWriteHook = nil })
}

// Without auto_quick, auto run only reports; with it, safe items move
// to holding with no terminal and no --yes, and nothing is ever deleted.
func TestAutoRunMovesOnlyWhenOptedIn(t *testing.T) {
	f := cacheFixture(t)
	stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || code != 0 || r.Quick != nil || r.SafeItems == 0 {
		t.Fatalf("report-only run: %d %s", code, out)
	}
	if bs, _ := clean.Batches(); len(bs) != 0 || !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("auto run moved without auto_quick")
	}
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true, "auto_empty_expired": true, "holding_days": -1})
	code, out, _ = bb(t, "auto", "run", "--json")
	if json.Unmarshal([]byte(out), &r) != nil || code != 0 || r.Quick == nil || r.Quick.Moved == 0 {
		t.Fatalf("auto_quick run: %d %s", code, out)
	}
	bs, _ := clean.Batches()
	if len(bs) != 1 || len(bs[0].Items) != r.Quick.Moved {
		t.Fatalf("moved items are not all in holding: %d batches", len(bs))
	}
	evs := stats.ReadLog()
	for _, e := range evs {
		if e.Action == "empty" || e.Action == "empty_finish" {
			t.Fatalf("auto run deleted: %+v", e)
		}
	}
}

// status never substitutes the plist's time for launchd's: a
// loaded job whose time launchd doesn't report is a problem (exit 1), and a
// plist that exists but can't be read is reported, not taken as read.
func TestAutoStatusUnknownTimeAndUnreadablePlist(t *testing.T) {
	cacheFixture(t)
	fake := stubLaunchd(t)
	if code, _, e := bb(t, "auto", "on", "--time", "05:00"); code != 0 {
		t.Fatalf("on: %d %s", code, e)
	}
	fake.noTime = true
	code, out, _ := bb(t, "auto", "status", "--json")
	var st autoStatus
	if json.Unmarshal([]byte(out), &st) != nil || code != 1 || st.OK || st.LaunchdTime != "" || !strings.Contains(st.Error, "didn't say when it runs") {
		t.Fatalf("unknown launchd time: %d %s", code, out)
	}
	fake.noTime = false
	if os.Geteuid() != 0 {
		os.Chmod(autoPlistPath(), 0)
		t.Cleanup(func() { os.Chmod(autoPlistPath(), 0o644) })
		code, out, _ = bb(t, "auto", "status", "--json")
		if json.Unmarshal([]byte(out), &st) != nil || code != 1 || !st.PlistExists || !strings.Contains(st.Error, "can't be read") {
			t.Fatalf("unreadable plist: %d %s", code, out)
		}
	}
}

// When putting things back fails too, on says what it could not put
// back; it never claims the rollback worked.
func TestAutoOnReportsFailedRollback(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder")
	}
	cacheFixture(t)
	fake := stubLaunchd(t)
	dir := filepath.Dir(autoPlistPath())
	fake.failBootstrap = true
	fake.onBootstrapFail = func() { os.Chmod(dir, 0o555) }
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	code, _, errOut := bb(t, "auto", "on", "--time", "05:00")
	if code != 1 || !strings.Contains(errOut, "putting things back failed") || strings.Contains(errOut, "were put back") {
		t.Fatalf("failed rollback: %d %s", code, errOut)
	}
}

// When launchd can't be asked after bootout, off keeps the plist,
// says so and exits 1; it never reports "off" unconfirmed.
func TestAutoOffFailedSecondProbe(t *testing.T) {
	cacheFixture(t)
	fake := stubLaunchd(t)
	if code, _, e := bb(t, "auto", "on"); code != 0 {
		t.Fatalf("on: %d %s", code, e)
	}
	fake.bootedOut, fake.probeFailsAfterBootout = false, true
	code, out, errOut := bb(t, "auto", "off")
	if code != 1 || !exists(autoPlistPath()) || !strings.Contains(errOut, "could not be asked") || strings.Contains(out, "is off") {
		t.Fatalf("failed probe: %d %s %s", code, out, errOut)
	}
}
