package diskmap_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/layout"
)

// otherFixture is a reported bug: 12 folders plus a 48-item roll-up whose bytes are
// most of the folder. The roll-up lists its biggest items (as the walk now keeps).
func otherFixture() []*diskmap.Node {
	var kids []*diskmap.Node
	for i := 0; i < 12; i++ {
		kids = append(kids, &diskmap.Node{Name: fmt.Sprintf("dir%02d", i), Path: fmt.Sprintf("/h/dir%02d", i), Kind: "dir", Size: int64(5000 - i)})
	}
	other := &diskmap.Node{Kind: "other", Name: "48 smaller items", Count: 48, Size: 400000}
	var listed int64
	for i := 0; i < diskmap.ShallowKeep; i++ {
		s := int64(16000 - i*100)
		other.Children = append(other.Children, &diskmap.Node{Name: fmt.Sprintf("small%02d", i), Path: fmt.Sprintf("/h/small%02d", i), Kind: "dir", Size: s})
		listed += s
	}
	if listed >= other.Size {
		panic("fixture")
	}
	return append(kids, other)
}

// Opening "Other" spreads it into real tiles; whatever still does not
// fit folds into a differently named "More" tile that is smaller every time,
// and never into another "Other" (the bug in a reported "~ › Other" screenshot).
func TestMapOtherDrillDownSpreads(t *testing.T) {
	top := diskmap.LevelTiles(otherFixture(), 12, false)
	last := top[len(top)-1]
	if len(top) != 12 || last.Kind != "fold" || !strings.HasPrefix(last.Name, "Other · ") {
		t.Fatalf("top level: %d tiles, last %q", len(top), last.Name)
	}
	var total int64
	for _, c := range otherFixture() {
		total += c.Size
	}
	cur, seenNames := last, map[string]bool{last.Name: true}
	for depth := 0; cur != nil; depth++ {
		if depth > 10 {
			t.Fatal("drilling never ends")
		}
		tiles := diskmap.LevelTiles(cur.Children, 12, true)
		var sum int64
		var next *diskmap.Node
		real := 0
		for _, c := range tiles {
			sum += c.Size
			if c.Kind == "fold" {
				next = c
			}
			if c.Kind == "dir" {
				real++
			}
			if strings.HasPrefix(c.Name, "Other") {
				t.Fatalf("level %d still shows %q", depth, c.Name)
			}
		}
		if sum != cur.Size {
			t.Fatalf("level %d holds %d of %d bytes", depth, sum, cur.Size)
		}
		if real < 9 && next != nil {
			t.Fatalf("level %d spreads only %d real tiles", depth, real)
		}
		if next != nil {
			if seenNames[next.Name] || next.Size >= cur.Size || !strings.HasPrefix(next.Name, "More · ") {
				t.Fatalf("level %d fold %q looks like the tile we opened (%q)", depth, next.Name, cur.Name)
			}
			seenNames[next.Name] = true
		}
		cur = next
	}
}

// The walk keeps a shallow list inside every roll-up, so the real
// tree's "Other" can be opened.
func TestMapRollupListsItsItems(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 60; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%02d.bin", i)), make([]byte, 4096*(i+1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := diskmap.DefaultOptions()
	o.MaxChildren, o.FloorBytes, o.ParentFraction, o.MinFraction = 5, 0, 0, 0
	m, err := diskmap.Build(t.Context(), root, o)
	if err != nil {
		t.Fatal(err)
	}
	var other *diskmap.Node
	for _, c := range m.Tree.Children {
		if c.Kind == "other" {
			other = c
		}
	}
	if other == nil || len(other.Children) == 0 || len(other.Children) > diskmap.ShallowKeep {
		t.Fatalf("roll-up should list up to %d items, got %+v", diskmap.ShallowKeep, other)
	}
	for _, k := range other.Children {
		if len(k.Children) != 0 || k.Path == "" {
			t.Fatal("shallow entries carry name, path and size only")
		}
	}
}

// The Go layout and level code (used by busboy tree) and the page's
// JavaScript give identical results on the same input.
func TestMapGoAndPageLayoutsMatch(t *testing.T) {
	cases := [][]float64{{6, 6, 4, 3, 2, 2, 1}, {100, 50, 25, 12, 6, 3, 1, 1, 1}, {5, 5, 5, 5, 5, 5, 5, 5}, {9, 0, 1}, {1}}
	type rect struct{ I, X, Y, W, H float64 }
	cj, _ := json.Marshal(cases)
	kids := otherFixture()
	kj, _ := json.Marshal(kids)
	driver := `const h=require(process.argv[2]);
const cases=` + string(cj) + `;
const kids=` + string(kj) + `;
const lay=cases.map(c=>h.squarify(c.map((s,i)=>({size:s,ref:i})),3,7,640,410).map(r=>({I:r.ref,X:r.x,Y:r.y,W:r.w,H:r.h})));
const top=h.levelTiles(kids,12,false);
const inner=h.levelTiles(top[top.length-1].children,12,true);
process.stdout.write(JSON.stringify({lay:lay,top:top.map(t=>[t.name,t.size,t.kind]),inner:inner.map(t=>[t.name,t.size,t.kind])}));`
	var res struct {
		Lay   [][]rect
		Top   [][]any
		Inner [][]any
	}
	if err := json.Unmarshal(nodeRun(t, driver), &res); err != nil {
		t.Fatal(err)
	}
	for ci, c := range cases {
		g := layout.Squarify(c, 3, 7, 640, 410)
		if len(g) != len(res.Lay[ci]) {
			t.Fatalf("case %d: go %d rects, js %d", ci, len(g), len(res.Lay[ci]))
		}
		for k, r := range g {
			j := res.Lay[ci][k]
			if float64(r.Index) != j.I || math.Abs(r.X-j.X) > 1e-9 || math.Abs(r.Y-j.Y) > 1e-9 || math.Abs(r.W-j.W) > 1e-9 || math.Abs(r.H-j.H) > 1e-9 {
				t.Fatalf("case %d rect %d: go %+v js %+v", ci, k, r, j)
			}
		}
	}
	cmp := func(label string, gt []*diskmap.Node, js [][]any) {
		if len(gt) != len(js) {
			t.Fatalf("%s: go %d tiles, js %d", label, len(gt), len(js))
		}
		for i, n := range gt {
			if js[i][0] != n.Name || js[i][1].(float64) != float64(n.Size) || js[i][2] != n.Kind {
				t.Fatalf("%s tile %d: go %q %d %s, js %v", label, i, n.Name, n.Size, n.Kind, js[i])
			}
		}
	}
	top := diskmap.LevelTiles(kids, 12, false)
	cmp("top", top, res.Top)
	cmp("inner", diskmap.LevelTiles(top[len(top)-1].Children, 12, true), res.Inner)
}
