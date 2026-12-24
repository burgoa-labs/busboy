package clean

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// App data never enters a plan (quick, clean, clean
// --include-review, auto run), and clean names it as refused with the next
// step; only an explicit pick (rm passes it as named) moves it.
func TestAppDataOnlyByExplicitPick(t *testing.T) {
	app := item("/x/Library/Application Support/Big", core.Review, 50)
	app.Group = core.GroupAppData
	tmp := item("/private/tmp/old", core.Review, 5)
	tmp.Group = core.GroupTemp
	items := []core.Item{app, tmp, item("/x/safe", core.Removable, 10)}
	for _, inclReview := range []bool{false, true} {
		p, err := MakePlan(items, PlanOptions{IncludeReview: inclReview})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range p.Items {
			if it.Group == core.GroupAppData {
				t.Fatalf("include-review=%v planned app data", inclReview)
			}
			if !inclReview && it.Group == core.GroupTemp {
				t.Fatal("temp items are review: never in a plain plan")
			}
		}
	}
	p, err := MakePlan(items, PlanOptions{Paths: []string{app.Path}})
	if err != nil || len(p.Items) != 0 || len(p.Skipped) != 1 || !strings.Contains(p.Skipped[0].Why, "rm") {
		t.Fatalf("named on clean: %+v %v", p, err)
	}

	f := testfix.New(t)
	a := plainDir(t, f, "Library/Application Support/Big")
	it := item(a, core.Review, 10)
	it.Group = core.GroupAppData
	res, err := Execute(context.Background(), Plan{Items: []core.Item{it}}, Options{Reevaluate: same, IncludeReview: true})
	if err != nil || len(res.Moved) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("not named: %+v %v", res, err)
	}
	res, err = Execute(context.Background(), Plan{Items: []core.Item{it}}, Options{Reevaluate: same, Named: []string{a}})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].Group != core.GroupAppData {
		t.Fatalf("an explicit pick moves it: %+v %v", res, err)
	}
}

// Right before a move the engine skips an item that is not the same
// filesystem object (device and inode) or whose content changed with the
// same size, and names the reason.
func TestReplacedOrEditedItemSkipped(t *testing.T) {
	f := testfix.New(t)
	a, b, c := plainDir(t, f, "a"), plainDir(t, f, "b"), plainDir(t, f, "c")
	mk := func(p string) core.Item {
		it := item(p, core.Removable, 10)
		fi, _ := os.Lstat(p)
		it.Fingerprint.Dev, it.Fingerprint.Ino = core.StatID(fi)
		it.Fingerprint.ContentNs = 1000
		return it
	}
	re := func(_ context.Context, it core.Item) (core.Item, error) {
		switch it.Path {
		case a:
			it.Fingerprint.Ino++ // replaced by another folder
		case b:
			it.Fingerprint.ContentNs = 2000 // same size, edited inside
		}
		return it, nil
	}
	res, err := Execute(context.Background(), Plan{Items: []core.Item{mk(a), mk(b), mk(c)}}, Options{Reevaluate: re})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].Orig != c || len(res.Skipped) != 2 {
		t.Fatalf("moved %+v skipped %+v err %v", res.Moved, res.Skipped, err)
	}
	if !strings.Contains(res.Skipped[0].Why, "replaced") || !strings.Contains(res.Skipped[1].Why, "content changed") {
		t.Fatalf("reasons: %+v", res.Skipped)
	}
}
