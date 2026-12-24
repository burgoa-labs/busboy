package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// holdOne moves ~/rel into holding and returns its entry.
func holdOne(t *testing.T, f *testfix.Fix, rel string) Entry {
	t.Helper()
	a := plainDir(t, f, rel)
	res, err := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("hold %s: %+v %v", rel, res, err)
	}
	return res.Moved[0]
}

func restoreOne(t *testing.T, target string) Restored {
	t.Helper()
	out, err := Restore(context.Background(), nil, target)
	if err != nil || len(out) != 1 {
		t.Fatalf("restore %s: %+v %v", target, out, err)
	}
	return out[0]
}

func stillHeld(t *testing.T, e Entry) {
	t.Helper()
	if _, err := os.Stat(e.Held); err != nil {
		t.Fatalf("held copy gone: %v", err)
	}
	for _, b := range mustBatches(t) {
		for _, x := range b.Items {
			if x.Held == e.Held {
				if x.State != "" {
					t.Fatalf("entry left in state %q", x.State)
				}
				return
			}
		}
	}
	t.Fatal("the batch no longer records the held item")
}

// A destination created after every check and right before
// the rename is never replaced; the item stays in holding.
func TestDestinationCreatedBetweenCheckAndRename(t *testing.T) {
	f := testfix.New(t)
	e := holdOne(t, f, ".cache/race")
	restoreDestHook = func(orig string) { os.WriteFile(orig, []byte("theirs"), 0o644) }
	t.Cleanup(func() { restoreDestHook = nil })
	r := restoreOne(t, e.Orig)
	if !strings.Contains(r.Err, "not overwriting") {
		t.Fatalf("restore over a new file: %+v", r)
	}
	if b, _ := os.ReadFile(e.Orig); string(b) != "theirs" {
		t.Fatalf("the new file was replaced: %q", b)
	}
	stillHeld(t, e)
	// Same race with a folder.
	os.Remove(e.Orig)
	restoreDestHook = func(orig string) { os.MkdirAll(filepath.Join(orig, "mine"), 0o755) }
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "not overwriting") {
		t.Fatalf("restore over a new folder: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(e.Orig, "mine")); err != nil {
		t.Fatal("the new folder was replaced")
	}
	stillHeld(t, e)
}

// The same race for a held git worktree; it stays held and locked.
func TestWorktreeDestinationRace(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat-a")
	it := f.Scan()[wt]
	res, err := Execute(context.Background(), Plan{Items: []core.Item{it}}, Options{WT: f.Options()})
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("moved %+v %v", res, err)
	}
	restoreDestHook = func(orig string) { os.MkdirAll(orig, 0o755) }
	t.Cleanup(func() { restoreDestHook = nil })
	if r := restoreOne(t, res.Batch.ID); !strings.Contains(r.Err, "not overwriting") {
		t.Fatalf("worktree restore: %+v", r)
	}
	stillHeld(t, res.Moved[0])
	list := gitOut(t, repo, "worktree", "list", "--porcelain")
	if !strings.Contains(list, "worktree "+res.Moved[0].Held) || !strings.Contains(list, "locked busboy holding") {
		t.Fatalf("held worktree should stay registered and locked:\n%s", list)
	}
}

// A destination folder that became a symlink, or was replaced, is
// never restored into.
func TestRefusesChangedDestinationFolder(t *testing.T) {
	f := testfix.New(t)
	e := holdOne(t, f, "proj/sub/a")
	parent := filepath.Dir(e.Orig)
	elsewhere := filepath.Join(f.Home, "elsewhere")
	os.MkdirAll(elsewhere, 0o755)
	os.RemoveAll(parent)
	os.Symlink(elsewhere, parent)
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "symlink") {
		t.Fatalf("symlinked parent: %+v", r)
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Fatal("restored through the symlink")
	}
	stillHeld(t, e)
	// A folder above it is a symlink.
	os.Remove(parent)
	grand := filepath.Dir(parent)
	os.RemoveAll(grand)
	os.MkdirAll(filepath.Join(elsewhere, "sub"), 0o755)
	os.Symlink(elsewhere, grand)
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "symlink") {
		t.Fatalf("symlinked grandparent: %+v", r)
	}
	stillHeld(t, e)
	// The folder was replaced by another one.
	os.Remove(grand)
	os.MkdirAll(parent, 0o755)
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "replaced") {
		t.Fatalf("replaced parent: %+v", r)
	}
	stillHeld(t, e)
	// A folder that is gone is made again, and the item comes back.
	os.RemoveAll(grand)
	if r := restoreOne(t, e.Orig); r.Err != "" {
		t.Fatalf("missing parent: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(e.Orig, "a.bin")); err != nil {
		t.Fatal("not restored")
	}
}

// A symlinked holding root, a held copy that was replaced, or a record
// pointing outside its batch folder: nothing is restored.
func TestRefusesChangedHolding(t *testing.T) {
	f := testfix.New(t)
	e := holdOne(t, f, ".cache/h")
	// The held copy was replaced by another folder.
	moved := e.Held + ".x"
	os.Rename(e.Held, moved)
	os.MkdirAll(e.Held, 0o755)
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "replaced") {
		t.Fatalf("replaced held copy: %+v", r)
	}
	if _, err := os.Stat(e.Orig); err == nil {
		t.Fatal("restored a replaced held copy")
	}
	os.Remove(e.Held)
	os.Rename(moved, e.Held)
	// A record whose held path leaves the batch folder.
	bs := mustBatches(t)
	mp := filepath.Join(bs[0].Dir, ManifestName)
	data, _ := os.ReadFile(mp)
	outside := filepath.Join(f.Home, "outside")
	os.MkdirAll(outside, 0o755)
	bad := strings.Replace(string(data), `"held": "`+e.Held+`"`, `"held": "`+outside+`"`, 1)
	os.WriteFile(mp, []byte(bad), 0o600)
	if r := restoreOne(t, e.Orig); !strings.Contains(r.Err, "not inside its batch folder") {
		t.Fatalf("record outside the batch: %+v", r)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("moved the outside folder")
	}
	os.WriteFile(mp, data, 0o600)
	// The holding root is a symlink.
	root := HoldingRoot()
	real := root + "-real"
	os.Rename(root, real)
	os.Symlink(real, root)
	if _, err := Restore(context.Background(), nil, e.Orig); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked holding root: %v", err)
	}
	if _, err := os.Stat(e.Orig); err == nil {
		t.Fatal("restored through a symlinked holding root")
	}
}

// A restore interrupted after the move is finished by recovery (the
// item is no longer counted as held); one interrupted before it stays held.
func TestRestoreJournalRecovered(t *testing.T) {
	f := testfix.New(t)
	e := holdOne(t, f, ".cache/j")
	restoreCrashHook = func(step, _ string) bool { return step == "after-move" }
	t.Cleanup(func() { restoreCrashHook = nil })
	r := restoreOne(t, e.Orig)
	if r.Err == "" {
		t.Fatal("the simulated crash did not stop restore")
	}
	restoreCrashHook = nil
	bs, _ := batches(false) // the journal, unfiltered
	if len(bs) != 1 || bs[0].Items[0].State != StateRestoring {
		t.Fatalf("journal entry missing: %+v", bs)
	}
	if held := mustBatches(t); len(held) != 0 {
		t.Fatalf("an item already back at its path is listed as held: %+v", held)
	}
	rs, err := Recover(context.Background(), nil)
	if err != nil || len(rs) != 1 || rs[0].Action != "restore_finished" {
		t.Fatalf("recover: %+v %v", rs, err)
	}
	if bs := mustBatches(t); len(bs) != 0 {
		t.Fatalf("a restored item still counted as held: %+v", bs)
	}
	if _, err := os.Stat(filepath.Join(e.Orig, "a.bin")); err != nil {
		t.Fatal("restored item missing")
	}

	// Interrupted before the move: still in holding, journal cleared.
	e2 := holdOne(t, f, ".cache/k")
	bs = mustBatches(t)
	bs[0].Items[0].State = StateRestoring
	if err := writeManifest(&bs[0]); err != nil {
		t.Fatal(err)
	}
	rs, err = Recover(context.Background(), nil)
	if err != nil || len(rs) != 1 || rs[0].Action != "restore_rolled_back" {
		t.Fatalf("recover: %+v %v", rs, err)
	}
	stillHeld(t, e2)
}

// An original path held in more than one batch restores nothing and
// names the batches.
func TestAmbiguousOriginalPath(t *testing.T) {
	f := testfix.New(t)
	e1 := holdOne(t, f, ".cache/twice")
	e2 := holdOne(t, f, ".cache/twice")
	_, err := Restore(context.Background(), nil, e1.Orig)
	var amb *AmbiguousError
	if !errors.As(err, &amb) || len(amb.IDs) != 2 {
		t.Fatalf("ambiguous restore: %v", err)
	}
	if _, err := os.Stat(e1.Orig); err == nil {
		t.Fatal("restored something")
	}
	stillHeld(t, e1)
	stillHeld(t, e2)
	// By held path it is not ambiguous.
	if r := restoreOne(t, e2.Held); r.Err != "" {
		t.Fatalf("restore by held path: %+v", r)
	}
}

// A restore interrupted after the move, whose git worktree repair
// then fails in recovery, is reported as a failed repair, and the item that
// is physically back is never counted as held again.
func TestRecoveredRestoreWithFailedRepairIsNotHeld(t *testing.T) {
	f := testfix.New(t)
	e := holdOne(t, f, ".cache/r")
	restoreCrashHook = func(step, _ string) bool { return step == "after-move" }
	t.Cleanup(func() { restoreCrashHook = nil })
	if r := restoreOne(t, e.Orig); r.Err == "" {
		t.Fatal("the simulated crash did not stop restore")
	}
	restoreCrashHook = nil
	bs, _ := batches(false)
	bs[0].Items[0].Repo = filepath.Join(f.Root, "not-a-repo") // git worktree repair fails there
	if err := writeManifest(&bs[0]); err != nil {
		t.Fatal(err)
	}
	rs, err := Recover(context.Background(), nil)
	if err == nil && (len(rs) != 1 || rs[0].Action != "failed") {
		t.Fatalf("a failed repair must be reported: %+v %v", rs, err)
	}
	if bs := mustBatches(t); len(bs) != 0 {
		t.Fatalf("an item back at its path is still counted as held: %+v", bs)
	}
	// The journal entry is kept so the next run tries the repair again.
	if raw, _ := batches(false); len(raw) != 1 || raw[0].Items[0].State != StateRestoring {
		t.Fatalf("the journal entry should be kept: %+v", raw)
	}
	if _, err := os.Stat(filepath.Join(e.Orig, "a.bin")); err != nil {
		t.Fatal("restored item missing")
	}
}
