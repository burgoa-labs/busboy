package diskmap_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
)

// The page draws a one-level treemap, and the sunburst is gone.
func TestMapTemplateIsTreemap(t *testing.T) {
	tpl := diskmap.Template()
	for _, want := range []string{"function squarify(", "Disk usage treemap", "MAXTILES=12", "function levelTiles("} {
		if !strings.Contains(tpl, want) {
			t.Errorf("template missing %q", want)
		}
	}
	for _, bad := range []string{"sunburst", "Sunburst", "arcPath", "RINGS", "path.arc"} {
		if strings.Contains(tpl, bad) {
			t.Errorf("template still has sunburst code %q", bad)
		}
	}
}

type trect struct {
	X   float64 `json:"x"`
	Y   float64 `json:"y"`
	W   float64 `json:"w"`
	H   float64 `json:"h"`
	Ref int     `json:"ref"`
}

// The squarified layout (run with node) gives every item a rectangle
// whose area is proportional to its size, fills the parent, stays inside it
// and does not overlap its siblings. Skipped only where node is not installed.
func TestMapSquarifiedLayoutProportional(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; layout test needs it")
	}
	tpl := diskmap.Template()
	start := strings.Index(tpl, "function squarify(")
	end := strings.Index(tpl, "if(typeof module")
	if start < 0 || end < start {
		t.Fatal("cannot find squarify in template")
	}
	dir := t.TempDir()
	mod := filepath.Join(dir, "sq.js")
	if err := os.WriteFile(mod, []byte(tpl[start:end]+"\nmodule.exports={squarify:squarify};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := `
const {squarify}=require(process.argv[2]);
const cases=[
 {sizes:[6,6,4,3,2,2,1],w:600,h:400},
 {sizes:[100,50,25,12,6,3,1,1,1],w:800,h:300},
 {sizes:[5,5,5,5,5,5,5,5,5,5,5,5,5,5,5,5,5,5,5,5],w:300,h:700},
 {sizes:[1],w:200,h:100},
 {sizes:[9,1],w:640,h:480}
];
const out=cases.map(c=>{
 const r=squarify(c.sizes.map((s,i)=>({size:s,ref:i})),10,20,c.w,c.h);
 return {c:c, r:r.map(q=>({x:q.x,y:q.y,w:q.w,h:q.h,ref:q.ref}))};
});
process.stdout.write(JSON.stringify(out));
`
	drv := filepath.Join(dir, "run.js")
	if err := os.WriteFile(drv, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(node, drv, mod).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, raw)
	}
	var res []struct {
		C struct {
			Sizes []float64
			W, H  float64
		}
		R []trect
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	for ci, c := range res {
		if len(c.R) != len(c.C.Sizes) {
			t.Fatalf("case %d: %d rects for %d items", ci, len(c.R), len(c.C.Sizes))
		}
		var total, area float64
		for _, s := range c.C.Sizes {
			total += s
		}
		parent := c.C.W * c.C.H
		for _, r := range c.R {
			a := r.W * r.H
			area += a
			want := parent * c.C.Sizes[r.Ref] / total
			if d := a - want; d > 1e-6*parent || d < -1e-6*parent {
				t.Errorf("case %d item %d: area %.4f, want %.4f", ci, r.Ref, a, want)
			}
			if r.X < 10-1e-6 || r.Y < 20-1e-6 || r.X+r.W > 10+c.C.W+1e-6 || r.Y+r.H > 20+c.C.H+1e-6 {
				t.Errorf("case %d item %d outside parent: %+v", ci, r.Ref, r)
			}
			if r.W > 0 && r.H > 0 && len(c.C.Sizes) > 2 {
				ratio := r.W / r.H
				if ratio < 1 {
					ratio = 1 / ratio
				}
				if ratio > 12 {
					t.Errorf("case %d item %d aspect %.1f too thin", ci, r.Ref, ratio)
				}
			}
		}
		if d := area - parent; d > 1e-6*parent || d < -1e-6*parent {
			t.Errorf("case %d: rects cover %.3f of %.3f", ci, area, parent)
		}
		for i := range c.R {
			for j := i + 1; j < len(c.R); j++ {
				a, b := c.R[i], c.R[j]
				ox := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
				oy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
				if ox > 1e-6 && oy > 1e-6 {
					t.Errorf("case %d: rects %d and %d overlap", ci, a.Ref, b.Ref)
				}
			}
		}
	}
}
