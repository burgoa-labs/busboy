package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The one strict path checker: a folder form must reach a real
// folder, a ".." needs every part before it, a dangling link on the way is
// never guessed through, and output paths are checked before any write.
func TestResolveUserPathStrict(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	mk := func(rel string) {
		if err := os.MkdirAll(filepath.Join(home, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk("notes/dir")
	mk("notes/real/sub")
	if err := os.WriteFile(filepath.Join(home, "notes/report.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Symlink(filepath.Join(home, "notes/gone"), filepath.Join(home, "notes/dangling"))
	os.Symlink(filepath.Join(home, "notes/dir"), filepath.Join(home, "notes/link"))
	os.Symlink(filepath.Join(home, "notes/real/sub"), filepath.Join(home, "notes/link2"))
	n := filepath.Join(home, "notes")

	bad := []string{
		"~/notes/report.txt/.", "~/notes/report.txt/", "~/notes/report.txt/./",
		"~/notes/dangling/", "~/notes/dangling/.", "~/notes/missing/", "~/notes/missing/.",
		"~/notes/missing/../report.txt", "~/notes/report.txt/../dir", "~/notes/dangling/../dir",
		"~/notes/dangling/x", "~/notes/dangling/./x",
	}
	for _, m := range []PathMode{{}, {MissingParents: true}, {KeepLink: true, MissingParents: true}} {
		for _, a := range bad {
			if u, err := ResolveUserPath(a, m); err == nil {
				t.Errorf("%+v %q resolved to %q; want an error", m, a, u.Path)
			}
		}
	}
	var ue *UserPathError
	if _, err := ResolveUserPath("~/notes/report.txt/.", PathMode{}); !errors.As(err, &ue) || !errors.Is(err, ErrNotAFolder) {
		t.Errorf("a file with /. : %v", err)
	}
	good := []struct {
		arg  string
		m    PathMode
		want string
		link bool
	}{
		{"~/notes/link/", PathMode{KeepLink: true}, n + "/dir", false},
		{"~/notes/link/.", PathMode{KeepLink: true}, n + "/dir", false},
		{"~/notes/link", PathMode{KeepLink: true}, n + "/link", true},
		{"~/notes/link", PathMode{}, n + "/dir", false},
		{"~/notes/link2/../sub", PathMode{}, n + "/real/sub", false},
		{"~/notes/dangling", PathMode{KeepLink: true}, n + "/dangling", true},
		{"~/notes/future/x", PathMode{MissingParents: true}, n + "/future/x", false},
		{"~/notes/dir/new", PathMode{}, n + "/dir/new", false},
	}
	for _, g := range good {
		u, err := ResolveUserPath(g.arg, g.m)
		if err != nil || u.Path != g.want || u.IsLink != g.link {
			t.Errorf("%q %+v = %+v, %v; want %s link=%v", g.arg, g.m, u, err, g.want, g.link)
		}
	}
	if _, err := ResolveUserPath("~/notes/future/x", PathMode{}); err == nil {
		t.Error("a missing folder on the way needs MissingParents")
	}
	if _, err := ResolveUserPath("~/notes/dir/nope", PathMode{MustExist: true}); err == nil {
		t.Error("MustExist accepted a missing path")
	}
	// MissingDir: a folder form for something not there now (restore).
	if u, err := ResolveUserPath("~/notes/held/", PathMode{MissingDir: true}); err != nil || !u.DirForm || u.Exists || u.Path != n+"/held" {
		t.Errorf("MissingDir: %+v %v", u, err)
	}
	if _, err := ResolveUserPath("~/notes/report.txt/", PathMode{MissingDir: true}); err == nil {
		t.Error("MissingDir accepted a file with a trailing slash")
	}

	for _, a := range []string{"~/notes/missing/../report.html", "~/notes/report.txt/", "~/notes/x/.", "~/notes/x/..", "~/notes/report.txt/../x.html"} {
		if p, err := ResolveOutputPath(a); err == nil {
			t.Errorf("output %q = %q; want an error", a, p)
		}
	}
	// A symlink before ".." is still a symlink on the way: an output file is
	// never written through one, even once ".." resolves it away.
	if p, err := ResolveOutputPath("~/notes/link2/../out.html"); err == nil || !errors.Is(err, ErrThroughSymlink) {
		t.Errorf("output through a symlink before ..: %q %v; want refused", p, err)
	}
	if p, err := ResolveOutputPath("~/notes/real/sub/../out.html"); err != nil || p != n+"/real/out.html" {
		t.Errorf("output through a real ..: %q %v", p, err)
	}
	if p, err := ResolveOutputPath("~/notes/new/dir/out.html"); err != nil || p != n+"/new/dir/out.html" {
		t.Errorf("output with folders to make: %q %v", p, err)
	}
	if err := PublishFile(n+"/missing/../report.txt", []byte("y"), 0o644, true); err == nil {
		t.Error("PublishFile cleaned a .. lexically")
	}
	if b, _ := os.ReadFile(n + "/report.txt"); string(b) != "x" {
		t.Error("the file was replaced")
	}
}
