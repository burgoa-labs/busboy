package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
)

type quickOut struct {
	OK       *bool  `json:"ok"`
	DryRun   bool   `json:"dry_run"`
	Error    string `json:"error"`
	Partial  bool   `json:"partial"`
	Batch    string `json:"batch"`
	Undo     string `json:"undo"`
	Bytes    int64  `json:"bytes"`
	Moved    []any  `json:"moved"`
	Skipped  []any  `json:"skipped"`
	Recover  []any  `json:"recovered"`
	Reminder any    `json:"expired_reminder"`
	Plan     *struct {
		Items []any `json:"items"`
	} `json:"plan"`
}

func parseQuick(t *testing.T, out string) quickOut {
	t.Helper()
	var q quickOut
	if err := json.Unmarshal([]byte(out), &q); err != nil || q.OK == nil {
		t.Fatalf("quick json: %v\n%s", err, out)
	}
	return q
}

// quick --json; usage mistakes exit 2; JSON or no
// terminal without --yes refuses with exit 2 and moves nothing.
func TestQuickJSON(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	for _, args := range [][]string{{"quick", "extra"}, {"quick", "--dry-run", "--yes"}, {"quick", "--json", "--dry-run", "--yes"}} {
		if code, _, _ := bb(t, args...); code != 2 {
			t.Fatalf("%q: exit %d", args, code)
		}
	}
	code, out, _ := bb(t, "quick", "--json", "--dry-run")
	q := parseQuick(t, out)
	if code != 0 || !*q.OK || !q.DryRun || q.Plan == nil || len(q.Plan.Items) != 3 || q.Recover == nil {
		t.Fatalf("dry run: %d %s", code, out)
	}
	code, out, _ = bb(t, "quick", "--json")
	q = parseQuick(t, out)
	if code != 2 || *q.OK || q.Error != notConfirmedMsg || q.Plan == nil {
		t.Fatalf("json without --yes: %d %s", code, out)
	}
	// With --json, even at a terminal, nothing asks: it refuses
	// with exit 2, the plan in the one JSON object, and moves nothing (an
	// answer typed at the terminal is never read).
	interactive(t, "y\n")
	code, out, errOut := ttyRun("quick", "--json")
	q = parseQuick(t, out)
	if code != 2 || *q.OK || q.Error != notConfirmedMsg || q.Plan == nil || len(q.Plan.Items) != 3 || strings.Contains(errOut+out, "[y/N]") {
		t.Fatalf("json at a terminal without --yes: %d %s %s", code, out, errOut)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("moved after a decline")
	}
	stdinTTY = func() bool { return false }
	code, out, _ = bb(t, "quick", "--json", "--yes")
	q = parseQuick(t, out)
	if code != 0 || !*q.OK || len(q.Moved) != 3 || q.Batch == "" || q.Undo != prog()+" undo "+q.Batch || q.Bytes == 0 || q.Skipped == nil {
		t.Fatalf("quick --json --yes: %d %s", code, out)
	}
}

// A partial scan moves nothing and exits 1.
func TestQuickPartialScanMovesNothing(t *testing.T) {
	f := cacheFixture(t)
	partialScans(t)
	code, out, _ := bb(t, "quick", "--yes", "--json")
	q := parseQuick(t, out)
	if code != 1 || *q.OK || !q.Partial || len(q.Moved) != 0 {
		t.Fatalf("partial quick: %d %s", code, out)
	}
	if code, _, _ := bb(t, "quick", "--yes"); code != 1 {
		t.Fatalf("partial quick text: %d", code)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved from a partial scan")
	}
}

// quick takes the holding lock before its plan; a second busboy holding
// it stops quick with exit 1. A dry run needs no lock.
func TestQuickStopsWhileLocked(t *testing.T) {
	f := cacheFixture(t)
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	code, out, e := bb(t, "quick", "--yes")
	if code != 1 || !strings.Contains(e, "another busboy is working") || strings.Contains(out, "Safe to clear") {
		t.Fatalf("locked quick: %d %q %q", code, out, e)
	}
	code, out, _ = bb(t, "quick", "--yes", "--json")
	if q := parseQuick(t, out); code != 1 || !strings.Contains(q.Error, "another busboy is working") {
		t.Fatalf("locked quick json: %d %s", code, out)
	}
	if code, _, _ := bb(t, "quick", "--dry-run"); code != 0 {
		t.Fatalf("dry run while locked: %d", code)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved while another busboy held the lock")
	}
}
