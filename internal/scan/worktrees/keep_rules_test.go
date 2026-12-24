package worktrees_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

func withRecent(t *testing.T, days int) {
	old := worktrees.DefaultRecentDays
	worktrees.DefaultRecentDays = days
	t.Cleanup(func() { worktrees.DefaultRecentDays = old })
}

// A pushed, clean worktree created just now is somebody's current work.
func TestRecentWorktreeIsKept(t *testing.T) {
	withRecent(t, 7)
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.RecentActivity, core.ReachableFromRemote)
	// The same worktree, idle for 30 days, is removable again.
	f.Age(30, wt, repo)
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.ReachableFromRemote)
}

// .env.local that is a symlink to the main checkout costs nothing to remove.
func TestSymlinkedEnvIsCheap(t *testing.T) {
	f, repo := setup(t)
	f.Write(repo, ".gitignore", ".env*\n")
	f.Git(repo, "add", "-A")
	f.Git(repo, "commit", "-q", "-m", "ignore")
	f.Git(repo, "push", "-q", "origin", "main")
	f.Write(repo, ".env.local", "SECRET=1\n")
	wt := f.Worktree(repo, "a", "feat/a")
	if err := os.Symlink(filepath.Join(repo, ".env.local"), filepath.Join(wt, ".env.local")); err != nil {
		t.Fatal(err)
	}
	it := f.Scan()[wt]
	expect(t, it, core.Removable, core.CleanTree, core.ReachableFromRemote)
	if !hasCode(it, core.SymlinkedIgnored) {
		t.Fatalf("symlink not explained: %+v", it.Reasons)
	}
	// A symlink to a file inside the worktree is still the real thing.
	f.Write(wt, "secrets/.env", "S=1\n")
	os.Remove(filepath.Join(wt, ".env.local"))
	if err := os.Symlink(filepath.Join(wt, "secrets", ".env"), filepath.Join(wt, ".env.local")); err != nil {
		t.Fatal(err)
	}
	it = f.Scan()[wt]
	if it.Verdict != core.Keep || !hasCode(it, core.NotableIgnoredFiles) {
		t.Fatalf("inside symlink: %s %v", it.Verdict, it.Codes())
	}
}

// A repo nested inside a worktree (not the worktree's own .git) keeps it.
func TestNestedRepoKeeps(t *testing.T) {
	f, repo := setup(t)
	f.Write(repo, ".gitignore", "vendor/\n")
	f.Git(repo, "add", "-A")
	f.Git(repo, "commit", "-q", "-m", "ignore")
	f.Git(repo, "push", "-q", "origin", "main")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Git(wt, "init", "-q", filepath.Join(wt, "vendor", "lib"))
	it := f.Scan()[wt]
	if it.Verdict != core.Keep || !hasCode(it, core.ContainsGit) {
		t.Fatalf("nested repo: %s %v", it.Verdict, it.Codes())
	}
}

// busboy started from inside a worktree says so instead of counting itself.
func TestSelfCwd(t *testing.T) {
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	o := f.Options()
	o.SelfCwd = core.Canonical(filepath.Join(wt, "sub"))
	it, ok := worktrees.EvaluatePath(t.Context(), o, wt)
	if !ok || it.Verdict != core.Keep || !hasCode(it, core.SelfCwd) || hasCode(it, core.LiveSession) {
		t.Fatalf("self cwd: %v %s %v", ok, it.Verdict, it.Codes())
	}
}

func hasCode(it core.Item, code string) bool {
	for _, r := range it.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}
