package main

// Real-process tests for partial scans: a folder busboy cannot read
// anywhere in the scan makes it partial, and nothing moves.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unreadable makes rel (under home) a folder no one can list, undone when
// the test ends so the temp folder can be removed.
func (w *procWorld) unreadable(rel string) string {
	w.t.Helper()
	if os.Geteuid() == 0 {
		w.t.Skip("root can read a chmod 000 folder")
	}
	p := filepath.Join(w.Home, rel)
	if err := os.MkdirAll(filepath.Join(p, "inside"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(p, 0); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	return p
}

type procScan struct {
	OK         bool     `json:"ok"`
	Incomplete bool     `json:"incomplete"`
	Error      string   `json:"error"`
	Warnings   []string `json:"warnings"`
}

func mentions(ws []string, s string) bool {
	for _, w := range ws {
		if strings.Contains(w, s) {
			return true
		}
	}
	return false
}

// An unreadable folder under a worktree root (a descendant, not the
// root) and one a category glob must list make every scan-backed command
// partial: exit 1, incomplete with the folder named, and no move.
func TestProcUnreadableDescendantMakesScansPartial(t *testing.T) {
	for _, tc := range []struct{ name, rel string }{
		{"worktree root descendant", "code/app-worktrees/locked"},
		{"category glob parent", "Library/Caches"},
		{"named-folder walk", "code/proj/locked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newProcWorld(t)
			bun, yarn := w.twoCaches()
			if tc.name == "named-folder walk" {
				w.write("code/proj/node_modules/x/index.js", "x")
			}
			bad := w.unreadable(tc.rel)

			code, out, _ := w.bb("scan", "--json")
			var s procScan
			if err := json.Unmarshal([]byte(out), &s); err != nil || code != 1 || s.OK || !s.Incomplete || s.Error == "" || !mentions(s.Warnings, bad) {
				t.Fatalf("scan: %d %v %s", code, err, out)
			}
			if code, out, errb := w.bb("now", "--json"); code != 1 || !strings.Contains(out, `"incomplete": true`) {
				t.Fatalf("now: %d %s %s", code, out, errb)
			}
			if code, r, out := w.review(); code != 1 || r.OK || r.Review != "" {
				t.Fatalf("review: %d %s", code, out)
			} else {
				for _, it := range r.Items {
					if it.N != 0 {
						t.Fatalf("partial review numbered a row: %s", out)
					}
				}
			}
			if code, out, errb := w.bb("clean", "--yes", "--json"); code != 1 || !pexists(bun) || !pexists(yarn) {
				t.Fatalf("clean from a partial scan: %d %s %s", code, out, errb)
			}
			if code, out, errb := w.bb("quick", "--yes"); code != 1 || !pexists(bun) || !pexists(yarn) {
				t.Fatalf("quick from a partial scan: %d %s %s", code, out, errb)
			}
			if code, out, errb := w.bb("rm", yarn, "--yes", "--json"); code != 1 || !pexists(yarn) {
				t.Fatalf("rm from a partial scan: %d %s %s", code, out, errb)
			}
			code, out, _ = w.bb("start", "--json", "--project", filepath.Join(w.Home, "code"))
			var st procScan
			if err := json.Unmarshal([]byte(out), &st); err != nil || code != 1 || st.OK || !st.Incomplete {
				t.Fatalf("start: %d %v %s", code, err, out)
			}
			if _, err := os.Stat(filepath.Join(w.Home, ".busboy", "sessions")); err == nil {
				if ents, _ := os.ReadDir(filepath.Join(w.Home, ".busboy", "sessions")); len(ents) > 0 {
					t.Fatalf("start saved a partial baseline: %v", ents)
				}
			}
		})
	}
}

// A folder below the map's root that can't be read makes
// map (JSON and text) and tree partial with exit 1.
func TestProcMapUnreadableDescendantIsPartial(t *testing.T) {
	w := newProcWorld(t)
	w.write("code/data/a.bin", strings.Repeat("a", 5000))
	w.unreadable("code/data/locked")
	root := filepath.Join(w.Home, "code")
	code, out, _ := w.bb("map", "--json", "--no-scan", root)
	var m struct {
		OK         bool   `json:"ok"`
		Error      string `json:"error"`
		Unreadable int    `json:"unreadable_dirs"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 1 || m.OK || m.Error == "" || m.Unreadable != 1 {
		t.Fatalf("map --json: %d %v %.400s", code, err, out)
	}
	if code, _, errb := w.bb("map", "--no-scan", "--no-open", root); code != 1 || !strings.Contains(errb, "could not be read") {
		t.Fatalf("map text: %d %s", code, errb)
	}
	if code, _, errb := w.bb("tree", root); code != 1 || !strings.Contains(errb, "could not be read") {
		t.Fatalf("tree: %d %s", code, errb)
	}
}

// map --no-scan still loads the config: a broken one, named or the
// user's own, is an error (exit 2) naming the file.
func TestProcMapNoScanReportsConfigErrors(t *testing.T) {
	w := newProcWorld(t)
	bad := w.write("bad.yaml", "version: 1\nnot_a_key: true\n")
	root := filepath.Join(w.Home, "code")
	if code, out, errb := w.bb("map", "--no-scan", "--json", "--config", bad, root); code != 2 || !strings.Contains(out+errb, "bad.yaml") {
		t.Fatalf("map --no-scan --config bad: %d %s %s", code, out, errb)
	}
	w.write(".busboy/config.yaml", "version: 1\n---\nversion: 1\n")
	if code, out, errb := w.bb("map", "--no-scan", "--no-open", root); code != 2 || !strings.Contains(out+errb, "config.yaml") {
		t.Fatalf("map --no-scan with a broken user config: %d %s %s", code, out, errb)
	}
}
