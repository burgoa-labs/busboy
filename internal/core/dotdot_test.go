package core

import (
	"os"
	"path/filepath"
	"testing"
)

// ~ expansion keeps "..", so it applies after symlinks, and Canonical
// resolves it the way the system does; a path that can't be followed errors.
func TestTildeDotDotResolvesLikeAbsolute(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	for _, d := range []string{"notes/real/sub", "notes/real/other", "notes/other"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "notes/real/sub"), filepath.Join(home, "notes/link")); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "notes/real/other")
	if got := Canonical("~/notes/link/../other"); got != want {
		t.Fatalf("tilde: got %s want %s", got, want)
	}
	if got := Canonical(home + "/notes/link/../other"); got != want {
		t.Fatalf("absolute: got %s want %s", got, want)
	}
	if got := ExpandHome("~/a/../b"); got != home+"/a/../b" {
		t.Fatalf("ExpandHome collapsed ..: %s", got)
	}
	if got := ExpandHome("~/a/b"); got != filepath.Join(home, "a/b") {
		t.Fatalf("ExpandHome plain: %s", got)
	}
	if _, err := ResolveDots(home + "/notes/missing/../other"); err == nil {
		t.Fatal("a missing folder before .. must be an error")
	}
}

// ~ keeps ".", ".." and a trailing slash, so ~/x/link/. is the
// folder the link points to, like $HOME/x/link/. written in full.
func TestTildeKeepsDotsAndTrailingSlash(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	for _, c := range []struct{ in, want string }{
		{"~/x/link/.", home + "/x/link/."},
		{"~/x/link/./", home + "/x/link/./"},
		{"~/x/link/", home + "/x/link/"},
		{"~/x/./link", home + "/x/./link"},
		{"~/x//y", home + "/x/y"},
		{"~", home},
		{"~/", home},
	} {
		if got := ExpandHome(c.in); got != c.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// CanonicalStrict refuses a path that can't be followed instead of
// cleaning it lexically, and Canonical never returns the lexical guess.
func TestCanonicalStrictNeverGuesses(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "notes/other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "notes/file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"~/notes/nope/../other", "~/notes/file/../other", "~/notes/file/sub"} {
		if c, err := CanonicalStrict(p); err == nil {
			t.Errorf("CanonicalStrict(%q) = %q, want an error", p, c)
		}
		if c := Canonical(p); c == filepath.Join(home, "notes/other") {
			t.Errorf("Canonical(%q) guessed the lexical %q", p, c)
		}
	}
	// A missing last part is fine (a pin may name a folder that is gone).
	if c, err := CanonicalStrict("~/notes/gone/deeper"); err != nil || c != filepath.Join(home, "notes/gone/deeper") {
		t.Errorf("missing tail: %q %v", c, err)
	}
}
