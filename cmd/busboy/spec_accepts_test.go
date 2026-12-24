package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
)

// usage runs args and wants exit 2.
func wantExit(t *testing.T, want int, args ...string) (string, string) {
	t.Helper()
	code, out, errOut := bb(t, args...)
	if code != want {
		t.Errorf("%v: exit %d, want %d\n%.400s\n%.400s", args, code, want, out, errOut)
	}
	return out, errOut
}

// empty takes batch ids, --expired, --older AGE above 0, --yes,
// --dry-run (prints the list, exit 0) and --json. Malformed ids, blank values
// and bad ages exit 2; a well-formed id not in holding exits 1 and deletes
// nothing.
func TestEmptyArguments(t *testing.T) {
	_, oldID, newID := holdingFixture(t)
	wantExit(t, 0, "empty", "--dry-run")
	wantExit(t, 0, "empty", oldID, "--dry-run", "--json")
	wantExit(t, 0, "empty", "--expired", "--dry-run")
	wantExit(t, 0, "empty", "--older", "3d", "--dry-run")
	for _, bad := range [][]string{
		{"empty", "2026-01-05"}, {"empty", "20260105T1000"}, {"empty", ""}, {"empty", "  "},
		{"empty", "--older", ""}, {"empty", "--older", "0d"}, {"empty", "--older", "-2d"}, {"empty", "--older", "soon"},
	} {
		wantExit(t, 2, append(bad, "--yes")...)
	}
	out, _ := wantExit(t, 1, "empty", "20000101T000000Z", "--yes", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false {
		t.Errorf("missing batch JSON: %s", out)
	}
	if bs, _ := clean.Batches(); len(bs) != 2 || bs[0].ID != oldID || bs[1].ID != newID {
		t.Fatal("a rejected empty deleted something")
	}
}

// empty exit codes: 0 deleted or declined; 1 named batch missing,
// holding unreadable, or a confirmed item not deleted; 2 usage or nobody to
// confirm (no terminal, or --json without --yes). JSON carries the listed keys.
func TestEmptyExitCodes(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	wantExit(t, 2, "empty", oldID)
	out, _ := wantExit(t, 2, "empty", oldID, "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == "" {
		t.Errorf("--json without --yes: %s", out)
	}
	interactive(t, "n\n")
	if code, _, _ := ttyRun("empty", oldID); code != 0 {
		t.Errorf("declined: exit %d", code)
	}
	stdinTTY = func() bool { return false }
	out, _ = wantExit(t, 0, "empty", oldID, "--yes", "--json")
	var m map[string]any
	json.Unmarshal([]byte(out), &m)
	for _, k := range []string{"schema", "ok", "deleted", "partial", "bytes", "kept", "finished_interrupted", "recovered"} {
		if _, ok := m[k]; !ok {
			t.Errorf("empty JSON lacks %q: %s", k, out)
		}
	}
	wantExit(t, 1, "empty", oldID, "--yes")
	// Holding unreadable.
	os.Chmod(clean.HoldingRoot(), 0o000)
	defer os.Chmod(clean.HoldingRoot(), 0o700)
	if os.Getuid() != 0 {
		wantExit(t, 1, "empty", "--yes")
	}
}

// clean's flags; blank paths and --dry-run with --yes exit 2.
func TestCleanArguments(t *testing.T) {
	f := cacheFixture(t)
	cfg := filepath.Join(f.Home, "cfg.yaml")
	def, _ := os.ReadFile(filepath.Join("..", "..", "internal", "config", "default.yaml"))
	os.WriteFile(cfg, def, 0o600)
	wantExit(t, 0, "clean", "--dry-run", "--include-review", "--json", "--budget", "0", "--config", cfg,
		"--roots", f.Home, "--override-protection", "--lang", "es")
	wantExit(t, 0, "clean", "~/.cache/yarn", "--dry-run")
	wantExit(t, 2, "clean", "")
	wantExit(t, 2, "clean", "~/.cache/yarn", " ")
	wantExit(t, 2, "clean", "--dry-run", "--yes")
	wantExit(t, 2, "clean", "--lang", "")
}

// rm takes numbers, ids or paths; numbers need --review; no items and
// blank items exit 2.
func TestRmArguments(t *testing.T) {
	cacheFixture(t)
	wantExit(t, 2, "rm")
	wantExit(t, 2, "rm", "--yes")
	wantExit(t, 2, "rm", "")
	wantExit(t, 2, "rm", "~/.cache/yarn", "")
	out, errOut := wantExit(t, 2, "rm", "1", "--yes")
	if !strings.Contains(out+errOut, "--review") {
		t.Errorf("number without --review: %s %s", out, errOut)
	}
	wantExit(t, 0, "rm", "~/.cache/yarn", "--dry-run", "--json", "--budget", "0", "--reinstall-ok", "--override-protection")
}

// undo takes an optional batch id or --batch ID; blank or malformed
// ids exit 2.
func TestUndoArguments(t *testing.T) {
	_, oldID, newID := holdingFixture(t)
	for _, bad := range [][]string{{"undo", ""}, {"undo", "x"}, {"undo", "--batch", ""}, {"undo", "--batch", "2026"}, {"undo", oldID, "--batch", newID}} {
		wantExit(t, 2, bad...)
	}
	wantExit(t, 0, "undo", "--batch", oldID, "--json")
	if bs, _ := clean.Batches(); len(bs) != 1 {
		t.Fatal("undo --batch restored the wrong batch")
	}
}

// status describes auto-empty as a reminder only and shows
// holding_days as configured.
func TestStatusHoldingDaysAndReminder(t *testing.T) {
	f, _, _ := holdingFixture(t)
	writeSettings(t, f.Home, map[string]any{"holding_days": 5, "auto_empty_expired": true})
	_, out, _ := bb(t, "status")
	if !strings.Contains(out, "5 days") || strings.Contains(out, "14 days") || !strings.Contains(out, "remind") || !strings.Contains(out, "only "+prog()+" empty deletes") {
		t.Fatalf("status text:\n%s", out)
	}
	_, help, _ := bb(t, "help", "status")
	if !strings.Contains(help, "reminder") {
		t.Fatalf("status help does not call auto-empty a reminder:\n%s", help)
	}
}

// done and start take --project and --json (done also
// --keep-open, start label words and --config); blank values exit 2; a
// project that is not a folder exits 2; a partial scan exits 1.
func TestSessionArguments(t *testing.T) {
	f := optOutFixture(t)
	wantExit(t, 2, "done", "--project", "")
	wantExit(t, 2, "start", "--project", "")
	wantExit(t, 2, "start", "", "--project", f.Home)
	wantExit(t, 2, "start", "--project", filepath.Join(f.Home, "nope"))
	wantExit(t, 2, "start", "--project", f.Home, "--config", "")
	wantExit(t, 0, "start", "fix", "login", "--project", f.Home, "--json")
	wantExit(t, 0, "done", "--project", f.Home, "--keep-open", "--json")
	partialScans(t)
	wantExit(t, 1, "start", "--project", f.Home, "--json")
}

// review takes --category, --tier, --json, --budget, --config,
// --roots; blank values and bad tiers exit 2; a partial scan exits 1.
func TestReviewArguments(t *testing.T) {
	f := cacheFixture(t)
	wantExit(t, 0, "review", "--category", "caches.yarn", "--tier", "removable", "--json", "--budget", "0", "--roots", f.Home)
	wantExit(t, 2, "review", "--tier", "maybe")
	wantExit(t, 2, "review", "--tier", "")
	wantExit(t, 2, "review", "--category", "")
	wantExit(t, 2, "review", "--config", filepath.Join(f.Home, "missing.yaml"))
	partialScans(t)
	wantExit(t, 1, "review", "--json")
}

// --fetch runs git fetch (help says it writes git refs); a failed fetch
// is a warning and makes the scan partial.
func TestFetchFailureIsPartial(t *testing.T) {
	_, help, _ := bb(t, "help", "scan")
	if !strings.Contains(help, "writes git remote-tracking refs") {
		t.Fatalf("scan help does not say --fetch writes refs:\n%s", help)
	}
	f := optOutFixture(t)
	repo := f.Repo("app")
	f.Worktree(repo, "feature", "feature")
	// The remote goes away: git fetch fails.
	f.Git(repo, "remote", "set-url", "origin", filepath.Join(f.Root, "remotes", "gone.git"))
	code, out, errOut := bb(t, "scan", "--fetch", "--json", "--roots", filepath.Join(f.Home, "code"))
	var rep struct {
		OK         bool     `json:"ok"`
		Error      string   `json:"error"`
		Incomplete bool     `json:"incomplete"`
		Warnings   []string `json:"warnings"`
	}
	if json.Unmarshal([]byte(out), &rep) != nil || code != 1 || rep.OK || !rep.Incomplete || rep.Error == "" {
		t.Fatalf("failed fetch: %d %.400s %s", code, out, errOut)
	}
	found := false
	for _, w := range rep.Warnings {
		found = found || strings.Contains(w, "git fetch failed")
	}
	if !found || !strings.Contains(errOut, "git fetch failed") {
		t.Fatalf("no fetch warning: %v %s", rep.Warnings, errOut)
	}
}

// A partial scan exits 1 with incomplete true, ok false and an
// error; a config error exits 2; a full scan is ok.
func TestScanPartialAndExitCodes(t *testing.T) {
	f := cacheFixture(t)
	out, _ := wantExit(t, 0, "scan", "--json")
	if m, _ := oneJSONObject(out); m["ok"] != true || m["incomplete"] != false {
		t.Fatalf("full scan: %.300s", out)
	}
	wantExit(t, 2, "scan", "--config", filepath.Join(f.Home, "missing.yaml"))
	partialScans(t)
	out, _ = wantExit(t, 1, "scan", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["incomplete"] != true || m["error"] == "" || m["error"] == nil {
		t.Fatalf("partial scan JSON: %.300s", out)
	}
	wantExit(t, 1, "scan")
}

// check takes --project, --quiet and --json; an invalid project
// exits 2.
func TestCheckArguments(t *testing.T) {
	f := optOutFixture(t)
	wantExit(t, 0, "check", "--project", f.Home, "--quiet")
	wantExit(t, 0, "check", "--project", f.Home, "--json")
	wantExit(t, 2, "check", "--project", "")
	wantExit(t, 2, "check", "--project", filepath.Join(f.Home, "nope"))
}
