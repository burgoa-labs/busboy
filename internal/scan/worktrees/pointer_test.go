package worktrees_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// Only a .git file that was read and names a folder that does not
// exist makes an orphan_dir. An unreadable, special, oversized or
// unsupported pointer, or a target that can't be checked, keeps the folder
// (never review), in the normal scan, the shared discovery the report scan
// uses, and a config category's engine check.
func TestPointerFailuresAreKept(t *testing.T) {
	f, _ := setup(t)
	base := filepath.Join(f.Home, "code", "odd-worktrees")
	put := func(name, content string) string {
		dir := filepath.Join(base, name)
		f.Write(dir, ".git", content)
		f.Write(dir, "file.txt", "x\n")
		return core.Canonical(dir)
	}
	// Confirmed missing: the admin folder is gone but the folder above it
	// is there. With the whole repo gone, nothing confirms it: kept.
	if err := os.MkdirAll(filepath.Join(f.Root, "old-repo", ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	gone := put("gone", "gitdir: "+filepath.Join(f.Root, "old-repo", ".git", "worktrees", "gone")+"\n")
	repoGone := put("repogone", "gitdir: "+filepath.Join(f.Root, "no-such", "worktrees", "gone")+"\n")
	big := put("big", "gitdir: "+strings.Repeat("a", 5000)+"\n")
	noLine := put("noline", "not a pointer\n")
	toFile := put("tofile", "gitdir: "+filepath.Join(base, "noline", "file.txt")+"\n")
	kept := []string{big, noLine, toFile, repoGone}
	if os.Geteuid() != 0 {
		unreadable := put("unreadable", "gitdir: "+filepath.Join(f.Root, "x")+"\n")
		if err := os.Chmod(filepath.Join(unreadable, ".git"), 0); err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(f.Root, "locked")
		if err := os.MkdirAll(filepath.Join(locked, "admin"), 0o755); err != nil {
			t.Fatal(err)
		}
		denied := put("denied", "gitdir: "+filepath.Join(locked, "admin")+"\n")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		kept = append(kept, unreadable, denied)
	}

	items := f.Scan()
	if it := items[gone]; it.Kind != "orphan_dir" {
		t.Errorf("confirmed missing registration: %+v", it)
	}
	for _, p := range kept {
		it, ok := items[p]
		if !ok || it.Kind != "worktree" || it.Verdict != core.Keep || !hasCode(it, core.ProbeFailed) {
			t.Errorf("%s: want a kept worktree, got %+v", filepath.Base(p), it)
		}
	}
	found := map[string]worktrees.Found{}
	for _, fd := range worktrees.Discover(context.Background(), f.Options(), worktrees.FileRepos{}) {
		found[fd.Path] = fd
	}
	if found[gone].Kind != "orphan_dir" {
		t.Errorf("discover: confirmed missing registration: %+v", found[gone])
	}
	for _, p := range kept {
		if fd := found[p]; fd.Kind != "worktree" || fd.PointerErr == "" {
			t.Errorf("discover %s: want kept, got %+v", filepath.Base(p), fd)
		}
	}

	// A symlinked .git that leads to a FIFO is never opened, and keeps the folder.
	fifoDir := filepath.Join(f.Root, "fifo")
	if err := os.MkdirAll(fifoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(fifoDir, "pipe"), 0o600); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	if err := os.Symlink(filepath.Join(fifoDir, "pipe"), filepath.Join(fifoDir, ".git")); err != nil {
		t.Fatal(err)
	}
	it, ok := worktrees.EvaluatePath(context.Background(), f.Options(), fifoDir)
	if !ok || it.Kind != "worktree" || it.Verdict != core.Keep || !hasCode(it, core.ProbeFailed) {
		t.Errorf("FIFO pointer: %+v", it)
	}
}

// Every .git entry the walker meets that isn't a folder (a
// symlink, a FIFO) or can't be looked up stays in consideration as a kept
// worktree, in discovery, the normal scan and EvaluatePath. Malformed
// prefixes git would refuse keep the folder; a pointer through "link/.."
// resolves the way the kernel (and git) resolve it.
func TestSpecialGitEntriesAreKept(t *testing.T) {
	f, repo := setup(t)
	base := filepath.Join(f.Home, "code", "odd-worktrees")
	mk := func(name string) string {
		dir := filepath.Join(base, name)
		f.Write(dir, "file.txt", "x\n")
		return core.Canonical(dir)
	}
	var kept []string
	for i, prefix := range []string{"gitdir:", "gitdir:  ", "GITDIR: "} {
		d := mk("prefix" + string(rune('a'+i)))
		f.Write(d, ".git", prefix+filepath.Join(f.Root, "no-such", "admin")+"\n")
		kept = append(kept, d)
	}
	dangling := mk("dangling")
	if err := os.Symlink(filepath.Join(f.Root, "nowhere"), filepath.Join(f.Root, "dangle")); err != nil {
		t.Fatal(err)
	}
	f.Write(dangling, ".git", "gitdir: "+filepath.Join(f.Root, "dangle", "admin")+"\n")
	kept = append(kept, dangling)
	symDir := mk("symlink-to-dir")
	if err := os.Symlink(filepath.Join(repo, ".git"), filepath.Join(symDir, ".git")); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, symDir)
	fifo := mk("fifo")
	if err := syscall.Mkfifo(filepath.Join(fifo, ".git"), 0o600); err == nil {
		kept = append(kept, fifo)
	}
	var noLookup string
	if os.Geteuid() != 0 {
		// Readable but not searchable: the walk lists it, but .git can't be looked up.
		noLookup = mk("nolookup")
		f.Write(noLookup, ".git", "gitdir: "+filepath.Join(f.Root, "no-such", "x")+"\n")
		if err := os.Chmod(noLookup, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noLookup, 0o755) })
		kept = append(kept, noLookup)
	}

	// A real worktree whose pointer goes through a symlink then "..".
	wt := f.Worktree(repo, "dotdot", "feat/dotdot")
	admin := core.Canonical(filepath.Join(repo, ".git", "worktrees", "dotdot"))
	if err := os.Mkdir(filepath.Join(admin, "busboy-test-sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(admin, "busboy-test-sub"), filepath.Join(f.Root, "lnk")); err != nil {
		t.Fatal(err)
	}
	f.Write(wt, ".git", "gitdir: "+filepath.Join(f.Root, "lnk")+"/..\n")
	if out := f.Git(wt, "rev-parse", "--absolute-git-dir"); core.Canonical(strings.TrimSpace(out)) != admin {
		t.Fatalf("git resolves the pointer to %s, want %s", out, admin)
	}

	items := f.Scan()
	for _, p := range kept {
		it, ok := items[p]
		if !ok || it.Kind != "worktree" || it.Verdict != core.Keep || !hasCode(it, core.ProbeFailed) {
			t.Errorf("scan %s: want a kept worktree, got %+v", filepath.Base(p), it)
		}
	}
	if it := items[wt]; it.Kind != "worktree" || hasCode(it, core.ProbeFailed) || hasCode(it, core.OrphanDir) {
		t.Errorf("symlink then ..: %+v", it)
	}
	found := map[string]worktrees.Found{}
	for _, fd := range worktrees.Discover(context.Background(), f.Options(), worktrees.FileRepos{}) {
		found[fd.Path] = fd
	}
	for _, p := range kept {
		if fd, ok := found[p]; !ok || fd.Kind != "worktree" || fd.PointerErr == "" {
			t.Errorf("discover %s: want kept, got %+v (%v)", filepath.Base(p), fd, ok)
		}
	}
	if fd := found[wt]; fd.Kind != "worktree" || fd.PointerErr != "" || fd.Admin != admin {
		t.Errorf("discover symlink then ..: %+v", fd)
	}
	for _, p := range kept {
		it, ok := worktrees.EvaluatePath(context.Background(), f.Options(), p)
		if !ok || it.Verdict != core.Keep || !hasCode(it, core.ProbeFailed) {
			t.Errorf("EvaluatePath %s: %v %+v", filepath.Base(p), ok, it)
		}
	}
	if _, ok := worktrees.EvaluatePath(context.Background(), f.Options(), f.Root); ok {
		t.Error("a folder with no .git entry has no engine result")
	}
}

func TestStaleIDSeparatesOwnerAndPath(t *testing.T) {
	first := worktrees.StaleID("/repos/one", "/repos/two:/worktree")
	second := worktrees.StaleID("/repos/one:/repos/two", "/worktree")
	if first == second {
		t.Fatalf("different owner and path pairs share %s", first)
	}
}
