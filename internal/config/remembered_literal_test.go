package config

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// An exact remembered path is literal: [1], *, ? and {} in a name
// match only that name. The name choice keeps NAME literal too, and older
// entries saved without match keep working.
func TestRememberedNamesAreLiteral(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	mk := func(rel string) string {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct{ literal, lookalike string }{
		{"notes/report[1].txt", "notes/report1.txt"},
		{"notes/a*b.txt", "notes/aXb.txt"},
		{"notes/q?.txt", "notes/qz.txt"},
		{"notes/{x,y}.txt", "notes/x.txt"},
	} {
		lit, _ := mk(c.literal), mk(c.lookalike)
		for _, r := range []Remembered{{Path: lit, Match: MatchExact}, {Path: lit}} {
			got := r.Paths()
			if len(got) != 1 || got[0] != lit {
				t.Fatalf("%+v: got %v, want only %s", r, got, lit)
			}
		}
	}
	// The name choice: PARENT/*/NAME with NAME literal.
	a := mk("code/a/report[1].txt")
	mk("code/b/report1.txt")
	c := mk("code/c/report[1].txt")
	for _, r := range []Remembered{{Path: filepath.Join(home, "code/*/report[1].txt"), Match: MatchName}, {Path: "~/code/*/report[1].txt"}} {
		got := r.Paths()
		sort.Strings(got)
		if len(got) != 2 || got[0] != a || got[1] != c {
			t.Fatalf("%+v: got %v", r, got)
		}
	}
	// Saving writes match, and a bracketed name parses back (no glob check).
	if err := os.MkdirAll(filepath.Join(home, ".busboy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := AddRemembered([]Remembered{{Path: filepath.Join(home, "notes/report[1"), Match: MatchExact}}, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRemembered()
	if err != nil || len(got) != 1 || got[0].Match != MatchExact {
		t.Fatalf("load: %+v %v", got, err)
	}
	// Same entry again: already remembered.
	added, already, err := AddRemembered([]Remembered{{Path: filepath.Join(home, "notes/report[1"), Match: MatchExact}}, "test", time.Now())
	if err != nil || len(added) != 0 || len(already) != 1 {
		t.Fatalf("again: %v %v %v", added, already, err)
	}
}
