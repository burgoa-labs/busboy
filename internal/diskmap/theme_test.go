package diskmap_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/assets/brand"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
)

// 0.7.2: the map page keeps the busboy.sh look (shared stylesheet, pills, Geist)
// but drops the fake macOS window, and colour carries meaning: verdict colours on
// the treemap, one colour per storage and busboy category, light and dark.
func TestPageThemeAndColour(t *testing.T) {
	if urlRe.MatchString(brand.Theme) || strings.Contains(strings.ToLower(brand.Theme), "http") {
		t.Fatalf("theme has an external reference: %q", urlRe.FindString(brand.Theme))
	}
	for _, want := range []string{"--paper:#ffffff", "--ink:#111111", "--line:#e8e8e8", "Geist", "border-radius:999px",
		"--c-system_data:", "--c-macos:", "--c-applications:", "--c-documents:", "--c-developer:", "--c-photos:", "--c-icloud:", "--c-mail:", "--c-messages:",
		"--g-caches:", "--g-dependencies:", "--v-rm:", "--v-rv:", "--v-kp:", "--v-ho:", "--v-nt:"} {
		if !strings.Contains(brand.Theme, want) {
			t.Errorf("theme missing %q", want)
		}
	}
	// every category colour has a dark-mode value (System Data was invisible in dark in 0.7.1)
	dark := brand.Theme[strings.Index(brand.Theme, "prefers-color-scheme:dark"):]
	for _, want := range []string{"--c-system_data:", "--c-macos:", "--g-other:", "--v-nt:"} {
		if !strings.Contains(dark, want) {
			t.Errorf("no dark value for %s", want)
		}
	}
	tpl := diskmap.Template()
	for _, gone := range []string{"bb-win", "bb-bar", "bb-field", "wtitle", "#111111\",macos"} {
		if strings.Contains(tpl, gone) || strings.Contains(brand.Theme, gone) {
			t.Errorf("window chrome or monochrome palette still there: %q", gone)
		}
	}
	for _, want := range []string{"class=\"bb-seg\"", "function stateOf(", "stateTone(", ".t.rv", ".t.kp", ".t.ho", ".t.sel", "catCol(c.id)", "var(--g-", "sw held", "No verdict"} {
		if !strings.Contains(tpl, want) {
			t.Errorf("template missing %q", want)
		}
	}
	root := core.Canonical(t.TempDir())
	put(t, root, "a/b.bin", 4000)
	var buf bytes.Buffer
	if err := diskmap.RenderHTML(&buf, build(t, root, opts())); err != nil {
		t.Fatal(err)
	}
	page := buf.String()
	if strings.Contains(page, "__BUSBOY_THEME__") || !strings.Contains(page, brand.Theme) {
		t.Fatal("theme not inlined in the page")
	}
}

// 0.7.2: static pages (--html, shares) carry no live session, so the page draws
// no Move to holding buttons and makes no requests. Only RenderLiveHTML adds it.
func TestStaticPageIsReadOnly(t *testing.T) {
	root := core.Canonical(t.TempDir())
	put(t, root, "a/b.bin", 4000)
	m := build(t, root, opts())
	var st, lv bytes.Buffer
	if err := diskmap.RenderHTML(&st, m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.String(), `id="live">null<`) || strings.Contains(st.String(), "__BUSBOY_LIVE__") {
		t.Fatal("static page must have an empty (null) live slot")
	}
	if strings.Contains(st.String(), "X-Session-Token\":\"") {
		t.Fatal("static page leaked a token")
	}
	cfg := map[string]any{"api": "/tok/api", "token": "tok<" + "/script>", "actions": true}
	if err := diskmap.RenderLiveHTML(&lv, m, cfg); err != nil {
		t.Fatal(err)
	}
	page := lv.String()
	i := strings.Index(page, `id="live">`) + len(`id="live">`)
	j := i + strings.Index(page[i:], "<"+"/script>")
	var back map[string]any
	if err := json.Unmarshal([]byte(page[i:j]), &back); err != nil || back["token"] != "tok<"+"/script>" || back["actions"] != true {
		t.Fatalf("live config not embedded safely: %v %v", err, back)
	}
}

// 0.7.2: verdict colours (removable green, review amber, keep blue, holding
// violet, no-verdict grey) and the By type hues keep tile text at WCAG AA.
func TestVerdictTonesReadable(t *testing.T) {
	driver := `const h=require(process.argv[2]);
const bad=[];let n=0;
function parse(s){return s.match(/\d+/g).map(Number);}
function check(tag,tone){n++;const bg=parse(tone.bg),c1=h.contrast(bg,parse(tone.fg)),c2=h.contrast(bg,parse(tone.mute));if(c1<4.5||c2<4.5)bad.push(tag+" "+tone.bg+" "+c1.toFixed(2));}
const hues={};
for(const dark of [false,true]){
  for(const st of ["rm","rv","kp","ho","fd","nt"])for(let i=0;i<=20;i++)check(st+dark,h.stateTone(st,i/20,dark));
  for(const k in h.HUE)for(let i=0;i<=20;i++)check(k+dark,h.hueTone(h.HUE[k],k==="other"?0.2:1,i/20,dark));
}
const lm=["rm","rv","kp","ho"].map(s=>h.stateTone(s,0.5,false).bg);
process.stdout.write(JSON.stringify({bad:bad.slice(0,5),n:n,distinct:new Set(lm).size,hues:Object.keys(h.HUE).length}));
`
	var res struct {
		Bad      []string
		N        int
		Distinct int
		Hues     int
	}
	if err := json.Unmarshal(nodeRun(t, driver), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Bad) > 0 || res.N < 400 {
		t.Fatalf("tones below AA or too few checked (%d): %v", res.N, res.Bad)
	}
	if res.Distinct != 4 || res.Hues < 10 {
		t.Fatalf("verdict colours not distinct (%d) or hues missing (%d)", res.Distinct, res.Hues)
	}
}
