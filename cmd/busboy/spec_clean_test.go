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

// At a terminal a phrase that does not match is a decline:
// nothing moves, exit 0 (never 3).
func TestMismatchedPhraseIsDecline(t *testing.T) {
	f := cacheFixture(t)
	interactive(t, "remove 2 items\n")
	code, out, _ := ttyRun("clean")
	if code != 0 || !strings.Contains(out, "didn't match") {
		t.Fatalf("mismatched phrase: %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved after a mismatched phrase")
	}
	interactive(t, "remove 3 items\n")
	if code, out, _ := ttyRun("clean"); code != 0 || !strings.Contains(out, "Moved 3 items") {
		t.Fatalf("matching phrase: %d\n%s", code, out)
	}
}

// No terminal and no --yes prints the plan and refuses,
// exit 2; with --json the refusal is one object. --dry-run is exit 0.
func TestCleanRefusesWithoutTerminal(t *testing.T) {
	f := cacheFixture(t)
	code, out, e := bb(t, "clean")
	if code != 2 || !strings.Contains(out, "Safe to clear") || !strings.Contains(e, notConfirmedMsg) {
		t.Fatalf("clean: %d %q %q", code, out, e)
	}
	code, out, _ = bb(t, "clean", "--json")
	var m struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
		Plan  *struct {
			Items []any `json:"items"`
		} `json:"plan"`
	}
	if code != 2 || json.Unmarshal([]byte(out), &m) != nil || m.OK == nil || *m.OK || m.Error != notConfirmedMsg || m.Plan == nil || len(m.Plan.Items) != 3 {
		t.Fatalf("clean --json: %d %s", code, out)
	}
	if code, out, _ := bb(t, "clean", "--dry-run", "--json"); code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("clean --dry-run --json: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved without --yes")
	}
}

// A dry run never asks for a protection override, even at a
// terminal with --override-protection.
func TestDryRunNeverPromptsOverride(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	if _, err := guard.PinPath(bun); err != nil {
		t.Fatal(err)
	}
	interactive(t, bun+"\n")
	code, out, _ := ttyRun("clean", bun, "--override-protection", "--dry-run")
	if strings.Contains(out, "Type its path") || code != 1 {
		t.Fatalf("dry run asked for an override: %d\n%s", code, out)
	}
	if r := stdin.(*strings.Reader); r.Len() != len(bun)+1 {
		t.Fatal("dry run read an answer")
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("dry run moved")
	}
}

// A partial scan moves nothing, exit 1, JSON incomplete.
func TestCleanPartialScanMovesNothing(t *testing.T) {
	f := cacheFixture(t)
	partialScans(t)
	code, out, _ := bb(t, "clean", "--yes", "--json")
	if code != 1 || !strings.Contains(out, `"incomplete": true`) || !strings.Contains(out, `"ok": false`) {
		t.Fatalf("partial clean: %d %s", code, out)
	}
	if code, _, _ := bb(t, "clean", "--yes"); code != 1 {
		t.Fatalf("partial clean text: %d", code)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved from a partial scan")
	}
}

// clean takes the lock before its plan; while another busboy
// holds it clean stops (exit 1, text and JSON) and moves nothing.
func TestCleanStopsWhileLocked(t *testing.T) {
	f := cacheFixture(t)
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if code, _, e := bb(t, "clean", "--yes"); code != 1 || !strings.Contains(e, "another busboy is working") {
		t.Fatalf("locked clean: %d %q", code, e)
	}
	if code, out, _ := bb(t, "clean", "--yes", "--json"); code != 1 || !strings.Contains(out, "another busboy is working") {
		t.Fatalf("locked clean json: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".bun/install/cache")); err != nil {
		t.Fatal("moved while locked")
	}
}
