package clean

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// Only one busboy changes files at a time.
func TestCleanLockRefusesSecondRun(t *testing.T) {
	f := testfix.New(t)
	a := plainDir(t, f, ".cache/a")
	unlock, err := Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: %v", err)
	}
	res, err := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	if !errors.Is(err, ErrLocked) || len(res.Moved) != 0 {
		t.Fatalf("execute while locked: %v %+v", err, res)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("item moved while locked")
	}
	unlock()
	if u, err := Lock(); err != nil {
		t.Fatalf("lock after unlock: %v", err)
	} else {
		u()
	}
}

func withCrash(t *testing.T, stage string, n int) {
	seen := 0
	crashHook = func(s, _ string) bool {
		if s != stage {
			return false
		}
		seen++
		return seen == n
	}
	t.Cleanup(func() { crashHook = nil })
}

// Killed after the move but before the manifest said so: recovery finishes it, nothing lost.
func TestCleanCrashAfterMoveIsFinished(t *testing.T) {
	f := testfix.New(t)
	a, b := plainDir(t, f, ".cache/a"), plainDir(t, f, ".cache/b")
	before := testfix.Snapshot(t, b)
	withCrash(t, "after-move", 2)
	_, err := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 20), item(b, core.Removable, 10)}}, Options{Reevaluate: same})
	if !errors.Is(err, errSimulatedCrash) {
		t.Fatalf("want simulated crash, got %v", err)
	}
	bs, _ := Batches()
	if len(bs) != 1 || len(bs[0].Items) != 2 || bs[0].Items[1].State != StateMoving {
		t.Fatalf("journal = %+v", bs)
	}
	crashHook = nil
	rs, err := Recover(context.Background(), testfix.Rec)
	if err != nil || len(rs) != 1 || rs[0].Action != "finished" || rs[0].Path != b {
		t.Fatalf("recover = %+v %v", rs, err)
	}
	bs, _ = Batches()
	if len(bs[0].Items) != 2 || bs[0].Items[1].State != "" {
		t.Fatalf("after recover: %+v", bs[0].Items)
	}
	if again, _ := Recover(context.Background(), testfix.Rec); len(again) != 0 {
		t.Fatalf("second recover should be a no-op: %+v", again)
	}
	if _, err := Restore(context.Background(), testfix.Rec, ""); err != nil {
		t.Fatal(err)
	}
	if testfix.Snapshot(t, b) != before {
		t.Fatal("restored tree differs")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("a not restored")
	}
}

// Killed after journaling but before the move: recovery rolls the entry back.
func TestCleanCrashBeforeMoveRollsBack(t *testing.T) {
	f := testfix.New(t)
	a := plainDir(t, f, ".cache/a")
	withCrash(t, "before-move", 1)
	_, err := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	if !errors.Is(err, errSimulatedCrash) {
		t.Fatal(err)
	}
	crashHook = nil
	rs, err := Recover(context.Background(), testfix.Rec)
	if err != nil || len(rs) != 1 || rs[0].Action != "rolled_back" {
		t.Fatalf("recover = %+v %v", rs, err)
	}
	if bs, _ := Batches(); len(bs) != 0 {
		t.Fatalf("empty batch should be gone: %+v", bs)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("item must still be in place")
	}
	if ents, _ := os.ReadDir(HoldingRoot()); len(ents) != 0 {
		t.Fatalf("holding should be empty: %v", ents)
	}
}

// A batch folder with no manifest and nothing in it is removed; one with files is left alone.
func TestCleanOrphanBatchFolders(t *testing.T) {
	testfix.New(t)
	emptyDir := filepath.Join(HoldingRoot(), "20260101T000000Z")
	full := filepath.Join(HoldingRoot(), "20260102T000000Z")
	os.MkdirAll(emptyDir, 0o700)
	os.MkdirAll(filepath.Join(full, "001-x"), 0o700)
	rs, _ := Recover(context.Background(), testfix.Rec)
	if len(rs) != 2 {
		t.Fatalf("%+v", rs)
	}
	if _, err := os.Stat(emptyDir); !os.IsNotExist(err) {
		t.Fatal("empty orphan batch should be removed")
	}
	if _, err := os.Stat(filepath.Join(full, "001-x")); err != nil {
		t.Fatal("orphan with files must be left alone")
	}
}

func wtItem(p string) core.Item {
	it := item(p, core.Removable, 10)
	it.Kind = "worktree"
	return it
}

// A worktree with an unpushed commit and uncommitted changes gets a
// verified bundle and a patch before it moves, and the bundle holds the commit.
func TestCleanRescueBundleBeforeMove(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "feat", "feat")
	sha := f.Commit(wt, "feature.txt", "local only")
	f.Write(wt, "README.md", "edited\n")
	f.Write(wt, "notes.txt", "untracked\n")
	res, err := Execute(context.Background(), Plan{Items: []core.Item{wtItem(wt)}}, Options{Reevaluate: same, WT: worktrees.Options{Runner: testfix.Rec}})
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("moved %+v skipped %+v err %v", res.Moved, res.Skipped, err)
	}
	rescue := res.Moved[0].Rescue
	if len(rescue) != 3 || !strings.HasSuffix(rescue[0], ".bundle") || !strings.HasSuffix(rescue[1], ".patch") || !strings.HasSuffix(rescue[2], ".untracked.txt") {
		t.Fatalf("rescue = %v", rescue)
	}
	for _, p := range rescue {
		if !core.Within(p, RescueRoot()) {
			t.Fatalf("rescue file outside ~/.busboy/rescue: %s", p)
		}
	}
	// The bundle holds only what no remote has; a fresh clone of the remote plus the bundle gets the commit back.
	clone := filepath.Join(f.Root, "clone")
	if out, err := exec.Command("git", "clone", "-q", filepath.Join(f.Root, "remotes", "app.git"), clone).CombinedOutput(); err != nil {
		t.Fatalf("clone remote: %v %s", err, out)
	}
	f.Git(clone, "fetch", "-q", rescue[0], "HEAD:refs/heads/rescued")
	if got := f.Git(clone, "rev-parse", "rescued"); got != sha {
		t.Fatalf("bundle HEAD %s, want %s", got, sha)
	}
	patch, _ := os.ReadFile(rescue[1])
	if !strings.Contains(string(patch), "+edited") {
		t.Fatalf("patch:\n%s", patch)
	}
	// Emptying holding never touches rescue.
	bs, _ := Batches()
	if _, err := testEmpty(testfix.Rec, bs, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rescue[0]); err != nil {
		t.Fatal("rescue bundle must survive empty")
	}
}

type failBundle struct{ core.Runner }

func (r failBundle) Run(ctx context.Context, dir string, argv ...string) (core.Result, error) {
	for _, a := range argv {
		if a == "bundle" {
			return core.Result{}, errors.New("injected bundle failure")
		}
	}
	return r.Runner.Run(ctx, dir, argv...)
}

// If the bundle can't be made, the item is not moved.
func TestCleanRescueFailureKeepsItem(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "feat", "feat")
	f.Commit(wt, "feature.txt", "local only")
	res, err := Execute(context.Background(), Plan{Items: []core.Item{wtItem(wt)}}, Options{Reevaluate: same, WT: worktrees.Options{Runner: failBundle{testfix.Rec}}})
	if err != nil || len(res.Moved) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "rescue bundle failed") {
		t.Fatalf("res %+v err %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(wt, "feature.txt")); err != nil {
		t.Fatal("worktree must stay in place")
	}
}

// A clean, pushed worktree needs no rescue files.
func TestRescueNotNeededForPushedCleanWorktree(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "feat", "feat")
	f.Git(wt, "push", "-q", "origin", "feat")
	res, err := Execute(context.Background(), Plan{Items: []core.Item{wtItem(wt)}}, Options{Reevaluate: same, WT: worktrees.Options{Runner: testfix.Rec}})
	if err != nil || len(res.Moved) != 1 || len(res.Moved[0].Rescue) != 0 {
		t.Fatalf("res %+v err %v", res, err)
	}
}

// Expiry picks only old batches; EmptyExpired keeps a held worktree that changed while held.
func TestCleanExpiredEmptyKeepsChangedWorktree(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "feat", "feat")
	f.Git(wt, "push", "-q", "origin", "feat")
	cache := plainDir(t, f, ".cache/old")
	old := time.Now().Add(-20 * 24 * time.Hour)
	res, err := Execute(context.Background(), Plan{Items: []core.Item{wtItem(wt), item(cache, core.Removable, 10)}},
		Options{Reevaluate: same, WT: worktrees.Options{Runner: testfix.Rec}, Now: old})
	if err != nil || len(res.Moved) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	fresh := plainDir(t, f, ".cache/new")
	if _, err := Execute(context.Background(), Plan{Items: []core.Item{item(fresh, core.Removable, 5)}}, Options{Reevaluate: same}); err != nil {
		t.Fatal(err)
	}
	bs, _ := Batches()
	exp := Expired(bs, 14, time.Now())
	if len(bs) != 2 || len(exp) != 1 || exp[0].ID != res.Batch.ID {
		t.Fatalf("expired = %+v of %+v", exp, bs)
	}
	if len(Expired(bs, 0, time.Now())) != 0 || len(Expired(bs, 30, time.Now())) != 0 {
		t.Fatal("days <= 0 never expires; 30 days is not reached")
	}
	// The held worktree changes while in holding.
	var heldWT string
	for _, e := range exp[0].Items {
		if e.Repo != "" {
			heldWT = e.Held
		}
	}
	os.WriteFile(filepath.Join(heldWT, "README.md"), []byte("changed in holding\n"), 0o644)
	er, err := testEmpty(testfix.Rec, exp, true)
	freed, kept := er.Freed, er.Kept
	if len(er.Deleted) != 0 || len(er.Partial) != 1 || er.Partial[0] != exp[0].ID {
		t.Fatalf("a batch with a kept worktree is not deleted: deleted %v partial %v", er.Deleted, er.Partial)
	}
	// A confirmed item that wasn't deleted is a failure, reported with why.
	// Freed is the disk space this run deleted (allocated blocks).
	if err == nil || freed <= 0 || len(er.Items) != 1 || er.Items[0].Bytes != freed || len(kept) != 1 || kept[0].Path != wt {
		t.Fatalf("freed %d kept %+v err %v", freed, kept, err)
	}
	if _, err := os.Stat(heldWT); err != nil {
		t.Fatal("changed worktree must stay in holding")
	}
	bs, _ = Batches()
	if len(bs) != 2 || len(bs[0].Items) != 1 {
		t.Fatalf("batches after = %+v", bs)
	}
	if _, err := os.Stat(filepath.Join(HoldingRoot(), bs[1].ID)); err != nil {
		t.Fatal("the fresh batch must be untouched")
	}
	// Once it is clean again it can go.
	f.Git(heldWT, "checkout", "--", "README.md")
	if res, err := testEmpty(testfix.Rec, Expired(bs, 14, time.Now()), true); err != nil || len(res.Kept) != 0 || len(res.Deleted) != 1 {
		t.Fatalf("second empty: %+v %v", res, err)
	}
	if out := f.Git(repo, "worktree", "list", "--porcelain"); strings.Contains(out, heldWT) {
		t.Fatalf("worktree still registered:\n%s", out)
	}
}
