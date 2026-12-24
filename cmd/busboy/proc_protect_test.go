package main

// Real-process tests for protections: a
// protect or a session start races a real clean in another process.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (w *procWorld) twoCaches() (bun, yarn string) {
	w.write(".bun/install/cache/a.bin", strings.Repeat("a", 3000))
	w.write(".cache/yarn/b.bin", strings.Repeat("b", 3000))
	return filepath.Join(w.Home, ".bun/install/cache"), filepath.Join(w.Home, ".cache/yarn")
}

// A pin added between the plan and the move (after the plan,
// before the last check) stops that item; the other item still moves; exit 1.
func TestProcPinAddedBetweenPlanAndMove(t *testing.T) {
	w := newProcWorld(t)
	bun, yarn := w.twoCaches()
	r := w.start("move.before-lock", "clean", "--yes", "--json")
	first := r.waitPoint("move.before-lock")
	if code, out, errb := w.bb("protect", first); code != 0 {
		t.Fatalf("protect: %d %s %s", code, out, errb)
	}
	r.release("move.before-lock")
	code, out, _ := r.wait()
	if code != 1 || !strings.Contains(out, "protected since the plan") {
		t.Fatalf("clean: %d %s", code, out)
	}
	if !pexists(first) {
		t.Fatal("the item pinned between plan and move was moved")
	}
	other := bun
	if first == bun {
		other = yarn
	}
	if pexists(other) {
		t.Fatal("the unprotected item should have moved")
	}
}

// Two bb processes at once. While a clean is between its last
// protection check and its move (state lock held), a protect in another
// process can't finish: it returns only after the move, so a protect that
// succeeded is never followed by that move.
func TestProcProtectWaitsForMoveInProgress(t *testing.T) {
	w := newProcWorld(t)
	w.twoCaches()
	r := w.start("move.before-rename", "clean", "--yes", "--json")
	first := r.waitPoint("move.before-rename")
	p := w.start("", "protect", first)
	time.Sleep(700 * time.Millisecond)
	select {
	case err := <-p.done:
		p.done <- err
		t.Fatalf("protect finished while a move held the state lock: %v %s %s", err, p.out.String(), p.errb.String())
	default:
	}
	r.release("move.before-rename")
	if code, out, _ := r.wait(); code != 0 {
		t.Fatalf("clean: %d %s", code, out)
	}
	if code, _, errb := p.wait(); code != 0 {
		t.Fatalf("protect: %d %s", code, errb)
	}
	if pexists(first) {
		t.Fatal("the move was not finished before protect returned")
	}
}

// A dev session started between plan and move stops items in its
// project.
func TestProcSessionStartedBetweenPlanAndMove(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	r := w.start("move.before-lock", "clean", "--yes", "--json")
	r.waitPoint("move.before-lock")
	if code, out, errb := w.bb("start", "--project", filepath.Join(w.Home, ".cache"), "--json"); code != 0 {
		r.release("move.before-lock")
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	r.release("move.before-lock")
	code, out, _ := r.wait()
	if code != 1 || !strings.Contains(out, "dev session open") || !pexists(yarn) {
		t.Fatalf("clean: %d %s", code, out)
	}
}

// A blank pin file, JSON null, or a pin symlink that points
// nowhere is an error, never "no protections": protect --list exits 1 and
// clean moves nothing.
func TestProcBrokenPinFileFailsClosed(t *testing.T) {
	for _, tc := range []string{"blank", "null", "dangling"} {
		t.Run(tc, func(t *testing.T) {
			w := newProcWorld(t)
			bun, yarn := w.twoCaches()
			pins := filepath.Join(w.Home, ".busboy", "protected.json")
			switch tc {
			case "blank":
				_ = os.WriteFile(pins, []byte("  \n"), 0o600)
			case "null":
				_ = os.WriteFile(pins, []byte("null"), 0o600)
			case "dangling":
				_ = os.Symlink(filepath.Join(w.Root, "gone.json"), pins)
			}
			if code, out, _ := w.bb("protect", "--list", "--json"); code != 1 || !strings.Contains(out, `"ok": false`) {
				t.Fatalf("protect --list: %d %s", code, out)
			}
			code, out, errb := w.bb("clean", "--yes", "--json")
			if code == 0 || !pexists(bun) || !pexists(yarn) {
				t.Fatalf("clean with a broken pin file: %d %s %s", code, out, errb)
			}
		})
	}
}

// protect returns success only after its write is durable: a
// folder sync that fails is an error (exit 1), not ignored.
func TestProcProtectSyncFailureIsAnError(t *testing.T) {
	w := newProcWorld(t)
	bun, _ := w.twoCaches()
	w.extra = []string{"BUSBOY_TEST_FAIL=syncdir"}
	code, out, errb := w.bb("protect", bun)
	if code != 1 || !strings.Contains(out+errb, "sync") {
		t.Fatalf("protect with a failing folder sync: %d %s %s", code, out, errb)
	}
}
