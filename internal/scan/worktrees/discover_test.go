package worktrees_test

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// Reading git's files finds exactly what asking git finds, including a
// locked registration whose folder is gone, a locked one whose .git file is
// gone, a relative gitdir and a registration git can't read.
func TestFileReposMatchGit(t *testing.T) {
	f, repo := setup(t)
	f.Worktree(repo, "live", "live")
	rel := f.Worktree(repo, "relative", "relative")
	lockedGone := f.Worktree(repo, "locked-gone", "locked-gone")
	lockedNoGit := f.Worktree(repo, "locked-nogit", "locked-nogit")
	broken := f.Worktree(repo, "broken", "broken")
	f.Git(repo, "worktree", "lock", lockedGone)
	f.Git(repo, "worktree", "lock", lockedNoGit)
	for _, p := range []string{lockedGone, filepath.Join(lockedNoGit, ".git"), filepath.Join(repo, ".git", "worktrees", "broken", "gitdir")} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	admin := filepath.Join(repo, ".git", "worktrees", "relative")
	back, err := filepath.Rel(admin, filepath.Join(rel, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write(admin, "gitdir", back+"\n")
	_ = broken

	items := f.Scan()
	var want []string
	for _, it := range items {
		want = append(want, it.Kind+" "+it.Path)
	}
	var got []string
	for _, fd := range worktrees.Discover(context.Background(), f.Options(), worktrees.FileRepos{}) {
		got = append(got, fd.Kind+" "+fd.Path)
		if fd.Kind != "orphan_dir" && fd.Owner != repo {
			t.Errorf("%s: owner %q", fd.Path, fd.Owner)
		}
	}
	sort.Strings(want)
	sort.Strings(got)
	if len(want) < 5 || len(want) != len(got) {
		t.Fatalf("git found %v, files %v", want, got)
	}
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("git %q, files %q", want[i], got[i])
		}
	}
}
