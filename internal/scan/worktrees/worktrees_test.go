package worktrees_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// After every test, no recorded argv may contain a destructive form.
func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		if bad := forbidden(testfix.Rec.Calls()); len(bad) > 0 {
			fmt.Println("read-only audit FAIL: forbidden commands:", bad)
			code = 1
		} else {
			fmt.Printf("read-only audit ok: %d recorded commands, none destructive\n", len(testfix.Rec.Calls()))
		}
	}
	os.Exit(code)
}

func forbidden(calls [][]string) []string {
	f := "-" + "-" + "force"
	var bad []string
	for _, c := range calls {
		s := strings.Join(c, " ")
		switch {
		case c[0] == "rm", c[0] == "mv", c[0] == "kill":
			bad = append(bad, s)
		case c[0] == "git" && len(c) > 1:
			sub := c[1]
			if sub == "clean" || sub == "reset" || sub == "push" || sub == "prune" || sub == "gc" || sub == "checkout" || sub == "switch" {
				bad = append(bad, s)
			}
			if sub == "worktree" && len(c) > 2 && c[2] != "list" {
				bad = append(bad, s)
			}
			if sub == "branch" || sub == "update-ref" || sub == "commit" {
				bad = append(bad, s)
			}
			for _, a := range c {
				if a == f || a == "-f" || a == "-D" || a == "--hard" {
					bad = append(bad, s)
				}
			}
		case c[0] == "gh" && len(c) > 2 && c[1] == "pr" && c[2] != "list" && c[2] != "view":
			bad = append(bad, s)
		}
	}
	return bad
}

func codes(cs ...string) []string { sort.Strings(cs); return cs }

func expect(t *testing.T, it core.Item, v core.Verdict, want ...string) {
	t.Helper()
	if it.Path == "" {
		t.Fatalf("item not found")
	}
	got := it.Codes()
	if !reflect.DeepEqual(got, codes(want...)) || it.Verdict != v {
		t.Fatalf("got %s %v, want %s %v", it.Verdict, got, v, codes(want...))
	}
}

func setup(t *testing.T) (*testfix.Fix, string) {
	f := testfix.New(t)
	return f, f.Repo("app")
}

func TestWorktreeCleanPushedNoPR(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.ReachableFromRemote)
}

func TestWorktreeUniqueCommitNoPR(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.NoPRProof, core.NoUpstream, core.UniqueCommits)
	if len(it.UniqueCommits) != 1 {
		t.Fatalf("unique = %v", it.UniqueCommits)
	}
}

func TestWorktreeDirtyTracked(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Write(wt, "README.md", "changed\n")
	expect(t, f.Scan()[wt], core.Keep, core.DirtyTracked, core.ReachableFromRemote)
}

func TestWorktreeUntracked(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Write(wt, "notes.txt", "x\n")
	expect(t, f.Scan()[wt], core.Keep, core.UntrackedFiles, core.ReachableFromRemote)
}

func TestWorktreeOpenPR(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 42, State: "OPEN", HeadRefOID: h}}
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
}

func TestWorktreeMergedPRContainsHead(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Commit(wt, "a.txt", "a") // squash-merged upstream; never pushed as-is
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 7, State: "MERGED", HeadRefOID: h}}
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.MergedPRContainsHead)
}

func TestWorktreeCommitsAfterMerge(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Commit(wt, "a.txt", "a")
	f.Commit(wt, "b.txt", "b")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 7, State: "MERGED", HeadRefOID: h}}
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.CommitsAfterMerge, core.NoUpstream, core.UniqueCommits)
}

func TestWorktreeClosedPRPushed(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 8, State: "CLOSED", HeadRefOID: h}}
	expect(t, f.Scan()[wt], core.Review, core.CleanTree, core.PRClosedUnmerged, core.ReachableFromRemote)
}

func TestWorktreeLocked(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Git(repo, "worktree", "lock", wt)
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.Locked, core.ReachableFromRemote)
}

func TestWorktreeLiveSession(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Procs.Procs = []core.Proc{{PID: 4242, Cmd: "codex", Cwd: filepath.Join(wt, "src")}}
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.LiveSession, core.ReachableFromRemote)
}

func TestWorktreeGHErrorFailsClosed(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.GH.Err = errors.New("gh: not logged in")
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.ProbeFailed)
}

func TestWorktreeMainWorktreeNeverCandidate(t *testing.T) {
	f, repo := setup(t)
	f.Worktree(repo, "a", "feat/a")
	if _, ok := f.Scan()[core.Canonical(repo)]; ok {
		t.Fatal("main worktree listed as a candidate")
	}
}

func TestWorktreeStaleRegistration(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	if err := os.RemoveAll(f.SafePath(wt)); err != nil { // fixture setup inside t.TempDir only
		t.Fatal(err)
	}
	var found bool
	for _, it := range f.Scan() {
		if it.Kind == "stale_registration" && it.Path == wt {
			found = true
			expect(t, it, core.Removable, core.ReachableFromRemote)
		}
	}
	if !found {
		t.Fatal("stale registration not found")
	}
}

func TestWorktreeOrphanDir(t *testing.T) {
	f, repo := setup(t)
	dir := filepath.Join(f.Home, "code", "app-worktrees", "ghost")
	// The repo's worktrees folder is there; this worktree's entry is gone.
	if err := os.MkdirAll(filepath.Join(repo, ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Write(dir, ".git", "gitdir: "+filepath.Join(repo, ".git", "worktrees", "ghost")+"\n")
	it := f.Scan()[core.Canonical(dir)]
	expect(t, it, core.Review, core.OrphanDir)

	// A pointer into a repo that is gone entirely can't be confirmed
	// missing (any folder on the way could be a volume that isn't mounted):
	// kept.
	gone := filepath.Join(f.Home, "code", "app-worktrees", "ghost2")
	f.Write(gone, ".git", "gitdir: /nonexistent/worktrees/ghost\n")
	expect(t, f.Scan()[core.Canonical(gone)], core.Keep, core.ProbeFailed)
}

func TestWorktreeStashMatch(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Write(wt, "README.md", "wip\n")
	f.Git(wt, "stash", "-q")
	expect(t, f.Scan()[wt], core.Review, core.CleanTree, core.ReachableFromRemote, core.StashMatch)
}

func TestWorktreeNotableIgnoredEnv(t *testing.T) {
	f, repo := setup(t)
	f.Write(repo, ".gitignore", ".env\n")
	f.Git(repo, "add", "-A")
	f.Git(repo, "commit", "-q", "-m", "ignore")
	f.Git(repo, "push", "-q", "origin", "main")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Write(wt, ".env", "SECRET=1\n")
	// A real .env exists only here (it's never in git), so Keep.
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.NotableIgnoredFiles, core.ReachableFromRemote)
}

func TestWorktreeDetachedHeadUsesCommitLookup(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Git(wt, "rev-parse", "HEAD")
	f.Git(wt, "checkout", "-q", "--detach")
	f.GH.ByCommit[h] = []core.PR{{Number: 3, State: "OPEN", HeadRefOID: h}}
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
}

func TestWorktreeStaleFetchHead(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	fh := filepath.Join(repo, ".git", "FETCH_HEAD")
	f.Write(filepath.Join(repo, ".git"), "FETCH_HEAD", "")
	old := time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(fh, old, old); err != nil {
		t.Fatal(err)
	}
	expect(t, f.Scan()[wt], core.Review, core.CleanTree, core.ReachableFromRemote, core.StaleRemoteRefs)
}

func TestWorktreeWorktreeOutsideRootsIsPathEscape(t *testing.T) {
	f, repo := setup(t)
	p := filepath.Join(f.Home, "elsewhere", "b")
	f.Git(repo, "worktree", "add", "-q", "-b", "feat/b", p)
	// discovered forward through the repo of a worktree that IS under a root
	f.Worktree(repo, "a", "feat/a")
	expect(t, f.Scan()[core.Canonical(p)], core.Keep, core.CleanTree, core.PathEscape, core.ReachableFromRemote)
}

func TestWorktreeLiveProbeErrorFailsClosed(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Procs.Err = errors.New("lsof failed")
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
}

func TestWorktreeScanDoesNotWriteIndex(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	idx := filepath.Join(repo, ".git", "worktrees", "a", "index")
	before, _ := os.Stat(idx)
	time.Sleep(10 * time.Millisecond)
	f.Write(wt, "README.md", "hello\n") // same content, new mtime: tempts git to refresh the index
	f.Scan()
	after, _ := os.Stat(idx)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("scan rewrote the git index")
	}
}

// Scanning twice leaves the fixture tree byte-for-byte unchanged.
func TestAuditScanIsReadOnly(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")
	f.Write(wt, "u.txt", "u\n")
	f.Worktree(repo, "b", "feat/b")
	before := testfix.Snapshot(t, f.Root)
	f.Scan()
	f.Scan()
	if after := testfix.Snapshot(t, f.Root); after != before {
		t.Fatal("scan changed the filesystem")
	}
}

func TestAuditForbiddenDetectorWorks(t *testing.T) {
	if len(forbidden([][]string{{"git", "worktree", "remove", "x"}, {"git", "status"}})) != 1 {
		t.Fatal("detector broken")
	}
}
