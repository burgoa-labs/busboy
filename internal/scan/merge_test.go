package scan

import (
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

// A stale registration is its repo's record of a path, so a live item
// at that path never masks it and two repos' records never collapse. Items
// at one path still merge as before.
func TestMergeKeepsStaleIdentity(t *testing.T) {
	p := "/w/x"
	in := []core.Item{
		{ID: "st_b", Kind: "stale_registration", Path: p, OwnerRepo: "/r/b", Verdict: core.Removable},
		{ID: "wt_x", Kind: "worktree", Path: p, Verdict: core.Review},
		{ID: "st_a", Kind: "stale_registration", Path: p, OwnerRepo: "/r/a", Verdict: core.Keep},
		{ID: "ct_x", Kind: "category", Path: p, Category: "c", Verdict: core.Keep},
		{ID: "st_a", Kind: "stale_registration", Path: p, OwnerRepo: "/r/a", Verdict: core.Review},
		{ID: "ct_y", Kind: "category", Path: p + "/y", Verdict: core.Removable},
	}
	out := Merge(in)
	if len(out) != 4 {
		t.Fatalf("want the folder, two stale records and the nested item, got %+v", out)
	}
	if out[0].ID != "wt_x" || out[0].Verdict != core.Keep || out[0].Category != "c" {
		t.Errorf("same-path items didn't merge as before: %+v", out[0])
	}
	if out[1].OwnerRepo != "/r/a" || out[2].OwnerRepo != "/r/b" || out[1].Verdict != core.Keep {
		t.Errorf("stale records: %+v %+v", out[1], out[2])
	}
	if out[3].NestedIn != "wt_x" {
		t.Errorf("nesting: %+v", out[3])
	}
}
