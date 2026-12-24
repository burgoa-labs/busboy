package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/guard"
)

type rmOut struct {
	OK      *bool            `json:"ok"`
	Error   string           `json:"error"`
	Review  *string          `json:"review"`
	Moved   []any            `json:"moved"`
	Skipped []any            `json:"skipped"`
	Refused []map[string]any `json:"refused"`
	Items   []any            `json:"items"`
	Batch   string           `json:"batch"`
}

func parseRm(t *testing.T, out string) rmOut {
	t.Helper()
	var r rmOut
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.OK == nil {
		t.Fatalf("rm json: %v\n%s", err, out)
	}
	return r
}

// An explicit path is resolved on its own: a cleanup candidate
// is planned; a path no rule covers, a missing path and a protected path are
// refused with their own reasons, never only "not in the scan results".
func TestRmExplicitPath(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	if code, out, e := bb(t, "rm", bun, "--dry-run", "--json"); code != 0 || len(parseRm(t, out).Items) != 1 {
		t.Fatalf("candidate: %d %s %s", code, out, e)
	}
	// Inside $HOME, a path no rule covers is a
	// "chosen by you" item; outside $HOME it is still refused.
	plain := filepath.Join(f.Home, "Documents", "notes")
	os.MkdirAll(plain, 0o755)
	code, out, e := bb(t, "rm", plain, "--dry-run")
	if code != 0 || !strings.Contains(out, "busboy didn't flag this; you are choosing it.") {
		t.Fatalf("no rule, inside home: %d %q %q", code, out, e)
	}
	outside := filepath.Join(f.Root, "elsewhere")
	os.MkdirAll(outside, 0o755)
	code, _, e = bb(t, "rm", outside, "--dry-run")
	if code != 1 || !strings.Contains(e, "is not something "+prog()+" cleans (no matching rule)") || !strings.Contains(e, prog()+" paths lists what "+prog()+" cleans; "+prog()+" review lists what it found.") {
		t.Fatalf("no rule, outside home: %d %q", code, e)
	}
	code, _, e = bb(t, "rm", filepath.Join(f.Home, "nope"), "--dry-run")
	if code != 1 || !strings.Contains(e, "does not exist") {
		t.Fatalf("missing: %d %q", code, e)
	}
	if _, err := guard.PinPath(bun); err != nil {
		t.Fatal(err)
	}
	code, _, e = bb(t, "rm", bun, "--dry-run")
	if code != 1 || !strings.Contains(e, "protected") {
		t.Fatalf("protected: %d %q", code, e)
	}
	for _, s := range []string{e} {
		if strings.Contains(s, "not in the scan results") {
			t.Fatal("said only 'not in the scan results'")
		}
	}
}

// A worktree outside the configured roots is scanned on demand through
// its own folder.
func TestRmWorktreeOutsideRoots(t *testing.T) {
	f := cacheFixture(t)
	repo := f.Repo("elsewhere/app")
	wt := f.Worktree(repo, "a", "feat-a")
	cfg := filepath.Join(f.Home, "roots.yaml")
	os.WriteFile(cfg, []byte("version: 1\nworktree_roots: ['~/none']\ncategories: []\n"), 0o644)
	// A new worktree is kept (it has unpushed work); what matters is that the
	// scan found it and says why, rather than "no matching rule".
	code, out, e := bb(t, "rm", wt, "--config", cfg, "--dry-run", "--json")
	r := parseRm(t, out)
	if code != 1 || len(r.Refused) != 1 || !strings.Contains(r.Refused[0]["why"].(string), "tier is") {
		t.Fatalf("worktree outside roots: %d %s %s", code, out, e)
	}
}

// One refused pick and nothing moves (exit 1); JSON carries refused.
func TestRmAllOrNothingBeforeMove(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	code, out, _ := bb(t, "rm", bun, filepath.Join(f.Home, "nope"), "--yes", "--json")
	r := parseRm(t, out)
	if code != 1 || *r.OK || len(r.Refused) != 1 || len(r.Moved) != 0 {
		t.Fatalf("rm with one bad pick: %d %s", code, out)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("moved although a pick was refused")
	}
}

// No terminal and no --yes prints the plan and refuses,
// exit 2, text and JSON (with review, moved, skipped and refused).
func TestRmRefusesWithoutTerminal(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	code, out, e := bb(t, "rm", bun)
	if code != 2 || !strings.Contains(out, ".bun/install/cache") || !strings.Contains(e, notConfirmedMsg) {
		t.Fatalf("rm: %d %q %q", code, out, e)
	}
	code, out, _ = bb(t, "rm", bun, "--json")
	r := parseRm(t, out)
	if code != 2 || *r.OK || r.Error != notConfirmedMsg || r.Review == nil || r.Moved == nil || r.Skipped == nil || r.Refused == nil {
		t.Fatalf("rm --json: %d %s", code, out)
	}
	code, out, _ = bb(t, "rm", bun, "--yes", "--json")
	r = parseRm(t, out)
	if code != 0 || !*r.OK || len(r.Moved) != 1 || r.Batch == "" {
		t.Fatalf("rm --yes --json: %d %s", code, out)
	}
}

// A partial scan moves nothing, exit 1.
func TestRmPartialScan(t *testing.T) {
	f := cacheFixture(t)
	partialScans(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	code, out, _ := bb(t, "rm", bun, "--yes", "--json")
	if r := parseRm(t, out); code != 1 || *r.OK || !strings.Contains(r.Error, "partial") {
		t.Fatalf("partial rm: %d %s", code, out)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("moved from a partial scan")
	}
}

// rm takes the lock before its plan; another busboy holding it stops rm.
func TestRmStopsWhileLocked(t *testing.T) {
	f := cacheFixture(t)
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	bun := filepath.Join(f.Home, ".bun/install/cache")
	if code, _, e := bb(t, "rm", bun, "--yes"); code != 1 || !strings.Contains(e, "another busboy is working") {
		t.Fatalf("locked rm: %d %q", code, e)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("moved while locked")
	}
}
