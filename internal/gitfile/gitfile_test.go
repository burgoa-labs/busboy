package gitfile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writePointer(t *testing.T, dir, content string) {
	t.Helper()
	mkdir(t, dir)
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Only "gitdir: " exactly, then one path, is a gitfile; everything else is
// malformed (and Resolve keeps the folder, never calls it missing).
func TestParsePointer(t *testing.T) {
	good := map[string]string{
		"gitdir: /a/b\n":   "/a/b",
		"gitdir: /a/b\r\n": "/a/b",
		"gitdir: /a/b":     "/a/b",
		"gitdir: rel/x\n":  "rel/x",
		"gitdir: /a b/c\n": "/a b/c",
	}
	for in, want := range good {
		if got, err := ParsePointer([]byte(in)); err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"gitdir:/a/b\n", "gitdir:  /a/b\n", "gitdir:\t/a/b\n", "GITDIR: /a/b\n", "Gitdir: /a/b\n",
		" gitdir: /a/b\n", "gitdir: \n", "gitdir: ", "gitdir:", "", "not a pointer\n",
		"gitdir: /a/b\nextra\n", "gitdir: /a/b \n", "gitdir: /a/\x00b\n", "\xef\xbb\xbfgitdir: /a/b\n",
	} {
		if got, err := ParsePointer([]byte(in)); err != ErrMalformed {
			t.Errorf("%q: got %q %v, want ErrMalformed", in, got, err)
		}
	}
}

// git itself refuses the malformed prefixes, even when the folder they name
// is a real git dir: they are not "pointers to a missing folder".
func TestMalformedPrefixesMatchGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := tempRoot(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	repo := filepath.Join(root, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	real := filepath.Join(repo, ".git")
	for i, content := range []string{"gitdir:" + real + "\n", "gitdir:  " + real + "\n", "GITDIR: " + real + "\n"} {
		dir := filepath.Join(root, "wt", string(rune('a'+i)))
		writePointer(t, dir, content)
		cmd := exec.Command("git", "rev-parse", "--git-dir")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CEILING_DIRECTORIES="+root)
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Errorf("%q: git accepted it (%s); the parser must match git", content, strings.TrimSpace(string(out)))
		}
		if _, missing, err := Resolve(dir); err == nil || missing {
			t.Errorf("%q: Resolve = missing %v err %v, want a kept error", content, missing, err)
		}
	}
	dir := filepath.Join(root, "wt", "ok")
	writePointer(t, dir, "gitdir: "+real+"\n")
	if admin, missing, err := Resolve(dir); err != nil || missing || admin != real {
		t.Errorf("well-formed: %q %v %v", admin, missing, err)
	}
}

// "link/.." means the link target's parent, as the kernel resolves it, not
// the folder filepath.Clean would make of the text.
func TestSymlinkThenDotDot(t *testing.T) {
	root := tempRoot(t)
	mkdir(t, filepath.Join(root, "a", "b"))
	mkdir(t, filepath.Join(root, "a", "admin")) // the real git dir
	if err := os.Symlink(filepath.Join(root, "a", "b"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	// Absolute: root/link/../admin is root/a/admin (Clean would say root/admin, which doesn't exist).
	wt := filepath.Join(root, "wt")
	writePointer(t, wt, "gitdir: "+root+"/link/../admin\n")
	admin, missing, err := Resolve(wt)
	if err != nil || missing || admin != filepath.Join(root, "a", "admin") {
		t.Errorf("absolute: %q %v %v", admin, missing, err)
	}
	// Relative to the worktree folder: ../link/../admin, likewise.
	writePointer(t, wt, "gitdir: ../link/../admin\n")
	admin, missing, err = Resolve(wt)
	if err != nil || missing || admin != filepath.Join(root, "a", "admin") {
		t.Errorf("relative: %q %v %v", admin, missing, err)
	}
	// The other way round: root/admin exists (Clean's answer) but the
	// kernel's folder, root/a/gone, does not: confirmed missing.
	mkdir(t, filepath.Join(root, "gone"))
	writePointer(t, wt, "gitdir: "+root+"/link/../gone\n")
	if _, missing, err = Resolve(wt); err != nil || !missing {
		t.Errorf("kernel-missing target: missing %v err %v", missing, err)
	}
}

// Only a well-formed pointer whose last component is confirmed absent, under
// existing folders, is missing. Dangling symlinks, a file on the way, a
// permission error or ".." at the end keep the folder.
func TestMissingOnlyWhenConfirmed(t *testing.T) {
	root := tempRoot(t)
	mkdir(t, filepath.Join(root, "parent"))
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "dangle")); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	check := func(target string, wantMissing bool) {
		t.Helper()
		writePointer(t, wt, "gitdir: "+target+"\n")
		_, missing, err := Resolve(wt)
		if wantMissing && (!missing || err != nil) {
			t.Errorf("%s: want missing, got missing %v err %v", target, missing, err)
		}
		if !wantMissing && (missing || err == nil) {
			t.Errorf("%s: want a kept error, got missing %v err %v", target, missing, err)
		}
	}
	check(filepath.Join(root, "parent", "admin"), true)
	check(filepath.Join(root, "dangle"), false)             // the target itself dangles
	check(filepath.Join(root, "dangle", "admin"), false)    // a dangling symlink on the way
	check(filepath.Join(root, "no-parent", "admin"), false) // a parent is missing too
	check(filepath.Join(root, "file", "admin"), false)      // ENOTDIR on a parent
	check(filepath.Join(root, "file"), false)               // not a folder
	check(root+"/parent/admin/..", false)                   // ".." last: nothing to confirm
	check(root+"/no-parent/..", false)                      // ".." last through a missing folder
	if os.Geteuid() != 0 {
		locked := filepath.Join(root, "locked")
		mkdir(t, filepath.Join(locked, "inner"))
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		check(filepath.Join(locked, "inner", "admin"), false) // permission error
		check(filepath.Join(locked, "admin"), false)
	}
}

// A symlinked .git is unconfirmed metadata regardless of its target.
func TestPointerThroughSymlink(t *testing.T) {
	root := tempRoot(t)
	mkdir(t, filepath.Join(root, "admin"))
	if err := os.WriteFile(filepath.Join(root, "ptr"), []byte("gitdir: "+filepath.Join(root, "admin")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	mkdir(t, wt)
	if err := os.Symlink(filepath.Join(root, "ptr"), filepath.Join(wt, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, missing, err := Resolve(wt); err == nil || missing {
		t.Errorf("symlink to a pointer: missing %v err %v", missing, err)
	}
	for name, to := range map[string]string{"todir": filepath.Join(root, "admin"), "dangling": filepath.Join(root, "nowhere")} {
		d := filepath.Join(root, name)
		mkdir(t, d)
		if err := os.Symlink(to, filepath.Join(d, ".git")); err != nil {
			t.Fatal(err)
		}
		if _, missing, err := Resolve(d); err == nil || missing {
			t.Errorf("%s: missing %v err %v", name, missing, err)
		}
	}
}
