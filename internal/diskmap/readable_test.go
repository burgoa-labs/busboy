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

// nodeRun evaluates the template's pure helpers (layout, fold, colour) under node.
func nodeRun(t *testing.T, driver string) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; helper tests need it")
	}
	tpl := diskmap.Template()
	start := strings.Index(tpl, "function squarify(")
	end := strings.Index(tpl, "if(typeof module")
	if start < 0 || end < start {
		t.Fatal("cannot find the helpers in the template")
	}
	dir := t.TempDir()
	mod := filepath.Join(dir, "h.js")
	body := tpl[start:end] + "\nmodule.exports={squarify:squarify,levelTiles:levelTiles,toneFor:toneFor,inkTone:inkTone,hueTone:hueTone,contrast:contrast,stateTone:stateTone,HUE:HUE};\n"
	if err := os.WriteFile(mod, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	drv := filepath.Join(dir, "run.js")
	if err := os.WriteFile(drv, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(node, drv, mod).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, raw)
	}
	return raw
}

// One level at a time. The tiles are the direct children only, at most
// 12, with everything past that folded into one "Other" tile that keeps the
// bytes and the item count, and the page has no nesting code.
func TestMapOneLevelAndFold(t *testing.T) {
	driver := `const h=require(process.argv[2]);
const mk=(n,size)=>({name:"n"+n,size:size,kind:"dir",children:[{name:"deep",size:1,kind:"file"}]});
function run(count,others){
  const kids=[];for(let i=0;i<count;i++)kids.push(mk(i,1000-i));
  if(others)kids.push({kind:"other",count:others,size:7,name:others+" smaller"});
  const tl=h.levelTiles(kids,12);
  const sum=tl.reduce((a,c)=>a+c.size,0);
  const want=kids.reduce((a,c)=>a+c.size,0);
  return {n:tl.length,fold:tl.filter(c=>c.fold).length,last:tl[tl.length-1].name,sum:sum,want:want,
    nested:tl.some(c=>c.fold?false:!!c.children&&c.children.length&&false),
    foldKids:(tl[tl.length-1].children||[]).length,sorted:tl.filter(c=>!c.fold).every((c,i,a)=>!i||a[i-1].size>=c.size)};
}
process.stdout.write(JSON.stringify({a:run(5,0),b:run(12,0),c:run(13,0),d:run(40,0),e:run(12,9),f:run(3,4)}));
`
	var res map[string]struct {
		N        int    `json:"n"`
		Fold     int    `json:"fold"`
		Last     string `json:"last"`
		Sum      int    `json:"sum"`
		Want     int    `json:"want"`
		FoldKids int    `json:"foldKids"`
		Sorted   bool   `json:"sorted"`
	}
	if err := json.Unmarshal(nodeRun(t, driver), &res); err != nil {
		t.Fatal(err)
	}
	for name, r := range res {
		if r.N > 12 {
			t.Errorf("%s: %d tiles, want at most 12", name, r.N)
		}
		if r.Sum != r.Want {
			t.Errorf("%s: tiles hold %d bytes of %d", name, r.Sum, r.Want)
		}
		if !r.Sorted {
			t.Errorf("%s: tiles not biggest first", name)
		}
	}
	if r := res["a"]; r.N != 5 || r.Fold != 0 {
		t.Errorf("5 children should be 5 plain tiles, got %+v", r)
	}
	if r := res["b"]; r.N != 12 || r.Fold != 0 {
		t.Errorf("12 children should stay 12 plain tiles, got %+v", r)
	}
	if r := res["c"]; r.N != 12 || r.Fold != 1 || r.Last != "Other \u00b7 2 items" || r.FoldKids != 2 {
		t.Errorf("13 children should fold the last 2 into one Other tile, got %+v", r)
	}
	if r := res["d"]; r.N != 12 || r.Fold != 1 || r.Last != "Other \u00b7 29 items" || r.FoldKids != 29 {
		t.Errorf("40 children: 11 tiles plus Other of 29, got %+v", r)
	}
	if r := res["e"]; r.N != 12 || r.Last != "Other \u00b7 10 items" {
		t.Errorf("12 plus a 9-item roll-up: Other should count 1 folded + 9 rolled up, got %+v", r)
	}
	if r := res["f"]; r.N != 4 || r.Fold != 0 || r.Last != "4 tiny items" || r.FoldKids != 0 {
		t.Errorf("a roll-up that lists nothing is one plain, non-openable tiny-items tile, got %+v", r)
	}
	tpl := diskmap.Template()
	for _, bad := range []string{"LEVELS", "function place(", "sunburst"} {
		if strings.Contains(tpl, bad) {
			t.Errorf("template still has nested-treemap code %q", bad)
		}
	}
}

// Every tile colour, in both light and dark mode, in the ink ramp and
// in every group hue, gives its text at least WCAG AA contrast (4.5:1), for the
// main text and for the muted percent text.
func TestMapTileTextIsReadable(t *testing.T) {
	driver := `const h=require(process.argv[2]);
const bad=[];let worst=99,count=0;
function parse(s){return s.match(/\d+/g).map(Number);}
function check(tag,tone){
  count++;
  const bg=parse(tone.bg),fg=parse(tone.fg),mu=parse(tone.mute);
  const c1=h.contrast(bg,fg),c2=h.contrast(bg,mu);
  worst=Math.min(worst,c1,c2);
  if(c1<4.5||c2<4.5)bad.push(tag+" "+tone.bg+" "+c1.toFixed(2)+" "+c2.toFixed(2));
}
for(const dark of [false,true]){
  for(let i=0;i<=40;i++){
    const t=i/40;
    check("ink"+dark+t,h.inkTone(t,dark));
    for(const hue of [208,158,24,236,282,44,340,2,92,215,198,262,26,239,338,172,38,6,220])for(const sm of [1,0.2])check("hue"+hue+dark+t,h.hueTone(hue,sm,t,dark));
  }
}
process.stdout.write(JSON.stringify({bad:bad.slice(0,5),worst:worst,count:count}));
`
	var res struct {
		Bad   []string
		Worst float64
		Count int
	}
	if err := json.Unmarshal(nodeRun(t, driver), &res); err != nil {
		t.Fatal(err)
	}
	if res.Count < 500 {
		t.Fatalf("only %d tones checked", res.Count)
	}
	if len(res.Bad) > 0 {
		t.Fatalf("tiles below AA (worst %.2f): %v", res.Worst, res.Bad)
	}
}

// The redesigned page keeps its guarantees: segmented tabs, both views,
// hero line, dark mode, reduced motion, keyboard access and no external URLs.
func TestMapPageShape(t *testing.T) {
	tpl := diskmap.Template()
	for _, want := range []string{
		"MAXTILES=12", "role=\"tablist\"", "Everything", "By type", "function buildTypeTree(",
		"safe to clear", "to review", "prefers-color-scheme", "prefers-reduced-motion",
		"tabindex=\"0\"", ":focus-visible", "Esc or Backspace", "Open in Everything",
	} {
		if !strings.Contains(tpl, want) {
			t.Errorf("template missing %q", want)
		}
	}
	for _, bad := range []string{"http://", "https://", "//cdn", "<link ", "<img "} {
		if strings.Contains(stripFavicon(tpl), bad) {
			t.Errorf("template must stay offline, found %q", bad)
		}
	}
}
