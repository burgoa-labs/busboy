package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/render"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// sideFx records what the map screen asked the system to do. No test opens a
// browser, a Finder window or the real clipboard.
type sideFx struct{ opened, revealed, clip []string }

func stubFx(t *testing.T) *sideFx {
	fx := &sideFx{}
	o, r, c, cr, tty := openTarget, revealTarget, copyText, canReveal, mapTTY
	openTarget = func(p string) error { fx.opened = append(fx.opened, p); return nil }
	revealTarget = func(p string) error { fx.revealed = append(fx.revealed, p); return nil }
	copyText = func(s string) error { fx.clip = append(fx.clip, s); return nil }
	canReveal = true
	t.Cleanup(func() { openTarget, revealTarget, copyText, canReveal, mapTTY = o, r, c, cr, tty })
	return fx
}

func mapFixture(t *testing.T) (*testfix.Fix, *diskmap.Map) {
	f := testfix.New(t)
	for rel, n := range map[string]int{"code/big/blob.bin": 3 << 20, "code/small/a.bin": 1 << 20, "Documents/doc.bin": 2 << 20} {
		p := filepath.Join(f.Home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, bytes.Repeat([]byte{7}, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opt := diskmap.DefaultOptions()
	opt.Config = config.Default()
	m, err := diskmap.Build(context.Background(), f.Home, opt)
	if err != nil {
		t.Fatal(err)
	}
	return f, m
}

func tileIndex(t *testing.T, v *treeView, name string) int {
	for i, tl := range v.tiles {
		if tl.Name == name {
			return i
		}
	}
	t.Fatalf("no tile %q", name)
	return -1
}

func TestMapPipedPrintsTextAndPathNeverOpens(t *testing.T) {
	fx := stubFx(t)
	f, _ := mapFixture(t)
	mapTTY = func(io.Writer) bool { return false }
	var so, se bytes.Buffer
	if code := run([]string{"map", f.Home, "--no-scan"}, &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if len(fx.opened) != 0 {
		t.Fatalf("map must not open the browser by default: %v", fx.opened)
	}
	out := so.String()
	first := strings.SplitN(out, "\n", 2)[0]
	if !strings.HasPrefix(first, filepath.Join(f.Home, ".busboy", "maps")) || !strings.HasSuffix(first, ".html") {
		t.Fatalf("first line should be the page path: %q", first)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "code/") || !strings.Contains(out, "Documents/") || strings.Contains(out, "\x1b") {
		t.Fatalf("want a plain text treemap:\n%s", out)
	}
}

func TestMapOpenFlagKeepsOldBehaviour(t *testing.T) {
	fx := stubFx(t)
	f, _ := mapFixture(t)
	var so, se bytes.Buffer
	if code := run([]string{"map", f.Home, "--no-scan", "--open"}, &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if len(fx.opened) != 1 || !strings.HasPrefix(so.String(), fx.opened[0]+"\n") {
		t.Fatalf("--open should open the written page once: %v / %q", fx.opened, so.String())
	}
}

func TestMapScreenOpenShareReveal(t *testing.T) {
	fx := stubFx(t)
	f, m := mapFixture(t)
	v := newTreeView(m)
	v.act = newMapShare(m, true)
	v.act.now = func() time.Time { return time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC) }
	fr := v.frame(100, 30)
	for _, w := range []string{"busboy map", "open in browser", "share", "quit"} {
		if !strings.Contains(fr, w) {
			t.Fatalf("frame missing %q", w)
		}
	}
	for _, k := range []string{"\x1b[B", "\x1b[C", "\x1b[A", "\x1b"} {
		v.key(k)
		v.frame(100, 30)
	}
	if len(fx.opened) != 0 {
		t.Fatal("moving around must not open anything")
	}
	v.sel = tileIndex(t, v, "code")
	v.key("\r")
	v.frame(100, 30)
	if v.cur().Path != filepath.Join(f.Home, "code") {
		t.Fatalf("did not drill into code: %s", v.cur().Path)
	}
	// o: the page opens at the folder we are in
	v.key("o")
	if len(fx.opened) != 1 || !strings.HasPrefix(fx.opened[0], filepath.Join(f.Home, ".busboy", "maps")) {
		t.Fatalf("o should open one page in ~/.busboy/maps: %v", fx.opened)
	}
	page, _ := os.ReadFile(fx.opened[0])
	if !strings.Contains(string(page), "\"start\":\""+filepath.Join(f.Home, "code")+"\"") {
		t.Fatal("page should start at the drilled folder")
	}
	// s then p: PNG of this view in ~/.busboy/share
	v.key("s")
	if fr := plainText(v.frame(100, 30)); !strings.Contains(fr, "Copy for an agent") || !strings.Contains(fr, "HTML for a friend") || !strings.Contains(fr, "PNG image") {
		t.Fatal("share menu not drawn")
	}
	v.key("p")
	share := filepath.Join(f.Home, ".busboy", "share")
	png := v.act.last
	if !strings.HasPrefix(png, share) || !strings.HasSuffix(png, ".png") {
		t.Fatalf("png path %q", png)
	}
	if b, _ := os.ReadFile(png); !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Fatal("not a PNG")
	}
	if !strings.Contains(v.frame(100, 30), "Saved PNG") || !strings.Contains(v.act.msg, "~/.busboy/share/") {
		t.Fatalf("the path should be shown: %q", v.act.msg)
	}
	v.key("r")
	if len(fx.revealed) != 1 || fx.revealed[0] != png {
		t.Fatalf("r should reveal the last file: %v", fx.revealed)
	}
	// s then h: HTML for a friend, home redacted, opening at the same folder
	v.key("s")
	v.key("h")
	html := v.act.last
	b, err := os.ReadFile(html)
	if err != nil || !strings.HasPrefix(html, share) {
		t.Fatalf("html %q: %v", html, err)
	}
	if strings.Contains(string(b), f.Home) || !strings.Contains(string(b), "\"start\":\"~/code\"") || strings.Contains(strings.ToLower(string(b)), "http") {
		t.Fatal("shared HTML must show home as ~, start at ~/code and stay offline")
	}
	// q in the menu closes it; q outside quits
	v.key("s")
	if v.key("q") || v.act.menu {
		t.Fatal("q in the share menu should only close it")
	}
	if !v.key("q") {
		t.Fatal("q should quit")
	}
	if len(v.act.saved) != 3 || len(fx.opened) != 1 {
		t.Fatalf("saved %v opened %v", v.act.saved, fx.opened)
	}
}

func TestMapCopyForAgentSummary(t *testing.T) {
	fx := stubFx(t)
	f, m := mapFixture(t)
	v := newTreeView(m)
	v.act = newMapShare(m, true)
	v.frame(100, 30)
	v.key("s")
	v.key("c")
	if len(fx.clip) != 1 {
		t.Fatalf("clipboard writes: %d", len(fx.clip))
	}
	s := fx.clip[0]
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if !strings.HasPrefix(lines[0], "## busboy map: ~ (") || !strings.HasPrefix(lines[1], "Biggest items") {
		t.Fatalf("header:\n%s", s)
	}
	if !strings.Contains(s, "- ") || !strings.Contains(s, "~/code/") || !strings.Contains(s, "%)") {
		t.Fatalf("items:\n%s", s)
	}
	if !strings.Contains(s, "Treemap image: ~/.busboy/share/map-home-") || !strings.Contains(s, "Nothing was moved") {
		t.Fatalf("footer:\n%s", s)
	}
	if strings.Contains(s, f.Home) || len(lines) > 16 {
		t.Fatalf("summary must be short and redacted:\n%s", s)
	}
	if _, err := os.Stat(v.act.last); err != nil || !strings.HasSuffix(v.act.last, ".png") {
		t.Fatal("copy for an agent should save the PNG it names")
	}
	// the format itself, with verdicts
	n := &diskmap.Node{Name: "x", Path: filepath.Join(f.Home, "x"), Kind: "dir", Size: 10e9, Children: []*diskmap.Node{
		{Name: "cache", Path: filepath.Join(f.Home, "x", "cache"), Kind: "dir", Size: 6e9, Verdict: "removable"},
		{Name: "wt", Path: filepath.Join(f.Home, "x", "wt"), Kind: "dir", Size: 4e9, Verdict: "review"}}}
	got := agentSummary(n, filepath.Join(f.Home, ".busboy", "share", "p.png"), time.Date(2026, 1, 5, 10, 5, 0, 0, time.UTC))
	want := "## busboy map: ~/x (10.0 GB)\n" +
		"Biggest items (read-only snapshot, 2026-01-05 10:05):\n" +
		"- 6.0 GB (60%) ~/x/cache/ · safe to clear\n" +
		"- 4.0 GB (40%) ~/x/wt/ · review\n" +
		"busboy marks 6.0 GB here as safe to clear and 4.0 GB to review.\n" +
		"Treemap image: ~/.busboy/share/p.png\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("summary format:\n%s\nwant prefix:\n%s", got, want)
	}
}

func TestMapExportFlagsRedactAndNeverOverwrite(t *testing.T) {
	fx := stubFx(t)
	f, _ := mapFixture(t)
	png, html := filepath.Join(f.Root, "out", "m.png"), filepath.Join(f.Root, "out", "m.html")
	var so, se bytes.Buffer
	if code := run([]string{"map", f.Home, "--no-scan", "--png", png, "--html", html}, &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if so.String() != png+"\n"+html+"\n" || len(fx.opened) != 0 {
		t.Fatalf("stdout %q opened %v", so.String(), fx.opened)
	}
	if b, _ := os.ReadFile(png); !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Fatal("not a PNG")
	}
	b, _ := os.ReadFile(html)
	if strings.Contains(string(b), f.Home) || !strings.Contains(string(b), "\"root\":\"~\"") {
		t.Fatal("--html must show home as ~")
	}
	if entries, _ := os.ReadDir(filepath.Join(f.Home, ".busboy", "maps")); len(entries) != 0 {
		t.Fatal("exports should not also write the default page")
	}
	if code := run([]string{"map", f.Home, "--no-scan", "--html", html}, &so, &se); code == 0 {
		t.Fatal("must refuse to overwrite")
	}
	full := filepath.Join(f.Root, "out", "full.html")
	run([]string{"map", f.Home, "--no-scan", "--html", full, "--no-redact"}, &so, &se)
	if b, _ := os.ReadFile(full); !strings.Contains(string(b), f.Home) {
		t.Fatal("--no-redact should keep full paths")
	}
}

func TestMapMouseBarMenuAndTiles(t *testing.T) {
	stubFx(t)
	f, m := mapFixture(t)
	v := newTreeView(m)
	v.act = newMapShare(m, true)
	v.frame(100, 30)
	click := func(col, row int) bool { return v.key(fmt.Sprintf("\x1b[<0;%d;%dM", col, row)) }
	var sHit barHit
	for _, h := range v.act.bar {
		if h.key == "s" {
			sHit = h
		}
	}
	if sHit.x1 == 0 {
		t.Fatal("no share button on the bar")
	}
	click(sHit.x0+1, 30)
	if !v.act.menu {
		t.Fatal("clicking share should open the menu")
	}
	v.frame(100, 30)
	row := -1
	for r, k := range v.act.menuRows {
		if k == "p" {
			row = r
		}
	}
	click(6, row)
	if v.act.menu || !strings.HasSuffix(v.act.last, ".png") {
		t.Fatal("clicking PNG should save it")
	}
	v.frame(100, 30)
	i := tileIndex(t, v, "code")
	r := v.rects[i]
	click(r[0]+2, r[1]+3+1)
	if v.cur().Path != filepath.Join(f.Home, "code") {
		t.Fatalf("clicking a folder tile should open it, at %s", v.cur().Path)
	}
	v.frame(100, 30)
	for _, h := range v.act.bar {
		if h.key == "q" && !click(h.x0+1, 30) {
			t.Fatal("clicking quit should quit")
		}
	}
	if click(1, 1) {
		t.Fatal("a click on the header does nothing")
	}
}

func TestMapRedactHomeOnlyMatchesTheHomeFolder(t *testing.T) {
	f := testfix.New(t)
	h := f.Home
	got := newShareRedactor().text(h + "/a \"" + h + "\" " + h + "x " + h)
	if got != "~/a \"~\" "+h+"x ~" {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(diskmap.Template(), "#path=") || !strings.Contains(diskmap.Template(), "D.start") {
		t.Fatal("page should support #path= deep links and a start folder")
	}
}

func TestMapShareRedactsFakeUsername(t *testing.T) {
	fx := stubFx(t)
	testfix.New(t)
	const user = "fakealice"
	const home = "/Users/" + user
	const encoded = "-Users-" + user + "-code-app"
	const filename = user + "-" + user + ".jpg"
	const external = "/Volumes/shared/" + user + "/" + user
	r := shareRedactorFor(home, user)
	root := &diskmap.Node{Name: user, Path: home, Kind: "dir", Size: 1 << 24, Children: []*diskmap.Node{
		{Name: encoded, Path: home + "/.claude/projects/" + encoded, Kind: "dir", Size: 1 << 23},
		{Name: user, Path: external, Kind: "dir", Size: 1 << 23, Verdict: "keep"},
		{Name: filename, Path: home + "/Downloads/" + filename, Kind: "file", Size: 1 << 22},
	}}
	m := &diskmap.Map{Root: home, Tree: root, Storage: map[string]any{"paths": []string{external}, "bytes": int64(1<<53 + 1)}}
	b, err := r.html(m, external)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(user)) {
		t.Fatal("HTML contains the fake username")
	}
	data := regexp.MustCompile(`<script[^>]*id="data"[^>]*>([^<]+)</script>`).FindSubmatch(b)
	if data == nil {
		t.Fatal("HTML is missing its JSON payload")
	}
	var got diskmap.Map
	if err := json.Unmarshal(data[1], &got); err != nil {
		t.Fatal(err)
	}
	if got.Root != "~" || got.Tree.Name != "~" || got.Tree.Path != "~" ||
		got.Start != "/Volumes/shared/<user>/<user>" || got.Tree.Children[1].Name != "<user>" ||
		got.Tree.Children[1].Path != got.Start || got.Tree.Children[1].Verdict != "keep" ||
		got.Tree.Children[2].Name != "<user>-<user>.jpg" ||
		got.Tree.Children[0].Name != "-<user>-code-app" || got.Tree.Children[0].Path != "~/.claude/projects/-<user>-code-app" ||
		!bytes.Contains(data[1], []byte("9007199254740993")) {
		t.Fatalf("unexpected redacted tree or numeric value: %s", data[1])
	}

	a := newMapShare(m, true)
	a.redactor = r
	png, err := a.savePNG(root)
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(png)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(image, render.Level(got.Tree, 12)) || bytes.Equal(image, render.Level(root, 12)) {
		t.Fatal("shared PNG should render the redacted tree")
	}
	for _, share := range []func() (string, error){
		func() (string, error) { return a.savePNG(root.Children[0]) },
		func() (string, error) { return a.saveHTML(root.Children[0], external) },
	} {
		path, err := share()
		if err != nil || strings.Contains(filepath.Base(path), user) {
			t.Fatalf("share filename %q: %v", path, err)
		}
	}
	summary, _, err := a.copyForAgent(root)
	if err != nil || len(fx.clip) != 1 || fx.clip[0] != summary || strings.Contains(summary, user) ||
		!strings.Contains(summary, "## busboy map: ~ (") || !strings.Contains(summary, "/Volumes/shared/<user>/<user>/") ||
		!strings.Contains(summary, "~/.claude/projects/-<user>-code-app/") {
		t.Fatalf("unexpected share summary: %v\n%s", err, summary)
	}
	if root.Name != user || root.Path != home || m.Start != "" {
		t.Fatal("export mutated the source map")
	}
}

func TestMapSharePreservesCommonWords(t *testing.T) {
	for _, user := range []string{"keep", "dir"} {
		home := "/Users/" + user
		r := shareRedactorFor(home, user)
		v := map[string]any{"name": user, "path": "/outside/" + user + "/" + user, "kind": "dir",
			"verdict": "keep", "label": user, "message": "keep " + home + "/file"}
		r.value("", v)
		if v["name"] != "<user>" || v["path"] != "/outside/<user>/<user>" || v["verdict"] != "keep" ||
			v["kind"] != "dir" || v["label"] != user || v["message"] != "keep ~/file" {
			t.Errorf("redactor for %q: %v", user, v)
		}
	}
}

func TestMapMCPMapImageAndDepth(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	d := fakeDeps(t, dir)
	var gotDepth int
	lv := d.level
	d.level = func(ctx context.Context, p string, depth int) (*diskmap.Map, error) {
		gotDepth = depth
		m, err := lv(ctx, p, depth)
		m.Tree.Children[1].Children = []*diskmap.Node{{Name: "node_modules", Path: filepath.Join(dir, "wt", "node_modules"), Kind: "dir", Size: 15e8}}
		return m, err
	}
	ss, err := newMCPServer(d).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "map", Arguments: map[string]any{"path": dir, "depth": 2}})
	if err != nil || res.IsError || len(res.Content) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	txt := res.Content[0].(*mcp.TextContent).Text
	if gotDepth != 2 || !strings.Contains(txt, "Inside wt/") || !strings.Contains(txt, "node_modules/") || !strings.Contains(txt, "Drill in") {
		t.Fatalf("depth %d text:\n%s", gotDepth, txt)
	}
	if img, ok := res.Content[1].(*mcp.ImageContent); !ok || !bytes.HasPrefix(img.Data, []byte("\x89PNG")) {
		t.Fatal("map must return the treemap PNG as an image block")
	}
}

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// plainText drops colour codes so tests can read a frame as text.
func plainText(s string) string { return ansiRE.ReplaceAllString(s, "") }
