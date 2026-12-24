package clean

import (
	"context"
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

func item(path string, v core.Verdict, size int64) core.Item {
	return core.Item{ID: path, Path: path, Kind: "category", Verdict: v, SizeBytes: size, Fingerprint: core.Fingerprint{SizeBytes: size}}
}

func same(_ context.Context, it core.Item) (core.Item, error) { return it, nil }

// plainDir makes ~/<rel> with a couple of files and returns its path.
func plainDir(t *testing.T, f *testfix.Fix, rel string) string {
	p := filepath.Join(f.Home, rel)
	f.Write(p, "a.bin", "alpha")
	f.Write(p, "sub/b.txt", "bravo")
	return p
}

func TestCleanPlanPicksOnlyRemovableByDefault(t *testing.T) {
	items := []core.Item{
		item("/x/rm", core.Removable, 10), item("/x/rv", core.Review, 20),
		item("/x/keep", core.Keep, 30), item("/x/ro", core.ReportOnly, 40),
	}
	nested := item("/x/rm/inner", core.Removable, 5)
	nested.NestedIn = "/x/rm"
	items = append(items, nested)

	p, err := MakePlan(items, PlanOptions{})
	if err != nil || len(p.Items) != 1 || p.Items[0].Path != "/x/rm" || p.Bytes != 10 {
		t.Fatalf("default plan = %+v, %v", p.Items, err)
	}
	p, _ = MakePlan(items, PlanOptions{IncludeReview: true})
	if len(p.Items) != 2 {
		t.Fatalf("--include-review plan has %d items", len(p.Items))
	}
	p, _ = MakePlan(items, PlanOptions{Paths: []string{"/x/rv", "/x/keep", "/x/ro"}})
	if len(p.Items) != 1 || p.Items[0].Path != "/x/rv" || len(p.Skipped) != 2 {
		t.Fatalf("named plan = %+v skipped %+v", p.Items, p.Skipped)
	}
	if _, err := MakePlan(items, PlanOptions{Paths: []string{"/nope"}}); err == nil {
		t.Fatal("unknown named path should error")
	}
}

func TestCleanExecuteRefusesReviewAndKeepWithoutOptIn(t *testing.T) {
	f := testfix.New(t)
	rv, kp := plainDir(t, f, "rv"), plainDir(t, f, "kp")
	p := Plan{Items: []core.Item{item(rv, core.Review, 10), item(kp, core.Keep, 10)}}
	res, err := Execute(context.Background(), p, Options{Reevaluate: same})
	if err != nil || len(res.Moved) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("moved %v skipped %v err %v", res.Moved, res.Skipped, err)
	}
	for _, d := range []string{rv, kp} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s should still be there", d)
		}
	}
}

func TestCleanChangedFingerprintSkips(t *testing.T) {
	f := testfix.New(t)
	a, b, c := plainDir(t, f, "a"), plainDir(t, f, "b"), plainDir(t, f, "c")
	p := Plan{Items: []core.Item{item(a, core.Removable, 10), item(b, core.Removable, 10), item(c, core.Removable, 10)}}
	re := func(_ context.Context, it core.Item) (core.Item, error) {
		switch it.Path {
		case a:
			it.Fingerprint.SizeBytes = 11
		case b:
			it.Fingerprint.LiveProcs = []int{4242}
		}
		return it, nil
	}
	res, err := Execute(context.Background(), p, Options{Reevaluate: re})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].Orig != c {
		t.Fatalf("moved %+v err %v", res.Moved, err)
	}
	if len(res.Skipped) != 2 || !strings.Contains(res.Skipped[0].Why, "size changed") || !strings.Contains(res.Skipped[1].Why, "process") {
		t.Fatalf("skips = %+v", res.Skipped)
	}
	for _, d := range []string{a, b} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s should still be there", d)
		}
	}
	// A failing re-check also keeps the item.
	d := plainDir(t, f, "d")
	res, _ = Execute(context.Background(), Plan{Items: []core.Item{item(d, core.Removable, 1)}},
		Options{Reevaluate: func(context.Context, core.Item) (core.Item, error) { return core.Item{}, os.ErrPermission }})
	if len(res.Moved) != 0 {
		t.Fatal("probe error must keep the item")
	}
}

func TestCleanRestoreRoundTripsFiles(t *testing.T) {
	f := testfix.New(t)
	a := plainDir(t, f, ".cache/thing")
	before := testfix.Snapshot(t, a)
	res, err := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("moved %v err %v", res.Moved, err)
	}
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Fatal("original should be gone after the move")
	}
	if !core.Within(res.Moved[0].Held, HoldingRoot()) {
		t.Fatalf("held outside holding: %s", res.Moved[0].Held)
	}
	bs, _ := Batches()
	if len(bs) != 1 || bs[0].Bytes() != 10 {
		t.Fatalf("batches = %+v", bs)
	}
	out, err := Restore(context.Background(), nil, a)
	if err != nil || len(out) != 1 || out[0].Err != "" {
		t.Fatalf("restore = %+v %v", out, err)
	}
	if testfix.Snapshot(t, a) != before {
		t.Fatal("restored folder differs from the original")
	}
	if bs, _ := Batches(); len(bs) != 0 {
		t.Fatal("empty batch should be removed after restore")
	}
	if _, err := os.Stat(LogPath()); err != nil {
		t.Fatal("clean log missing")
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, b)
	}
	return string(b)
}

func TestCleanWorktreeRoundTrip(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat-a")
	it := f.Scan()[wt]
	if it.Verdict != core.Removable {
		t.Fatalf("fixture worktree verdict %s %+v", it.Verdict, it.Reasons)
	}
	o := Options{WT: f.Options()}
	res, err := Execute(context.Background(), Plan{Items: []core.Item{it}}, o)
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("moved %+v skipped %+v err %v", res.Moved, res.Skipped, err)
	}
	held := res.Moved[0].Held
	list := gitOut(t, repo, "worktree", "list", "--porcelain")
	if !strings.Contains(list, "worktree "+held) || !strings.Contains(list, "locked busboy holding") {
		t.Fatalf("held worktree should stay registered and locked:\n%s", list)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("worktree should have moved")
	}
	if _, err := Restore(context.Background(), nil, res.Batch.ID); err != nil {
		t.Fatal(err)
	}
	if st := gitOut(t, wt, "status", "--porcelain"); st != "" {
		t.Fatalf("restored worktree is dirty: %q", st)
	}
	if b := strings.TrimSpace(gitOut(t, wt, "branch", "--show-current")); b != "feat-a" {
		t.Fatalf("branch = %q", b)
	}
	list = gitOut(t, repo, "worktree", "list", "--porcelain")
	if !strings.Contains(list, "worktree "+wt+"\n") || strings.Contains(list, "locked") || strings.Contains(list, "prunable") {
		t.Fatalf("restored worktree not linked cleanly:\n%s", list)
	}
}

func TestCleanRestoreWontOverwrite(t *testing.T) {
	f := testfix.New(t)
	a := plainDir(t, f, "a")
	res, _ := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	f.Write(a, "new.txt", "someone else's")
	out, err := Restore(context.Background(), nil, "")
	if err != nil || len(out) != 1 || !strings.Contains(out[0].Err, "not overwriting") {
		t.Fatalf("restore = %+v %v", out, err)
	}
	if b, _ := os.ReadFile(filepath.Join(a, "new.txt")); string(b) != "someone else's" {
		t.Fatal("restore touched the new folder")
	}
	if _, err := os.Stat(res.Moved[0].Held); err != nil {
		t.Fatal("held copy should stay in holding")
	}
}

func TestCleanEmptyDeletesOnlyHolding(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat-a")
	wit := f.Scan()[wt]
	old := plainDir(t, f, "old")
	keep := plainDir(t, f, "keep")
	f.Write(Dir(), "config.yaml", "version: 1\n")
	homeOther := testfix.Snapshot(t, keep)

	now := time.Now()
	r1, _ := Execute(context.Background(), Plan{Items: []core.Item{item(old, core.Removable, 10)}}, Options{Reevaluate: same, Now: now.Add(-10 * 24 * time.Hour)})
	r2, err := Execute(context.Background(), Plan{Items: []core.Item{wit}}, Options{WT: f.Options(), Now: now})
	if err != nil || r1.Batch == nil || r2.Batch == nil {
		t.Fatalf("setup: %v %+v", err, r2.Skipped)
	}
	bs, _ := Batches()
	sel := Select(bs, EmptyOptions{Older: 7 * 24 * time.Hour, Now: now})
	if len(sel) != 1 || sel[0].ID != r1.Batch.ID {
		t.Fatalf("--older 7d picked %+v", sel)
	}
	if _, err := testEmpty(nil, sel, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r1.Batch.Dir); !os.IsNotExist(err) {
		t.Fatal("old batch should be gone")
	}
	if _, err := os.Stat(r2.Batch.Dir); err != nil {
		t.Fatal("new batch must stay")
	}
	if _, err := testEmpty(nil, Select(mustBatches(t), EmptyOptions{}), false); err != nil {
		t.Fatal(err)
	}
	if list := gitOut(t, repo, "worktree", "list", "--porcelain"); strings.Contains(list, "holding") {
		t.Fatalf("emptied worktree still registered:\n%s", list)
	}
	if testfix.Snapshot(t, keep) != homeOther {
		t.Fatal("empty touched files outside holding")
	}
	if _, err := os.Stat(filepath.Join(Dir(), "config.yaml")); err != nil {
		t.Fatal("empty deleted ~/.busboy/config.yaml")
	}
	if _, err := os.Stat(repo); err != nil {
		t.Fatal("repo gone")
	}
	// A batch that points outside holding is refused.
	if _, err := testEmpty(nil, []Batch{{ID: "keep", Dir: keep}}, false); err == nil {
		t.Fatal("empty must refuse paths outside holding")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("refused batch was deleted anyway")
	}
}

func mustBatches(t *testing.T) []Batch {
	bs, err := Batches()
	if err != nil {
		t.Fatal(err)
	}
	return bs
}

func TestCleanCrossVolumeSkipped(t *testing.T) {
	f := testfix.New(t)
	a := plainDir(t, f, "ext")
	orig := devOf
	t.Cleanup(func() { devOf = orig })
	devOf = func(p string) (uint64, error) {
		if strings.HasPrefix(p, a) || p == filepath.Dir(a) {
			return 999999, nil
		}
		return orig(p)
	}
	res, _ := Execute(context.Background(), Plan{Items: []core.Item{item(a, core.Removable, 10)}}, Options{Reevaluate: same})
	if len(res.Moved) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "another volume") {
		t.Fatalf("cross-volume: %+v", res)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("cross-volume item must stay")
	}
}

func TestCleanParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 168 * time.Hour, "2w": 336 * time.Hour, "12h": 12 * time.Hour, "": 0} {
		if got, err := ParseAge(in); err != nil || got != want {
			t.Fatalf("%q = %v %v", in, got, err)
		}
	}
	if _, err := ParseAge("soon"); err == nil {
		t.Fatal("bad age accepted")
	}
}

var _ = worktrees.ID

// testEmpty runs a confirmed empty of exactly bs, under the lock.
func testEmpty(r core.Runner, bs []Batch, careful bool) (EmptyResult, error) {
	unlock, err := Lock()
	if err != nil {
		return EmptyResult{}, err
	}
	defer unlock()
	p := EmptyPlan{Batches: bs}
	p.Bind()
	return RunEmpty(context.Background(), r, p, careful)
}
