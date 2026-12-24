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

func withAfterPlan(t *testing.T, f func()) {
	t.Helper()
	afterPlanHook = f
	t.Cleanup(func() { afterPlanHook = nil })
}

// A pin added between plan and move stops that
// item ("protected since the plan"), the others still move, exit 1.
func TestPinAddedBetweenPlanAndMove(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	yarn := filepath.Join(f.Home, ".cache/yarn")
	withAfterPlan(t, func() {
		if _, err := guard.PinPath(bun); err != nil {
			t.Fatal(err)
		}
	})
	code, out, errb := bb(t, "rm", bun, yarn, "--yes", "--json")
	var r struct {
		OK      bool `json:"ok"`
		Moved   []clean.Entry
		Skipped []struct{ Path, Why string }
	}
	json.Unmarshal([]byte(out), &r)
	if code != 1 || r.OK || len(r.Moved) != 1 || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Why, "protected since the plan") {
		t.Fatalf("exit %d %+v\n%s\n%s", code, r, out, errb)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("pinned item moved")
	}
	if _, err := os.Stat(yarn); !os.IsNotExist(err) {
		t.Fatal("unpinned item stayed")
	}
}

// A dev session opened between plan and move protects its project
// (clean path through the same engine).
func TestSessionAddedBetweenPlanAndMove(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	withAfterPlan(t, func() {
		os.MkdirAll(filepath.Join(f.Home, ".busboy", "sessions"), 0o700)
		os.WriteFile(filepath.Join(f.Home, ".busboy", "sessions", "x.json"),
			[]byte(`{"schema":"busboy.session.v1","project":"`+filepath.Join(f.Home, ".bun")+`","started":"2026-12-21T00:00:00Z"}`), 0o600)
	})
	code, out, _ := bb(t, "clean", bun, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "protected since the plan") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("item in a new session's project moved")
	}
}

// A pin file that can't be read right before the move stops the run:
// nothing moves, exit 1, and the message names the file.
func TestUnreadablePinsStopMoves(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	withAfterPlan(t, func() {
		os.MkdirAll(filepath.Join(f.Home, ".busboy"), 0o700)
		os.WriteFile(filepath.Join(f.Home, ".busboy", "protected.json"), []byte("{not json"), 0o600)
	})
	code, out, _ := bb(t, "rm", bun, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "protected.json") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("moved with an unreadable pin file")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatalf("batch left: %+v", bs)
	}
}

// protect returns only once the pin is on disk: a move that starts
// right after sees it.
func TestProtectIsDurableBeforeReturn(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	if code, _, _ := bb(t, "protect", bun); code != 0 {
		t.Fatal("protect failed")
	}
	pins, err := guard.LoadPins()
	if err != nil || len(pins) != 1 {
		t.Fatalf("pin not on disk: %v %v", pins, err)
	}
	code, out, _ := bb(t, "rm", bun, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "protected") {
		t.Fatalf("rm of pinned item: exit %d %s", code, out)
	}
}

// overrideRm runs rm PATH --override-protection --yes at a terminal where
// the person types the path when asked.
func overrideRm(t *testing.T, path string) (int, string, string) {
	t.Helper()
	stdinTTY = func() bool { return true }
	t.Cleanup(func() { stdinTTY = func() bool { return false }; stdin = os.Stdin })
	stdin = strings.NewReader(path + "\n")
	return ttyRun("rm", path, "--override-protection", "--yes")
}

// A confirmed override covers only the protection the person
// confirmed. A session added after that, or a pin file that can't be read
// at the move, still stops the item; with nothing new, it moves.
func TestOverrideNeverSkipsRereads(t *testing.T) {
	t.Run("new session", func(t *testing.T) {
		f := cacheFixture(t)
		bun := filepath.Join(f.Home, ".bun/install/cache")
		if _, err := guard.PinPath(bun); err != nil {
			t.Fatal(err)
		}
		withAfterPlan(t, func() {
			os.MkdirAll(filepath.Join(f.Home, ".busboy", "sessions"), 0o700)
			os.WriteFile(filepath.Join(f.Home, ".busboy", "sessions", "x.json"),
				[]byte(`{"schema":"busboy.session.v2","id":"x","project":"`+filepath.Join(f.Home, ".bun")+`","started":"2026-12-21T00:00:00Z"}`), 0o600)
		})
		code, out, errb := overrideRm(t, bun)
		if code != 1 || !strings.Contains(out+errb, "protected since the plan") {
			t.Fatalf("exit %d\n%s\n%s", code, out, errb)
		}
		if _, err := os.Stat(bun); err != nil {
			t.Fatal("moved despite a session added after the override")
		}
	})
	t.Run("unreadable pins", func(t *testing.T) {
		f := cacheFixture(t)
		bun := filepath.Join(f.Home, ".bun/install/cache")
		if _, err := guard.PinPath(bun); err != nil {
			t.Fatal(err)
		}
		withAfterPlan(t, func() {
			os.WriteFile(filepath.Join(f.Home, ".busboy", "protected.json"), []byte("{broken"), 0o600)
		})
		code, out, errb := overrideRm(t, bun)
		if code != 1 || !strings.Contains(out+errb, "protected.json") {
			t.Fatalf("exit %d\n%s\n%s", code, out, errb)
		}
		if _, err := os.Stat(bun); err != nil {
			t.Fatal("moved with an unreadable pin file after an override")
		}
	})
	t.Run("new pin", func(t *testing.T) {
		f := cacheFixture(t)
		bun := filepath.Join(f.Home, ".bun/install/cache")
		if _, err := guard.PinPath(bun); err != nil {
			t.Fatal(err)
		}
		withAfterPlan(t, func() {
			if _, err := guard.PinPath(filepath.Join(f.Home, ".bun")); err != nil {
				t.Fatal(err)
			}
		})
		code, out, errb := overrideRm(t, bun)
		if code != 1 || !strings.Contains(out+errb, "protected since the plan") {
			t.Fatalf("exit %d\n%s\n%s", code, out, errb)
		}
		if _, err := os.Stat(bun); err != nil {
			t.Fatal("moved despite a pin added after the override")
		}
	})
	t.Run("confirmed and unchanged", func(t *testing.T) {
		f := cacheFixture(t)
		bun := filepath.Join(f.Home, ".bun/install/cache")
		if _, err := guard.PinPath(bun); err != nil {
			t.Fatal(err)
		}
		code, out, errb := overrideRm(t, bun)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out, errb)
		}
		if _, err := os.Stat(bun); !os.IsNotExist(err) {
			t.Fatal("the confirmed override did not move it")
		}
	})
}
