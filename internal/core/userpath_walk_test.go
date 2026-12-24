package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A folder busboy may not search, before a "..", can't be followed: the
// system would refuse the lookup of ".." in it, so the checker refuses the
// path for every mode and for output paths.
func TestResolveUserPathUnsearchableBeforeDotDot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches any folder")
	}
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	n := filepath.Join(home, "notes")
	os.MkdirAll(filepath.Join(n, "blocked", "in"), 0o755)
	os.WriteFile(filepath.Join(n, "report.html"), []byte("ORIGINAL"), 0o644)
	os.Chmod(filepath.Join(n, "blocked"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(n, "blocked"), 0o755) })

	for _, a := range []string{"~/notes/blocked/../report.html", "~/notes/blocked/in/../../report.html", "~/notes/blocked/./x", "~/notes/blocked/."} {
		for _, m := range []PathMode{{}, {MissingParents: true}, {KeepLink: true, MissingParents: true, TrueCase: true}, {MustExist: true}, {MissingDir: true}} {
			if u, err := ResolveUserPath(a, m); err == nil {
				t.Errorf("%q %+v resolved to %q; want refused", a, m, u.Path)
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Errorf("%q %+v: %v; want permission denied", a, m, err)
			}
		}
		if p, err := ResolveOutputPath(a); err == nil {
			t.Errorf("output %q = %q; want refused", a, p)
		}
	}
	if _, err := ResolveDots(n + "/blocked/../report.html"); err == nil {
		t.Error("ResolveDots followed .. out of a folder it can't search")
	}
	// The folder itself, named without "..", is still a path to act on.
	if u, err := ResolveUserPath("~/notes/blocked", PathMode{KeepLink: true}); err != nil || u.Path != n+"/blocked" || !u.IsDir {
		t.Errorf("naming the folder itself: %+v %v", u, err)
	}
	if u, err := ResolveUserPath("~/notes/blocked/", PathMode{}); err != nil || u.Path != n+"/blocked" {
		t.Errorf("naming the folder itself with /: %+v %v", u, err)
	}
	if b, _ := os.ReadFile(filepath.Join(n, "report.html")); string(b) != "ORIGINAL" {
		t.Error("report.html changed")
	}
}

// The walker follows links itself: a symlink before ".." is replaced by its
// real target first; a loop, a dangling link on the way and a relative link
// target are handled like the system handles them; an output path through
// any user symlink is refused.
func TestResolveUserPathWalksLinks(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	n := filepath.Join(home, "notes")
	os.MkdirAll(filepath.Join(n, "a", "b", "c"), 0o755)
	os.MkdirAll(filepath.Join(n, "x"), 0o755)
	os.Symlink("a/b/c", filepath.Join(n, "rel"))   // relative target
	os.Symlink("../a/b", filepath.Join(n, "x/up")) // target with ..
	os.Symlink("loop2", filepath.Join(n, "loop1"))
	os.Symlink("loop1", filepath.Join(n, "loop2"))
	os.Symlink("rel", filepath.Join(n, "chain")) // link to a link
	os.WriteFile(filepath.Join(n, "a", "f.txt"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(n, "a", "f.txt"), filepath.Join(n, "flink"))

	cases := []struct{ arg, want string }{
		{"~/notes/rel/..", n + "/a/b"},
		{"~/notes/rel/../..", n + "/a"},
		{"~/notes/x/up/c", n + "/a/b/c"},
		{"~/notes/x/up/../f.txt", n + "/a/f.txt"},
		{"~/notes/chain/../../f.txt", n + "/a/f.txt"},
		{"~/notes//a/./b/", n + "/a/b"},
		{"~/notes/flink", n + "/a/f.txt"},
	}
	for _, c := range cases {
		u, err := ResolveUserPath(c.arg, PathMode{})
		if err != nil || u.Path != c.want {
			t.Errorf("%q = %q %v; want %q", c.arg, u.Path, err, c.want)
		}
	}
	for _, a := range []string{"~/notes/loop1/x", "~/notes/loop1/../a", "~/notes/loop1/", "~/notes/flink/../a", "~/notes/flink/"} {
		if u, err := ResolveUserPath(a, PathMode{MissingParents: true}); err == nil {
			t.Errorf("%q resolved to %q; want refused", a, u.Path)
		}
	}
	// A final link kept as the link, and its folder followed.
	if u, err := ResolveUserPath("~/notes/rel", PathMode{KeepLink: true}); err != nil || u.Path != n+"/rel" || !u.IsLink {
		t.Errorf("KeepLink: %+v %v", u, err)
	}
	for _, a := range []string{"~/notes/rel/../out.html", "~/notes/rel/out.html", "~/notes/x/up/../new/out.html"} {
		if p, err := ResolveOutputPath(a); err == nil || !errors.Is(err, ErrThroughSymlink) {
			t.Errorf("output %q = %q %v; want refused as a symlink on the way", a, p, err)
		}
	}
	// A final symlink is handed to the publisher as the link, which refuses it.
	if p, err := ResolveOutputPath("~/notes/flink"); err != nil || p != n+"/flink" {
		t.Errorf("output final link: %q %v", p, err)
	}
	if err := PublishFile(n+"/flink", []byte("y"), 0o644, true); err == nil {
		t.Error("PublishFile wrote through a final symlink")
	}
	if p, err := ResolveOutputPath("~/notes/a/b/../new/out.html"); err != nil || p != n+"/a/new/out.html" {
		t.Errorf("output with a real .. and a new folder: %q %v", p, err)
	}
	// Restore names a held folder that is not on disk with / or /.
	for _, a := range []string{"~/notes/held/", "~/notes/held/.", "~/notes/held/./"} {
		if u, err := ResolveUserPath(a, PathMode{MissingParents: true, MissingDir: true}); err != nil || u.Path != n+"/held" || u.Exists {
			t.Errorf("MissingDir %q: %+v %v", a, u, err)
		}
	}
	if _, err := ResolveUserPath("~/notes/held/..", PathMode{MissingParents: true, MissingDir: true}); err == nil {
		t.Error("held/.. resolved through a missing folder")
	}
}
