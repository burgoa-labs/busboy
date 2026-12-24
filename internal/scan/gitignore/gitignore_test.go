package gitignore

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	t    *testing.T
	root string // canonical temp root
	home string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, home: filepath.Join(root, "home")}
	if err := os.MkdirAll(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", f.home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	f.write(root, "gitconfig", "[init]\n\tdefaultBranch = main\n[user]\n\tname = F\n\temail = f@example.invalid\n")
	return f
}

func (f *fixture) write(dir, rel, content string) {
	f.t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// gitSays is the reference answer: git check-ignore -q, run as bb scan runs it.
func (f *fixture) gitSays(repo, path string) State {
	cmd := exec.Command("git", "check-ignore", "-q", "--", path)
	cmd.Dir = repo
	err := cmd.Run()
	if err == nil {
		return Ignored
	}
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
		return NotIgnored
	}
	return Unknown
}

// compareAll checks every path below repo (but .git) against git.
func (f *fixture) compareAll(repo string, c *Checker) int {
	f.t.Helper()
	var paths []string
	_ = filepath.WalkDir(repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == repo {
			return nil
		}
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		paths = append(paths, p)
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		want := f.gitSays(repo, p)
		got, err := c.Check(context.Background(), repo, p)
		if got != want {
			f.t.Errorf("%s: git says %v, offline says %v (%v)", strings.TrimPrefix(p, repo+"/"), want, got, err)
		}
	}
	return len(paths)
}

// The offline decision matches git check-ignore on every path of a
// tree that uses every gitignore feature: negation, folder-only, anchored
// and leading-slash patterns, **, classes, escapes, trailing spaces, nested
// .gitignore files, an ignored parent folder that a negation can't reopen,
// info/exclude, core.excludesFile, tracked files in ignored folders and
// core.ignoreCase both ways.
func TestMatchesGitCheckIgnore(t *testing.T) {
	for _, fold := range []string{"true", "false"} {
		t.Run("ignorecase="+fold, func(t *testing.T) {
			f := newFixture(t)
			f.write(f.root, "gitconfig", "[core]\n\texcludesFile = ~/global-ignore\n")
			f.write(f.home, "global-ignore", "*.tmp\n!keep.tmp\nglobal-only/\n")
			repo := filepath.Join(f.root, "repo")
			f.git(f.root, "init", "-q", repo)
			f.git(repo, "config", "core.ignoreCase", fold)
			f.write(repo, ".gitignore", strings.Join([]string{
				"# comment", "build/", "*.log", "!keep.log", "/rooted", "docs/**/gen", "**/cache", "vendor/**",
				"out*/", `\#hash`, `trail\ `, "spaces   ", "[Bb]in/", "dir/sub", "abc?", "x[!0-9]", "*.o", "!important.o",
				"Mixed", "deep/", "!deep/keep.txt", "[[:digit:]]*.num", "a/**/z", "!/rootneg", "lvl/*", "!lvl/keep/", `\!bang`, "**/tw/**/", "*.Up", "", "\r",
			}, "\n")+"\n")
			f.write(repo, "info.txt", "x")
			f.write(repo, ".git/info/exclude", "*.excl\nexcl-dir/\n")
			files := []string{
				"build/a.o", "src/build/b", "src/build.txt", "x.log", "keep.log", "sub/keep.log", "rooted", "sub/rooted",
				"docs/gen", "docs/a/gen/f", "docs/a/b/gen/g", "cache/c", "src/cache/c", "vendor/v/x", "vendor.txt",
				"out1/x", "outfile", "#hash", "trail ", "spaces", "bin/b", "s3/Bin/b", "s4/BIN/b", "dir/sub/x", "q/dir/sub/x",
				"abcd", "abc", "xa", "x1", "m.o", "important.o", "mixed", "s5/MIXED/f", "deep/keep.txt", "deep/x",
				"7.num", "n7.num", "a/z", "a/b/c/z", "rootneg", "f.tmp", "keep.tmp", "global-only/g", "e.excl",
				"excl-dir/e", "sub/.gitignore", "sub/s.dat", "sub/inner/s.dat", "sub/inner/t.log", "tracked/build/t.o",
				"lvl/a", "lvl/keep/k", "lvl/b/c", "!bang", "tw/x/y/f", "q/tw/f", "case.up", "case.UP",
			}
			for _, p := range files {
				f.write(repo, p, "x")
			}
			f.write(repo, "sub/.gitignore", "*.dat\n!inner/s.dat\n/anch\n!*.log\n")
			f.write(repo, "sub/anch", "x")
			f.write(repo, "sub/inner/anch", "x")
			f.git(repo, "add", ".gitignore", "info.txt")
			f.git(repo, "add", "-f", "tracked/build/t.o")
			f.git(repo, "commit", "-q", "-m", "init")
			c := New()
			if n := f.compareAll(repo, c); n < 60 {
				t.Fatalf("only %d paths compared", n)
			}
		})
	}
}

// Every index version busboy reads (2, 3 with extended flags, 4 with
// prefix-compressed names) and a linked worktree's own index and the common
// info/exclude.
func TestIndexVersionsAndWorktrees(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", repo)
	f.write(repo, ".gitignore", "build/\n*.o\n")
	f.write(repo, ".git/info/exclude", "*.excl\n")
	for _, p := range []string{"build/a/one.o", "build/a/two.o", "build/b/three", "src/x.o", "src/y.c", "z.excl", "ita/build/q"} {
		f.write(repo, p, "x")
	}
	f.git(repo, "add", ".gitignore", "src/y.c")
	f.git(repo, "add", "-f", "build/a/one.o")
	f.git(repo, "commit", "-q", "-m", "init")
	f.git(repo, "add", "-N", "-f", "build/b/three") // intent-to-add: an extended (v3) entry
	for _, v := range []string{"2", "3", "4"} {
		if v != "3" {
			f.git(repo, "update-index", "--index-version", v)
		}
		f.compareAll(repo, New())
	}
	wt := filepath.Join(f.root, "wt")
	f.git(repo, "worktree", "add", "-q", wt)
	f.write(wt, "build/new.o", "x")
	f.write(wt, "w.excl", "x")
	f.compareAll(wt, New())
}

// What can't be read or evaluated offline is Unknown, never a guess.
func TestUnknownWhenUnsure(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", repo)
	f.write(repo, ".gitignore", "build/\n")
	f.write(repo, "build/x", "x")
	f.write(repo, "sub/build/x", "x")
	build := filepath.Join(repo, "build")
	if s, err := New().Check(context.Background(), repo, build); s != Ignored {
		t.Fatalf("baseline: %v %v", s, err)
	}
	unknown := func(name string, path string) {
		t.Helper()
		if s, err := New().Check(context.Background(), repo, path); s != Unknown || err == nil {
			t.Errorf("%s: got %v %v", name, s, err)
		}
	}

	// A conditional include that may set core.excludesFile.
	f.write(f.root, "gitconfig", "[includeIf \"gitdir:~/work/\"]\n\tpath = work.inc\n")
	f.write(f.root, "work.inc", "[core]\n\texcludesFile = /elsewhere\n")
	unknown("includeIf", build)
	// ... but not when the repo config sets it for certain.
	f.git(repo, "config", "core.excludesFile", "/no-such-file")
	if s, _ := New().Check(context.Background(), repo, build); s != Ignored {
		t.Errorf("repo config should override the unsure include: %v", s)
	}
	f.git(repo, "config", "--unset", "core.excludesFile")
	// A plain include is followed.
	f.write(f.root, "gitconfig", "[include]\n\tpath = plain.inc\n")
	f.write(f.root, "plain.inc", "[core]\n\texcludesFile = ~/plain-ignore\n")
	f.write(f.home, "plain-ignore", "x\n")
	if s, _ := New().Check(context.Background(), repo, filepath.Join(build, "x")); s != Ignored {
		t.Errorf("plain include: %v", s)
	}
	f.write(f.root, "gitconfig", "[broken\n")
	unknown("unparseable global config", build)
	f.write(f.root, "gitconfig", "")

	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	unknown("GIT_DIR", build)
	os.Unsetenv("GIT_DIR")

	unknown("glob characters", filepath.Join(repo, "b*"))

	// A symlinked .gitignore (git doesn't follow one) and an unreadable one.
	if err := os.Symlink(filepath.Join(repo, ".gitignore"), filepath.Join(repo, "sub", ".gitignore")); err != nil {
		t.Fatal(err)
	}
	unknown("symlinked .gitignore", filepath.Join(repo, "sub", "build"))
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(repo, ".gitignore"), 0); err != nil {
			t.Fatal(err)
		}
		unknown("unreadable .gitignore", build)
		_ = os.Chmod(filepath.Join(repo, ".gitignore"), 0o644)
	}

	// A split index keeps entries in another file.
	f.git(repo, "add", ".gitignore")
	f.git(repo, "update-index", "--split-index")
	unknown("split index", build)
	f.git(repo, "update-index", "--no-split-index")
	if s, err := New().Check(context.Background(), repo, build); s != Ignored {
		t.Errorf("after split index off: %v %v", s, err)
	}

	// Not a repository git would use.
	bogus := filepath.Join(f.root, "bogus")
	f.write(bogus, ".git/HEAD", "ref: refs/heads/main\n")
	f.write(bogus, "build/x", "x")
	if s, err := New().Check(context.Background(), bogus, filepath.Join(bogus, "build")); s != Unknown || err == nil {
		t.Errorf("bogus repo: %v %v", s, err)
	}
}

// Glob cases for pathname mode, byte classes, escaping and case folding.
func TestWildmatch(t *testing.T) {
	for _, c := range []struct {
		pat, text  string
		path, want bool
	}{
		{"foo", "foo", true, true}, {"bar", "foo", true, false}, {"???", "foo", true, true}, {"*f", "foo", true, false},
		{"*", "foo/bar", true, false}, {"*", "foo/bar", false, true}, {"**", "foo/bar", true, true},
		{"foo/**", "foo/bar/baz", true, true}, {"foo/**/baz", "foo/baz", true, true}, {"**/foo", "foo", true, true},
		{"**/foo", "x/y/foo", true, true}, {"foo*bar", "foo/bar", true, false}, {"foo**bar", "foo/x/bar", true, false},
		{"*/bar", "foo/bar", true, true}, {"[ab]", "a", true, true}, {"[!ab]", "a", true, false}, {"[^ab]", "c", true, true},
		{"[a-c]", "b", true, true}, {"[]]", "]", true, true}, {"[]-]", "-", true, true}, {"[[:digit:]]", "5", true, true},
		{"[[:alpha:]][[:digit:]]", "a5", true, true}, {"[[:bogus:]]", "a", true, false}, {"\\*", "*", true, true},
		{"\\*", "a", true, false}, {"[/]", "/", true, false}, {"a?b", "a/b", true, false}, {"a?b", "a/b", false, true},
		{"**/*.o", "x/y.o", true, true}, {"**/b/**", "a/b/c/d", true, true}, {"a/**/z", "a/z", true, true},
		{"[", "[", true, false}, {"abc", "ABC", true, false},
	} {
		if got := wildmatch(context.Background(), c.pat, c.text, c.path, false); got != c.want {
			t.Errorf("wildmatch(%q, %q, pathname=%v) = %v, want %v", c.pat, c.text, c.path, got, c.want)
		}
	}
	if !wildmatch(context.Background(), "abc", "ABC", true, true) || !wildmatch(context.Background(), "[A-Z]x", "qX", true, true) {
		t.Error("case folding")
	}
}

func TestParseConfig(t *testing.T) {
	src := "\xef\xbb\xbf# c\n[core]\n\tignoreCase\n\texcludesFile = \"~/a b\" ; comment\n[Section \"Sub.X\"] key = v1\\\n v2\n[a.B]\nk=  x  y  \n"
	es, ok := parseConfig(context.Background(), src)
	if !ok {
		t.Fatal("did not parse")
	}
	got := map[string]string{}
	for _, e := range es {
		got[e.key] = e.value
	}
	want := map[string]string{"core.ignorecase": "", "core.excludesfile": "~/a b", "section.Sub.X.key": "v1 v2", "a.b.k": "x  y"}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %q (%v), want %q", k, g, ok, v)
		}
	}
	for _, bad := range []string{"key = 1\n", "[core\n", "[core]\nk = \"open\n", "[core]\n=x\n", "[core]\nk = a\\q\n"} {
		if _, ok := parseConfig(context.Background(), bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
}

func TestInvalidRepositoryMetadata(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", repo)
	f.write(repo, ".gitignore", "build/\n")
	f.write(repo, "build/output", "output")
	path := filepath.Join(repo, "build")
	ctx := context.Background()
	check := func(want State) {
		t.Helper()
		if got, err := New().Check(ctx, repo, path); got != want || (err != nil) != (want == Unknown) {
			t.Fatalf("got %v (%v), want %v", got, err, want)
		}
	}
	check(Ignored)
	if got := f.gitSays(repo, path); got != Ignored {
		t.Fatalf("valid symbolic HEAD: git says %v", got)
	}
	f.git(repo, "add", ".gitignore")
	f.git(repo, "commit", "-qm", "initial")
	f.git(repo, "checkout", "--detach", "HEAD")
	check(Ignored)
	if got := f.gitSays(repo, path); got != Ignored {
		t.Fatalf("valid detached HEAD: git says %v", got)
	}
	for _, head := range []string{"invalid\n", "ref: refs/heads/a..b\n", "ref: ../outside\n", strings.Repeat("1", 41) + "\n"} {
		f.write(repo, ".git/HEAD", head)
		check(Unknown)
	}
	f.write(repo, ".git/HEAD", "invalid\n")
	if got := f.gitSays(repo, path); got != Unknown {
		t.Errorf("git accepted invalid HEAD: %v", got)
	}
	f.write(repo, ".git/HEAD", "ref: refs/heads/main\n")
	for _, dir := range []string{"objects", "refs"} {
		src := filepath.Join(repo, ".git", dir)
		other := filepath.Join(repo, ".git", dir+".bak")
		if err := os.Rename(src, other); err != nil {
			t.Fatal(err)
		}
		check(Unknown)
		if got := f.gitSays(repo, path); got != Unknown {
			t.Errorf("git accepted missing %s: %v", dir, got)
		}
		if err := os.Rename(other, src); err != nil {
			t.Fatal(err)
		}
	}
	f.git(repo, "config", "core.repositoryFormatVersion", "99")
	check(Unknown)
	if got := f.gitSays(repo, path); got != Unknown {
		t.Errorf("git accepted unsupported format: %v", got)
	}
}

func TestInvalidIndexMetadata(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", "--object-format=sha1", repo)
	f.write(repo, ".gitignore", "build/\n")
	f.write(repo, "build/output", "output")
	f.git(repo, "add", ".gitignore")
	path := filepath.Join(repo, "build")
	indexPath := filepath.Join(repo, ".git", "index")
	good, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	writeExtension := func(extension string) string {
		body := append(bytes.Clone(good[:len(good)-sha1.Size]), extension...)
		sum := sha1.Sum(body)
		return string(append(body, sum[:]...))
	}
	corrupt := bytes.Clone(good)
	corrupt[len(corrupt)-1] ^= 1
	for _, tc := range []struct {
		name, contents string
		want           State
		compare        bool
	}{
		{"valid", string(good), Ignored, true},
		{"checksum", string(corrupt), Unknown, false},
		{"optional extension", writeExtension("ZZZZ\x00\x00\x00\x00"), Ignored, true},
		{"mandatory extension", writeExtension("zzzz\x00\x00\x00\x00"), Unknown, true},
		{"partial extension header", writeExtension("ZZZZ\x00"), Unknown, false},
		{"partial extension body", writeExtension("ZZZZ\x00\x00\x00\x04abc"), Unknown, false},
		{"unsupported sparse marker", writeExtension("sdir\x00\x00\x00\x01x"), Unknown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.write(repo, ".git/index", tc.contents)
			got, err := New().Check(context.Background(), repo, path)
			if got != tc.want || (err != nil) != (tc.want == Unknown) {
				t.Errorf("got %v (%v), want %v", got, err, tc.want)
			}
			if tc.compare && f.gitSays(repo, path) != tc.want {
				t.Errorf("git and offline checker differ for %s", tc.name)
			}
		})
	}
}

func TestSparseIndexFromGit(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", repo)
	f.write(repo, ".gitignore", "build/\n")
	f.write(repo, "visible/source", "visible")
	f.write(repo, "outside/source", "tracked in a collapsed directory")
	f.write(repo, "hidden/.gitignore", "cache/\n")
	f.git(repo, "add", "-A")
	f.git(repo, "commit", "-qm", "initial")
	cmd := exec.Command("git", "sparse-checkout", "set", "--cone", "--sparse-index", "visible")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git cannot create a sparse index: %v %s", err, out)
	}
	if out := f.git(repo, "ls-files", "--sparse"); !strings.Contains(out, "\noutside/\n") || !strings.Contains(out, "\nhidden/\n") {
		t.Fatalf("fixture did not create sparse entries: %s", out)
	}
	f.write(repo, "outside/build/output", "output")
	f.write(repo, "visible/build/output", "output")
	f.write(repo, "hidden/cache/output", "output")

	checker := New()
	for _, tc := range []struct {
		path         string
		offline, git State
	}{
		{"visible/source", NotIgnored, NotIgnored},
		{"visible/build", Ignored, Ignored},
		{"outside", NotIgnored, NotIgnored},
		{"outside/build", Unknown, Ignored},
		{"hidden/cache", Unknown, Ignored},
	} {
		path := filepath.Join(repo, tc.path)
		if got, err := checker.Check(context.Background(), repo, path); got != tc.offline {
			t.Errorf("%s: checker got %v (%v), want %v", tc.path, got, err, tc.offline)
		}
		if got := f.gitSays(repo, path); got != tc.git {
			t.Errorf("%s: git got %v, want %v", tc.path, got, tc.git)
		}
	}
}

func TestCheckCancelsWhileWaitingForMetadata(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.root, "repo")
	f.git(f.root, "init", "-q", repo)
	f.write(repo, "build/output", "output")
	path := filepath.Join(repo, "build")
	c := New()
	c.gate <- struct{}{}
	defer func() { <-c.gate }()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		got, err := c.Check(ctx, repo, path)
		if got != Unknown {
			err = fmt.Errorf("got %v, want Unknown", got)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Check returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Check waited for the metadata gate after cancellation")
	}
}
