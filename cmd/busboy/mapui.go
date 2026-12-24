package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/render"
)

// Side effects the map screen can cause. Tests stub all of them, so no test
// ever opens a browser, a Finder window or touches the clipboard.
var (
	openTarget = func(path string) error {
		if runtime.GOOS != "darwin" {
			return errors.New("can't open a browser here; open " + path + " yourself")
		}
		_, err := (core.RealRunner{}).Run(context.Background(), "", "open", path)
		return err
	}
	revealTarget = func(path string) error {
		if runtime.GOOS != "darwin" {
			return errors.New("reveal in Finder works on macOS only")
		}
		_, err := (core.RealRunner{}).Run(context.Background(), "", "open", "-R", path)
		return err
	}
	copyText = func(s string) error {
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(s)
		return cmd.Run()
	}
	canReveal = runtime.GOOS == "darwin"
	// mapTTY reports whether busboy map may open its interactive screen.
	mapTTY = func(stdout io.Writer) bool { return fancy(stdout) && isTTY(os.Stdin) }
)

// barHit is a clickable span of a screen row: columns [x0, x1), 1-based.
type barHit struct {
	x0, x1 int
	key    string
}

// mapShare is the action layer busboy map adds on top of the tree view:
// open in the browser, share (PNG, HTML for a friend, copy for an agent).
type mapShare struct {
	m        *diskmap.Map
	redactor shareRedactor
	menu     bool
	msg      string
	isErr    bool
	last     string   // last file written, for r (reveal)
	saved    []string // every file written, printed on quit
	bar      []barHit
	menuRows map[int]string // screen row -> key
	now      func() time.Time
	items    []core.Item // the scan the map was drawn from; nil with --no-scan (no moves)
	live     *liveServer // the 127.0.0.1 page, started by o when items are known
	mover    *mapMover   // d in the terminal map
	confirm  *rmPrompt   // open typed confirmation for d
}

func newMapShare(m *diskmap.Map, redact bool) *mapShare {
	a := &mapShare{m: m, now: time.Now}
	if redact {
		a.redactor = newShareRedactor()
	}
	return a
}

func busboyDir(sub string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".busboy", sub)
}

// slugFor makes a short file-name part from a folder name.
func slugFor(n *diskmap.Node) string {
	name := n.Name
	if home, _ := os.UserHomeDir(); n.Path == "~" || home != "" && n.Path == home {
		name = "home"
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = "map"
	}
	return s
}

// writeNew writes dir/base-<time>[-N]ext and never overwrites a file. An
// existing folder (map exports) keeps whatever modes the user gave it.
func writeNew(dir, base, ext string, now time.Time, data []byte) (string, error) {
	return writeNewFile(dir, base, ext, now, data, 0o755, 0o644, false)
}

// writeNewMode is writeNew with the folder's and the file's modes, for
// private output (bb report's saved reports): the folder, if it already
// exists, loses any permission dirMode doesn't grant. A symlink is never
// followed for that: its target's modes are left alone.
func writeNewMode(dir, base, ext string, now time.Time, data []byte, dirMode, fileMode os.FileMode) (string, error) {
	return writeNewFile(dir, base, ext, now, data, dirMode, fileMode, true)
}

func writeNewFile(dir, base, ext string, now time.Time, data []byte, dirMode, fileMode os.FileMode, tighten bool) (string, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", err
	}
	// an existing folder is only ever tightened, never opened up
	if fi, err := os.Lstat(dir); err != nil {
		return "", err
	} else if tighten && fi.IsDir() && fi.Mode().Perm()&^dirMode != 0 {
		if err := os.Chmod(dir, fi.Mode().Perm()&dirMode); err != nil {
			return "", err
		}
	}
	stem := filepath.Join(dir, base+"-"+now.Format("20060102-150405"))
	for i := 1; i < 100; i++ {
		p := stem + ext
		if i > 1 {
			p = stem + "-" + strconv.Itoa(i) + ext
		}
		// A generated name never replaces anything, even under --force:
		// a collision takes the next suffix.
		err := core.PublishFile(p, data, fileMode, false)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("too many files with the same name in " + dir)
}

// writeExact writes path and refuses to overwrite an existing file or
// write through a symlink; mapForce (map --force) replaces a regular file.
func writeExact(path string, data []byte) error {
	return writeExactMode(path, data, 0o644)
}

// mapForce is map --force for this run.
var mapForce bool

func writeExactMode(path string, data []byte, mode os.FileMode) error {
	return core.PublishFile(path, data, mode, mapForce)
}

// shareRedactor hides home paths and account names in shared maps.
type shareRedactor struct {
	homes   []string
	home    *regexp.Regexp
	names   map[string]bool
	element *regexp.Regexp
	token   *regexp.Regexp
	encoded *regexp.Regexp
}

func newShareRedactor() shareRedactor {
	home, _ := os.UserHomeDir()
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	return shareRedactorFor(home, username)
}

func shareRedactorFor(home, username string) shareRedactor {
	home = filepath.Clean(home)
	if !filepath.IsAbs(home) || home == "/" {
		return shareRedactor{}
	}
	alt := core.Canonical(home)
	const end = `([/"'\s<)>\\]|$)`
	r := shareRedactor{
		homes: []string{home, alt},
		home:  regexp.MustCompile("(?m)(^|[\\s\"'(<>=])(?:" + regexp.QuoteMeta(home) + "|" + regexp.QuoteMeta(alt) + ")" + end),
		names: map[string]bool{filepath.Base(home): true, filepath.Base(alt): true},
	}
	if username != "" && username != "~" && !strings.Contains(username, "/") {
		r.names[username] = true
	}
	var names []string
	for n := range r.names {
		names = append(names, regexp.QuoteMeta(n))
	}
	account := "(?i:" + strings.Join(names, "|") + ")"
	r.element = regexp.MustCompile("/" + account + end)
	// Share filenames and tiles can include the username in names such as
	// account-photo.jpg or app-account.log.
	r.token = regexp.MustCompile("(^|[-_. ])" + account + "([-_. ]|$)")
	// Claude Code encodes slashes and dots in the home path as dashes.
	encode := strings.NewReplacer("/", "-", ".", "-")
	var prefixes []string
	for _, h := range []string{home, alt} {
		prefixes = append(prefixes, regexp.QuoteMeta(encode.Replace(h)))
	}
	r.encoded = regexp.MustCompile("(?:" + strings.Join(prefixes, "|") + ")([-/\"'\\s<)>\\\\]|$)")
	return r
}

// text redacts paths embedded in messages while preserving ordinary words.
func (r shareRedactor) text(s string) string {
	if r.home == nil {
		return s
	}
	for {
		t := r.home.ReplaceAllString(s, "${1}~${2}")
		t = r.encoded.ReplaceAllString(t, "-<user>${1}")
		t = r.element.ReplaceAllString(t, "/<user>${1}")
		if t == s {
			return s
		}
		s = t
	}
}

func (r shareRedactor) path(s string) string {
	if r.home == nil {
		return s
	}
	for _, home := range r.homes {
		if rest, ok := strings.CutPrefix(s, home); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			s = "~" + rest
			break
		}
	}
	parts := strings.Split(s, "/")
	for i, p := range parts {
		if r.names[p] {
			parts[i] = "<user>"
			continue
		}
		p = r.encoded.ReplaceAllString(p, "-<user>${1}")
		for {
			next := r.token.ReplaceAllString(p, "${1}<user>${2}")
			if next == p {
				break
			}
			p = next
		}
		parts[i] = p
	}
	return strings.Join(parts, "/")
}

func (r shareRedactor) value(key string, v any) any {
	switch x := v.(type) {
	case string:
		switch key {
		case "name", "path", "root", "start", "holding", "mount", "busboy_root", "paths":
			return r.path(x)
		default:
			return r.text(x)
		}
	case []any:
		for i := range x {
			x[i] = r.value(key, x[i])
		}
	case map[string]any:
		for k, val := range x {
			x[k] = r.value(k, val)
		}
	}
	return v
}

// node copies a tree for a shared PNG or clipboard summary.
func (r shareRedactor) node(n *diskmap.Node) *diskmap.Node {
	if n == nil || r.home == nil {
		return n
	}
	c := *n
	c.Name, c.Path, c.Label = r.path(n.Name), r.path(n.Path), r.text(n.Label)
	if c.Path == "~" {
		c.Name = "~"
	}
	c.Children = make([]*diskmap.Node, len(n.Children))
	for i, ch := range n.Children {
		c.Children[i] = r.node(ch)
	}
	return &c
}

// html renders the offline page opening at start (empty opens Storage).
func (r shareRedactor) html(m *diskmap.Map, start string) ([]byte, error) {
	out := *m
	out.Start = start
	if r.home != nil {
		b, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		b, err = json.Marshal(r.value("", v))
		if err != nil {
			return nil, err
		}
		// Reset the copy so decoding cannot reuse pointers from the original.
		out = diskmap.Map{}
		dec = json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			return nil, err
		}
		if out.Tree != nil && out.Tree.Path == "~" {
			out.Tree.Name = "~"
		}
	}
	var b bytes.Buffer
	if err := diskmap.RenderHTML(&b, &out); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func mapHTML(m *diskmap.Map, start string, redact bool) ([]byte, error) {
	var r shareRedactor
	if redact {
		r = newShareRedactor()
	}
	return r.html(m, start)
}

func sharePNG(n *diskmap.Node, redact bool) []byte {
	if redact {
		n = newShareRedactor().node(n)
	}
	return render.Level(n, 12)
}

func (a *mapShare) savePNG(n *diskmap.Node) (string, error) {
	n = a.redactor.node(n)
	return writeNew(busboyDir("share"), "map-"+slugFor(n), ".png", a.now(), render.Level(n, 12))
}

func (a *mapShare) saveHTML(n *diskmap.Node, start string) (string, error) {
	b, err := a.redactor.html(a.m, start)
	if err != nil {
		return "", err
	}
	name := *n
	name.Name, name.Path = a.redactor.path(n.Name), a.redactor.path(n.Path)
	return writeNew(busboyDir("share"), "map-"+slugFor(&name), ".html", a.now(), b)
}

// copyForAgent saves a PNG of the view and puts a short summary on the clipboard.
func (a *mapShare) copyForAgent(n *diskmap.Node) (string, string, error) {
	png, err := a.savePNG(n)
	if err != nil {
		return "", "", err
	}
	imagePath := filepath.Join(a.redactor.path(filepath.Dir(png)), filepath.Base(png))
	s := agentSummary(a.redactor.node(n), imagePath, a.now())
	return s, png, copyText(s)
}

// openBrowser writes the full local page (not redacted: it stays on this Mac)
// opening at start, then opens it.
func (a *mapShare) openBrowser(start string) (string, error) {
	b, err := mapHTML(a.m, start, false)
	if err != nil {
		return "", err
	}
	p, err := writeNew(busboyDir("maps"), "map", ".html", a.now(), b)
	if err != nil {
		return "", err
	}
	return p, openTarget(p)
}

func nodeTitle(n *diskmap.Node) string {
	if n.Path == "" || n.Kind == "fold" {
		if n.Label != "" {
			return n.Label
		}
		return n.Name
	}
	return chart.ShortHome(n.Path)
}

// verdictBytes adds up what busboy marked safe to clear or review under n.
func verdictBytes(n *diskmap.Node) (rem, rev int64) {
	switch n.Verdict {
	case "removable":
		return n.Size, 0
	case "review":
		return 0, n.Size
	}
	for _, c := range n.Children {
		a, b := verdictBytes(c)
		rem, rev = rem+a, rev+b
	}
	return rem, rev
}

// agentSummary is the compact markdown "Copy for an agent" puts on the clipboard.
func agentSummary(n *diskmap.Node, png string, at time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## busboy map: %s (%s)\n", nodeTitle(n), i18n.Size("en", n.Size))
	b.WriteString("Biggest items (read-only snapshot, " + at.Format("2006-01-02 15:04") + "):\n")
	for _, t := range diskmap.LevelTiles(n.Children, 10, n.Kind == "fold") {
		name := t.Name
		if t.Path != "" && t.Kind != "fold" {
			name = chart.ShortHome(t.Path)
		}
		if t.Kind == "dir" {
			name += "/"
		}
		line := fmt.Sprintf("- %s (%s) %s", i18n.Size("en", t.Size), pct(t.Size, n.Size), name)
		switch t.Verdict {
		case "removable":
			line += " · safe to clear"
		case "review":
			line += " · review"
		}
		b.WriteString(line + "\n")
	}
	if rem, rev := verdictBytes(n); rem+rev > 0 {
		fmt.Fprintf(&b, "busboy marks %s here as safe to clear and %s to review.\n", i18n.Size("en", rem), i18n.Size("en", rev))
	}
	fmt.Fprintf(&b, "Treemap image: %s\n", chart.ShortHome(png))
	b.WriteString("Nothing was moved. Drill in with: busboy map <folder>, or the busboy MCP tool map with {\"path\": \"<folder>\"}.\n")
	return b.String()
}

// ---- the map screen: keys, mouse, bar and share menu ----

func (v *treeView) title() string {
	if v.act != nil {
		return "busboy map"
	}
	return "busboy tree"
}

// startPath is the folder the browser page should open at: the deepest real
// folder on the drill path.
func (v *treeView) startPath() string {
	for i := len(v.stack) - 1; i >= 0; i-- {
		if n := v.stack[i]; n.Path != "" && n.Kind != "fold" {
			return n.Path
		}
	}
	return v.m.Root
}

// mapKey handles the map screen's own keys and reports whether k was used.
func (v *treeView) mapKey(k string) bool {
	a := v.act
	if a.confirm != nil {
		v.promptKey(k)
		return true
	}
	if a.menu {
		switch k {
		case "p", "1":
			a.menu = false
			v.doShare("png")
		case "h", "2":
			a.menu = false
			v.doShare("html")
		case "c", "3":
			a.menu = false
			v.doShare("copy")
		case "\x03":
			return false
		default: // esc, q, s or anything else closes the menu
			a.menu = false
		}
		return true
	}
	switch k {
	case "o":
		v.doShare("open")
		return true
	case "d":
		v.startRemove()
		return true
	case "s":
		a.menu, a.msg = true, ""
		return true
	case "r":
		if a.last != "" && canReveal {
			if err := revealTarget(a.last); err != nil {
				a.msg, a.isErr = "✗ "+err.Error(), true
			}
			return true
		}
	}
	a.msg = ""
	return false
}

// mouseKey turns an SGR mouse report into the key it stands for ("" = ignore).
func (v *treeView) mouseKey(k string) string {
	btn, col, row, press, ok := parseSGR(k)
	if !ok || !press || btn != 0 {
		return ""
	}
	a := v.act
	if row == v.lastH {
		for _, h := range a.bar {
			if col >= h.x0 && col < h.x1 {
				return h.key
			}
		}
		return ""
	}
	if a.menu {
		if key, ok := a.menuRows[row]; ok {
			return key
		}
		return "\x1b"
	}
	if v.view != 0 {
		return ""
	}
	x, y := col-1, row-v.top-1
	for i, r := range v.rects {
		if i < len(v.tiles) && x >= r[0] && x < r[2] && y >= r[1] && y < r[3] {
			v.sel = i
			return "\r"
		}
	}
	return ""
}

// parseSGR reads ESC [ < button ; col ; row (M press | m release).
func parseSGR(k string) (btn, col, row int, press, ok bool) {
	body := strings.TrimPrefix(k, "\x1b[<")
	if body == k || len(body) < 2 {
		return
	}
	final := body[len(body)-1]
	f := strings.Split(body[:len(body)-1], ";")
	if len(f) != 3 {
		return
	}
	var e1, e2, e3 error
	btn, e1 = strconv.Atoi(f[0])
	col, e2 = strconv.Atoi(f[1])
	row, e3 = strconv.Atoi(f[2])
	if e1 != nil || e2 != nil || e3 != nil {
		return
	}
	return btn, col, row, final == 'M', true
}

func (v *treeView) doShare(kind string) {
	a := v.act
	n := v.cur()
	var p string
	var err error
	switch kind {
	case "open":
		if a.items != nil {
			if a.live == nil {
				a.live, err = startLive(a.m, a.items, "")
			}
			if err == nil {
				err = openTarget(a.live.URL + liveHash(v.startPath()))
			}
			a.msg = "✓ Live map in your browser at " + nodeTitle(v.stack[len(v.stack)-1]) + " · moves work while this screen is open"
			break
		}
		p, err = a.openBrowser(v.startPath())
		a.msg = "✓ Opened in your browser at " + nodeTitle(v.stack[len(v.stack)-1]) + " · " + shortHome(p)
	case "png":
		p, err = a.savePNG(n)
		a.msg = "✓ Saved PNG " + shortHome(p)
	case "html":
		p, err = a.saveHTML(n, v.startPath())
		a.msg = "✓ Saved HTML for a friend " + shortHome(p)
		if a.redactor.home != nil {
			a.msg += " (home shown as ~)"
		}
	case "copy":
		_, p, err = a.copyForAgent(n)
		a.msg = "✓ Copied a summary for your agent · PNG " + shortHome(p)
	}
	a.isErr = false
	if p != "" {
		a.last = p
		a.saved = append(a.saved, p)
	}
	if err != nil {
		a.msg, a.isErr = "✗ "+err.Error(), true
	}
}

// msgLine is the second screen row while a result message is showing.
func (a *mapShare) msgLine(W int) string {
	c := "\x1b[38;2;127;211;155m"
	if a.isErr {
		c = "\x1b[38;2;240;130;110m"
	}
	return c + " " + truncRunes(a.msg, W-2) + "\x1b[0m\x1b[K\n"
}

func truncRunes(s string, w int) string {
	r := []rune(s)
	if w <= 1 || len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}

// bottom is the last screen row: the map's action bar, or the tree's hint.
func (v *treeView) bottom(hint string, W int) string {
	if v.act == nil {
		return "\x1b[48;2;236;238;241m\x1b[38;2;17;17;17m" + padRight(hint, W) + "\x1b[0m"
	}
	return v.act.actionBar(W, v.view == 0)
}

// actionBar draws "o open in browser · s share · q quit" as clickable chips.
func (a *mapShare) actionBar(W int, mapView bool) string {
	type part struct{ label, key string }
	parts := []part{{"open in browser", "o"}, {"share", "s"}}
	if a.items != nil && mapView {
		parts = append(parts, part{"move to holding", "d"})
	}
	if a.last != "" && canReveal {
		parts = append(parts, part{"reveal", "r"})
	}
	parts = append(parts, part{"quit", "q"})
	if a.menu {
		parts = []part{{"PNG", "p"}, {"HTML", "h"}, {"copy for agent", "c"}, {"back", "\x1b"}}
	}
	const light = "\x1b[48;2;236;238;241m"
	a.bar = a.bar[:0]
	var b strings.Builder
	b.WriteString(light + " ")
	col := 2
	for _, p := range parts {
		key := p.key
		if key == "\x1b" {
			key = "esc"
		}
		text := " " + key + " " + p.label + " "
		n := len([]rune(text))
		a.bar = append(a.bar, barHit{col, col + n, p.key})
		// htop style: the key in a dark box, the label on the light bar
		b.WriteString("\x1b[48;2;20;22;26m\x1b[38;2;236;238;241m\x1b[1m " + key + " \x1b[22m" + light + "\x1b[38;2;17;17;17m " + p.label + " ")
		col += n + 1
	}
	hint := " ←↑↓→ move · ⏎/click open folder · esc back"
	if a.menu {
		hint = " share this view"
	} else if !mapView {
		hint = " tab/1 2 3 views"
	}
	room := W - (col - 1)
	if room > 0 {
		b.WriteString("\x1b[38;2;70;74;82m" + padRight(truncRunes(hint, room), room))
	}
	b.WriteString("\x1b[0m")
	return b.String()
}

// overlayMenu draws the share menu over the bottom of the treemap grid.
func (a *mapShare) overlayMenu(grid [][]cell, W int, n *diskmap.Node) {
	home := "home shown as ~"
	if a.redactor.home == nil {
		home = "full paths kept"
	}
	type row struct{ key, label, note string }
	rows := []row{
		{"", "Share " + nodeTitle(n), ""},
		{"p", "PNG image", "saved to ~/.busboy/share"},
		{"h", "HTML for a friend", "one offline file, " + home},
		{"c", "Copy for an agent", "summary + PNG path to the clipboard"},
		{"esc", "back", ""},
	}
	pw := 66
	if pw > W-4 {
		pw = W - 4
	}
	top := len(grid) - len(rows) - 2
	if top < 0 {
		top = 0
	}
	panel := layout.RGB{36, 39, 45}
	fg := layout.RGB{236, 238, 241}
	mute := layout.RGB{154, 161, 171}
	keyc := layout.RGB{120, 200, 255}
	a.menuRows = map[int]string{}
	for i := -1; i <= len(rows); i++ {
		y := top + i
		if y < 0 || y >= len(grid) {
			continue
		}
		for x := 2; x < 2+pw && x < W; x++ {
			grid[y][x] = cell{r: " ", bg: panel, fg: fg}
		}
		if i < 0 || i == len(rows) {
			continue
		}
		r := rows[i]
		x := 4
		put := func(s string, c layout.RGB, bold bool) {
			for _, ch := range s {
				if x >= 2+pw-1 || x >= W {
					return
				}
				grid[y][x] = cell{r: string(ch), bg: panel, fg: c, bold: bold}
				x++
			}
		}
		if r.key == "" {
			put(r.label, fg, true)
			continue
		}
		k := r.key
		put(fmt.Sprintf("%-4s", k), keyc, true)
		put(fmt.Sprintf("%-19s", r.label), fg, true)
		put(r.note, mute, false)
		mk := k
		if k == "esc" {
			mk = "\x1b"
		}
		a.menuRows[y+3] = mk
	}
}

// rmPrompt is the terminal map's typed confirmation for d (move to holding).
type rmPrompt struct {
	node      *diskmap.Node
	typed     string
	deps      bool
	reinstall bool
	// release lets go of the holding lock taken when the prompt opened.
	release func()
	// fits is set by each frame: the whole prompt, the full path included,
	// was on screen. Enter confirms nothing otherwise.
	fits bool
}

// promptText is the message row while the typed confirmation is open.
func (a *mapShare) promptText() string {
	c := a.confirm
	n := c.node
	warn := ""
	if n.Verdict == "review" {
		warn = " NEEDS REVIEW: busboy isn't sure it's safe."
	}
	if c.deps {
		box := "[ ]"
		if c.reinstall {
			box = "[x]"
		}
		warn += " Dependency folder: needs a reinstall later. " + box + " reinstall ok (tab)."
	}
	// The full path, never cut: the frame wraps it over as many rows as it
	// needs (and refuses Enter if it could not show all of it).
	return fmt.Sprintf("Move %s (%s) to holding?%s Type \"%s\": %s▏ · esc cancels", shortHome(n.Path), core.HumanBytes(n.Size), warn, typedPhrase(1), c.typed)
}

// startRemove opens the typed confirmation for the selected tile, if busboy
// would move it at all.
func (v *treeView) startRemove() {
	a := v.act
	if v.view != 0 || v.sel >= len(v.tiles) {
		return
	}
	n := v.tiles[v.sel]
	switch {
	case a.items == nil:
		a.msg, a.isErr = "✗ This map was made without the safety scan (--no-scan), so nothing can be moved from it.", true
	case n.Path == "" || (n.Verdict != "removable" && n.Verdict != "review"):
		why := "it has no verdict of its own"
		if n.Verdict != "" {
			why = "busboy says " + n.Verdict
		}
		a.msg, a.isErr = "✗ d moves only items busboy marks removable or review ("+why+"). Open folders to find them.", true
	default:
		// The holding lock is taken when the prompt opens and kept until
		// it closes, so the move the prompt confirms can't race another busboy.
		release, err := clean.Hold()
		if err != nil {
			if errors.Is(err, clean.ErrLocked) {
				a.msg, a.isErr = "✗ Another busboy is working, so nothing can be moved right now. Try again when it finishes.", true
			} else {
				a.msg, a.isErr = "✗ could not take the busboy lock: "+err.Error(), true
			}
			return
		}
		a.confirm = &rmPrompt{node: n, deps: deps.Is(n.Path), release: release}
		a.msg, a.isErr = a.promptText(), false
	}
}

// promptKey handles a key while the typed confirmation is open.
func (v *treeView) promptKey(k string) {
	a := v.act
	c := a.confirm
	switch k {
	case "\x1b", "\x03":
		c.release()
		a.confirm, a.msg = nil, "Nothing moved."
		return
	case "\x7f", "\b":
		if r := []rune(c.typed); len(r) > 0 {
			c.typed = string(r[:len(r)-1])
		}
	case "\t":
		if c.deps {
			c.reinstall = !c.reinstall
		}
	case "\r", "\n":
		a.confirm = nil
		defer c.release()
		if !typedMatches(c.typed, 1) { // A wrong phrase is a decline
			a.msg, a.isErr = "That didn't match the phrase \""+typedPhrase(1)+"\", so nothing moved.", false
			return
		}
		if !c.fits {
			// What is confirmed must have been read in full.
			a.msg, a.isErr = "✗ The full path did not fit on the screen, so nothing moved. Make the window larger and try again.", true
			return
		}
		if a.mover == nil {
			a.mover = newMapMover(a.items)
		}
		res, err := a.mover.remove([]string{c.node.Path}, c.reinstall)
		switch {
		case err != nil:
			a.msg, a.isErr = "✗ "+err.Error(), true
		case len(res.Refused) > 0:
			a.msg, a.isErr = "✗ Refused: "+res.Refused[0].Why, true
		case !res.OK && len(res.Moved) > 0:
			// partly done: what moved is still in holding, and why it
			// isn't a full success is shown with it
			c.node.Verdict = "held"
			a.msg, a.isErr = fmt.Sprintf("✗ Moved %s (%s) to holding, but: %s · %s undo puts it back", shortHome(c.node.Path), core.HumanBytes(res.Bytes), res.Error, prog()), true
		case !res.OK:
			a.msg, a.isErr = "✗ "+res.Error, true
		default:
			c.node.Verdict = "held"
			a.msg, a.isErr = fmt.Sprintf("✓ Moved %s (%s) to holding (space freed after %s empty) · %s undo puts it back", shortHome(c.node.Path), core.HumanBytes(res.Bytes), prog(), prog()), false
		}
		return
	default:
		if r := []rune(k); len(r) == 1 && r[0] >= ' ' {
			c.typed += k
		}
	}
	a.msg = a.promptText()
}
