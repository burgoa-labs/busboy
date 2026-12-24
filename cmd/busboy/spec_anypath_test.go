package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/burgoa-labs/busboy/internal/guard"
)

// At a terminal rm shows the note, asks, and a decline (or
// Enter) moves nothing, exit 0.
func TestRmAnyPathPromptAndDecline(t *testing.T) {
	f := cacheFixture(t)
	dir := filepath.Join(f.Home, "notes", "old-export")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"n\n", "\n"} {
		interactive(t, answer)
		code, out, _ := ttyRun("rm", dir)
		if code != 0 || !strings.Contains(out, "busboy didn't flag this; you are choosing it.") || !strings.Contains(out, "Move 1 item") || !strings.Contains(out, "Nothing moved") {
			t.Fatalf("answer %q: %d\n%s", answer, code, out)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatal("a decline moved the item")
		}
	}
}

// At a terminal, --remember asks exact path, pattern or nothing.
func TestRememberPromptAtTerminal(t *testing.T) {
	f := cacheFixture(t)
	dir := filepath.Join(f.Home, "notes", "old-export")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	interactive(t, "")
	// A terminal hands over one line per read; so does this reader.
	stdin = iotest.OneByteReader(strings.NewReader("y\n2\n"))
	code, out, _ := ttyRun("rm", dir, "--remember")
	if code != 0 || !strings.Contains(out, "Remember this exact path [1], everything named old-export next to it") {
		t.Fatalf("%d\n%s", code, out)
	}
	b, err := os.ReadFile(filepath.Join(f.Home, ".busboy", "remembered.yaml"))
	if err != nil || !strings.Contains(string(b), "/*/old-export") {
		t.Fatalf("pattern not saved: %v\n%s", err, b)
	}
}

// rm --dry-run --override-protection never asks for an
// override at a terminal.
func TestRmDryRunNeverPromptsOverride(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	if _, err := guard.PinPath(bun); err != nil {
		t.Fatal(err)
	}
	interactive(t, bun+"\n")
	code, out, errb := ttyRun("rm", bun, "--override-protection", "--dry-run")
	if strings.Contains(out, "Type its path") || code != 1 || !strings.Contains(errb, "dry run never asks") {
		t.Fatalf("dry run asked for an override: %d\n%s\n%s", code, out, errb)
	}
	if r := stdin.(*strings.Reader); r.Len() != len(bun)+1 {
		t.Fatal("dry run read an answer")
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("dry run moved")
	}
}

// A dangling holding-root symlink is an error, never
// "holding is empty".
func TestDanglingHoldingRootIsAnError(t *testing.T) {
	f := cacheFixture(t)
	root := filepath.Join(f.Home, ".busboy", "holding")
	os.RemoveAll(root)
	os.MkdirAll(filepath.Dir(root), 0o755)
	if err := os.Symlink(filepath.Join(f.Root, "gone"), root); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status"}, {"status", "--json"}, {"undo"}} {
		code, out, errb := bb(t, args...)
		if code != 1 || strings.Contains(out, "Holding is empty") {
			t.Errorf("%v: %d %s %s", args, code, out, errb)
		}
	}
}
