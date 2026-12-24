// Package testfix builds throwaway git fixtures inside t.TempDir. Every path
// it touches is checked against the fixture root (SafePath).
package testfix

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// Shared recorder: every product subprocess in the test binary goes through it,
// and the read-only audit inspects it after all tests run.
var Rec = &core.RecordingRunner{Inner: core.RealRunner{}}

// Fix is one fixture world.
type Fix struct {
	T     *testing.T
	Root  string
	Home  string
	GH    *core.FakeGH
	Procs core.FakeProcs
}

// New makes a fixture root and points HOME at it.
func New(t *testing.T) *Fix {
	t.Helper()
	root := core.Canonical(t.TempDir())
	home := filepath.Join(root, "home")
	must(t, os.MkdirAll(filepath.Join(home, "code"), 0o755))
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_AUTHOR_NAME", "Fixture")
	t.Setenv("GIT_AUTHOR_EMAIL", "fixture@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.invalid")
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-01T00:00:00Z")
	must(t, os.WriteFile(filepath.Join(root, "gitconfig"), []byte("[init]\n\tdefaultBranch = main\n[advice]\n\tdetachedHead = false\n"), 0o644))
	// The shared temp folders (/private/tmp, /private/var/folders) are
	// played by <root>/sys, so no test lists or touches the real ones.
	oldSys := core.SystemRoot
	core.SystemRoot = filepath.Join(root, "sys")
	t.Cleanup(func() { core.SystemRoot = oldSys })
	return &Fix{T: t, Root: root, Home: home, GH: &core.FakeGH{ByBranch: map[string][]core.PR{}, ByCommit: map[string][]core.PR{}, User: "me"}}
}

// SysPath is where the fixture plays the system path p (for example
// /private/tmp/x or /private/var/folders/ab/cd/T/x).
func (f *Fix) SysPath(p string) string { return filepath.Join(f.Root, "sys", p) }

// SafePath fails the test if p is outside the fixture root.
func (f *Fix) SafePath(p string) string {
	f.T.Helper()
	c := core.Canonical(p)
	if !core.Within(c, f.Root) {
		f.T.Fatalf("fixture path escapes temp root: %s", p)
	}
	return c
}

// Git runs fixture git (test setup only; not the product Runner).
func (f *Fix) Git(dir string, args ...string) string {
	f.T.Helper()
	f.SafePath(dir)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.T.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Repo creates a bare origin and a clone at ~/code/<name> with one pushed commit.
func (f *Fix) Repo(name string) string {
	f.T.Helper()
	origin := filepath.Join(f.Root, "remotes", name+".git")
	must(f.T, os.MkdirAll(origin, 0o755))
	f.Git(origin, "init", "--bare", "-q", "-b", "main")
	repo := filepath.Join(f.Home, "code", name)
	f.Git(filepath.Join(f.Home, "code"), "clone", "-q", origin, name)
	f.Write(repo, "README.md", "hello\n")
	f.Git(repo, "add", "-A")
	f.Git(repo, "commit", "-q", "-m", "init")
	f.Git(repo, "push", "-q", "origin", "main")
	return repo
}

// Worktree adds a linked worktree under ~/code/<repo>-worktrees/<name> on a new branch.
func (f *Fix) Worktree(repo, name, branch string) string {
	f.T.Helper()
	p := filepath.Join(filepath.Dir(repo), filepath.Base(repo)+"-worktrees", name)
	f.SafePath(filepath.Dir(p))
	f.Git(repo, "worktree", "add", "-q", "-b", branch, p)
	return core.Canonical(p)
}

// Write creates a file inside the fixture.
func (f *Fix) Write(dir, rel, content string) {
	f.T.Helper()
	p := filepath.Join(dir, rel)
	f.SafePath(filepath.Dir(dir))
	must(f.T, os.MkdirAll(filepath.Dir(p), 0o755))
	must(f.T, os.WriteFile(p, []byte(content), 0o644))
}

// Commit writes a file and commits it.
func (f *Fix) Commit(dir, rel, msg string) string {
	f.Write(dir, rel, msg+"\n")
	f.Git(dir, "add", "-A")
	f.Git(dir, "commit", "-q", "-m", msg)
	return f.Git(dir, "rev-parse", "HEAD")
}

// Options returns worktree scan options rooted at ~/code/*-worktrees.
func (f *Fix) Options() worktrees.Options {
	return worktrees.Options{
		Roots:  []string{filepath.Join(f.Home, "code", "*-worktrees")},
		Runner: Rec, GH: f.GH, Procs: f.Procs.Procs, ProcErr: f.Procs.Err,
		Now: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
	}
}

// Scan runs the worktree scanner and indexes items by path.
func (f *Fix) Scan() map[string]core.Item {
	f.T.Helper()
	items, err := worktrees.Scan(context.Background(), f.Options())
	if err != nil {
		f.T.Fatal(err)
	}
	out := core.LiveItemsByPath(items)
	for _, it := range items {
		if _, exists := out[it.Path]; !exists {
			out[it.Path] = it
		}
	}
	return out
}

// Snapshot hashes every path, mode, size and content under root.
func Snapshot(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return nil
		}
		h := ""
		if fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			s := sha256.Sum256(b)
			h = hex.EncodeToString(s[:])
		}
		lines = append(lines, p+"|"+fi.Mode().String()+"|"+h+"|"+fi.ModTime().String())
		return nil
	})
	sort.Strings(lines)
	s := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(s[:])
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Age sets every file and folder under paths (not following symlinks) to
// days ago, so the recent-activity guard sees old, idle work.
func (f *Fix) Age(days int, paths ...string) {
	f.T.Helper()
	when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	for _, root := range paths {
		must(f.T, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 { // the link itself, not its target
				return exec.Command("touch", "-h", "-t", when.Format("200601021504.05"), p).Run()
			}
			return os.Chtimes(p, when, when)
		}))
	}
}
