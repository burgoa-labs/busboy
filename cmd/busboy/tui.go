package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// treeView is the interactive terminal treemap: one level at a time, the
// same LevelTiles and Squarify code the HTML page mirrors.
type treeView struct {
	m      *diskmap.Map
	stack  []*diskmap.Node
	sel    int
	tiles  []*diskmap.Node
	rects  [][4]int // x0, y0, x1, y1 in cells (inclusive start, exclusive end)
	view   int      // 0 Everything, 1 Storage, 2 By type
	scroll int
	mu     sync.Mutex
	st     *storage.Report
	ready  chan struct{}
	act    *mapShare // busboy map: open in browser and share; nil for busboy tree
	lastH  int       // height of the last frame (the action bar is row lastH)
	// rows, when above 0, is the treemap height (--rows): the interactive
	// view uses it when the terminal is taller.
	rows int
	// warn, when set, is shown on every frame while the view is open (a
	// partial walk or scan), not only after it closes.
	warn string
	// top is how many rows are above the treemap in the last frame (the
	// title, the warning and the message rows), for mouse clicks.
	top int
}

// wrapRunes cuts s into lines of at most w runes.
func wrapRunes(s string, w int) []string {
	if w < 8 {
		w = 8
	}
	r := []rune(s)
	var out []string
	for len(r) > w {
		cut := w
		for i := w; i > w/2; i-- { // prefer a break at a space
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, string(r[:cut]))
		r = r[cut:]
		for len(r) > 0 && r[0] == ' ' {
			r = r[1:]
		}
	}
	return append(out, string(r))
}

// warnLines is the partial warning, at most two rows.
func (v *treeView) warnLines(W int) []string {
	if v.warn == "" {
		return nil
	}
	ls := wrapRunes("⚠ Partial: "+v.warn+". Sizes and verdicts may be missing items.", W-2)
	if len(ls) > 2 {
		ls = ls[:2]
		ls[1] = truncRunes(ls[1]+" …", W-2)
	}
	return ls
}

var viewNames = []string{"Everything", "Storage", "By type"}

// setStorage hands the view its storage numbers once they are read.
func (v *treeView) setStorage(st *storage.Report) {
	v.mu.Lock()
	v.st = st
	v.mu.Unlock()
	select {
	case v.ready <- struct{}{}:
	default:
	}
}

func (v *treeView) tabs() string {
	var b strings.Builder
	for i, n := range viewNames {
		if i == v.view {
			b.WriteString("\x1b[7m " + fmt.Sprint(i+1) + " " + n + " \x1b[0m")
		} else {
			b.WriteString("\x1b[2m " + fmt.Sprint(i+1) + " " + n + " \x1b[0m")
		}
	}
	return b.String()
}

// textFrame draws the Storage or By type view as scrolling chart lines.
func (v *treeView) textFrame(W, H int) string {
	cs := chart.Terminal(W - 2)
	var lines []string
	if v.view == 1 {
		v.mu.Lock()
		st := v.st
		v.mu.Unlock()
		if st == nil {
			lines = []string{"💽 Reading volume sizes…"}
		} else {
			lines = chart.Storage(st, cs)
		}
	} else {
		lines = chart.ByType(v.m.ByType, v.m.Root, 4, cs)
	}
	body := H - 3
	if body < 3 {
		body = 3
	}
	if v.scroll > len(lines)-body {
		v.scroll = len(lines) - body
	}
	if v.scroll < 0 {
		v.scroll = 0
	}
	var b strings.Builder
	b.WriteString("\x1b[1m " + v.title() + " \x1b[0m " + v.tabs() + "\x1b[K\n")
	if w := v.warnLines(W); len(w) > 0 {
		b.WriteString("\x1b[38;2;240;190;90m " + truncRunes(strings.Join(w, " "), W-2) + "\x1b[0m\x1b[K\n")
	} else {
		b.WriteString("\x1b[K\n")
	}
	for i := 0; i < body; i++ {
		if j := v.scroll + i; j < len(lines) {
			b.WriteString(" " + lines[j])
		}
		b.WriteString("\x1b[K\n")
	}
	hint := " tab/1 2 3 switch view · ↑↓/jk scroll · q quit"
	b.WriteString(v.bottom(hint, W))
	return b.String()
}

func newTreeView(m *diskmap.Map) *treeView {
	return &treeView{m: m, stack: []*diskmap.Node{m.Tree}, ready: make(chan struct{}, 1), top: 2}
}

func (v *treeView) cur() *diskmap.Node { return v.stack[len(v.stack)-1] }

func openable(n *diskmap.Node) bool {
	return (n.Kind == "dir" || n.Kind == "fold") && len(n.Children) > 0
}

// key applies one key and reports whether to quit.
func (v *treeView) key(k string) bool {
	if v.act != nil {
		if strings.HasPrefix(k, "\x1b[<") {
			if k = v.mouseKey(k); k == "" {
				return false
			}
		}
		if v.mapKey(k) {
			return false
		}
	}
	switch k {
	case "q", "\x03":
		return true
	case "\t":
		v.view, v.scroll = (v.view+1)%len(viewNames), 0
		return false
	case "1", "2", "3":
		v.view, v.scroll = int(k[0]-'1'), 0
		return false
	}
	if v.view != 0 {
		switch k {
		case "\x1b[A", "k":
			v.scroll--
		case "\x1b[B", "j", " ":
			v.scroll++
		case "g":
			v.scroll = 0
		case "\x1b", "\x7f", "\b":
			v.view = 0
		}
		return false
	}
	switch k {
	case "\r", "\n", "l", "\x1b[C\r":
		if k == "l" {
			v.move(1, 0)
			return false
		}
		if v.sel < len(v.tiles) && openable(v.tiles[v.sel]) {
			v.stack = append(v.stack, v.tiles[v.sel])
			v.sel = 0
		}
	case "\x1b", "\x7f", "\b", "u":
		if len(v.stack) > 1 {
			v.stack = v.stack[:len(v.stack)-1]
			v.sel = 0
		}
	case "g":
		v.stack, v.sel = v.stack[:1], 0
	case "\x1b[A", "k":
		v.move(0, -1)
	case "\x1b[B", "j":
		v.move(0, 1)
	case "\x1b[C":
		v.move(1, 0)
	case "\x1b[D", "h":
		v.move(-1, 0)
	}
	return false
}

// move selects the nearest tile whose centre lies in direction (dx, dy).
func (v *treeView) move(dx, dy int) {
	if v.sel >= len(v.rects) {
		return
	}
	c := func(r [4]int) (float64, float64) { return float64(r[0]+r[2]) / 2, float64(r[1]+r[3]) / 2 * 2 }
	cx, cy := c(v.rects[v.sel])
	best, bd := -1, math.Inf(1)
	for i, r := range v.rects {
		if i == v.sel {
			continue
		}
		x, y := c(r)
		ddx, ddy := x-cx, y-cy
		along := ddx*float64(dx) + ddy*float64(dy)
		if along <= 0.5 {
			continue
		}
		side := math.Abs(ddx*float64(dy)) + math.Abs(ddy*float64(dx))
		if d := along + 2*side; d < bd {
			best, bd = i, d
		}
	}
	if best >= 0 {
		v.sel = best
	}
}

// frame draws the whole screen (W x H cells) as ANSI text.
func (v *treeView) frame(W, H int) string {
	v.lastH = H
	if v.view != 0 {
		return v.textFrame(W, H)
	}
	node := v.cur()
	v.tiles = diskmap.LevelTiles(node.Children, 12, node.Kind == "fold")
	if v.sel >= len(v.tiles) {
		v.sel = 0
	}
	// Rows above the treemap: the title, the partial warning and the
	// message. While the typed confirmation is open, its full text (every
	// path in full) is wrapped over as many rows as it needs; the move is
	// confirmed only if all of it was on screen.
	warn := v.warnLines(W)
	var msgRows []string
	confirming := v.act != nil && v.act.confirm != nil
	if confirming {
		msgRows = wrapRunes(v.act.msg, W-2)
	}
	extra := len(warn)
	if len(msgRows) > 1 {
		extra += len(msgRows) - 1
	}
	mapH := H - 4 - extra
	minH := 6
	if confirming {
		minH = 2
	}
	if confirming {
		v.act.confirm.fits = mapH >= minH
	}
	if mapH < minH {
		mapH = minH
	}
	v.top = 2 + extra
	sizes := make([]float64, len(v.tiles))
	var max int64
	for i, t := range v.tiles {
		sizes[i] = float64(t.Size)
		if t.Size > max {
			max = t.Size
		}
	}
	paper := layout.RGB{17, 17, 17}
	grid := make([][]cell, mapH)
	for y := range grid {
		grid[y] = make([]cell, W)
		for x := range grid[y] {
			grid[y][x] = cell{r: " ", bg: paper, fg: paper}
		}
	}
	v.rects = make([][4]int, len(v.tiles))
	for _, r := range layout.Squarify(sizes, 0, 0, float64(W), float64(mapH)*2) {
		t := v.tiles[r.Index]
		x0, x1 := int(math.Round(r.X)), int(math.Round(r.X+r.W))-1
		y0, y1 := int(math.Round(r.Y/2)), int(math.Round((r.Y+r.H)/2))-1
		v.rects[r.Index] = [4]int{x0, y0, x1, y1}
		if x1 <= x0 || y1 <= y0 {
			y1 = y0 + 1
		}
		tone := layout.InkTone(math.Sqrt(float64(t.Size)/float64(max)), true)
		if t.Kind == "fold" || t.Kind == "tiny" {
			tone = layout.InkTone(0.05, true)
		}
		selected := r.Index == v.sel
		if selected {
			tone = layout.Tone{BG: layout.RGB{255, 255, 255}, FG: layout.RGB{17, 17, 17}, Mute: layout.RGB{70, 74, 82}}
		}
		for y := y0; y < y1 && y < mapH; y++ {
			for x := x0; x < x1 && x < W; x++ {
				grid[y][x] = cell{r: " ", bg: tone.BG, fg: tone.FG}
			}
		}
		put := func(y int, s string, fg layout.RGB, b bool) {
			if y >= y1 || y >= mapH {
				return
			}
			s = output.TruncMiddle(s, x1-x0-2)
			x := x0 + 1
			for _, ch := range s {
				if x >= x1-1 {
					break
				}
				grid[y][x] = cell{r: string(ch), bg: tone.BG, fg: fg, bold: b}
				x++
			}
		}
		mark := ""
		switch {
		case t.Kind == "fold":
			mark = "▸ "
		case t.Kind == "tiny":
			mark = "· "
		case openable(t):
			mark = "▸ "
		}
		put(y0, mark+t.Name, tone.FG, true)
		line2 := i18n.Size("en", t.Size) + " · " + pct(t.Size, node.Size)
		switch t.Verdict {
		case "removable":
			line2 += " · removable"
		case "review":
			line2 += " · review"
		}
		room := x1 - x0 - 3
		if len([]rune(line2)) > room {
			line2 = i18n.Size("en", t.Size)
		}
		if len([]rune(line2)) <= room {
			put(y0+1, line2, tone.Mute, false)
		}
	}
	if v.act != nil && v.act.menu {
		v.act.overlayMenu(grid, W, node)
	}
	var b strings.Builder
	// breadcrumb
	var crumbs []string
	for i, n := range v.stack {
		name := n.Name
		if i == 0 {
			name = "⌂ " + shortHome(n.Path)
		} else if n.Kind == "fold" && n.Label != "" {
			name = n.Label
		}
		crumbs = append(crumbs, name)
	}
	b.WriteString("\x1b[1m " + v.title() + " \x1b[0m" + v.tabs() + "  " + strings.Join(crumbs, " \x1b[2m›\x1b[0m ") + "\x1b[2m  · " + i18n.Size("en", node.Size) + "\x1b[0m\x1b[K\n")
	sel := ""
	if v.sel < len(v.tiles) {
		t := v.tiles[v.sel]
		sel = t.Name + " · " + i18n.Size("en", t.Size)
		if t.Path != "" {
			sel = shortHome(t.Path) + " · " + i18n.Size("en", t.Size)
		}
	}
	for _, l := range warn {
		b.WriteString("\x1b[38;2;240;190;90m " + l + "\x1b[0m\x1b[K\n")
	}
	if confirming {
		for _, l := range msgRows {
			b.WriteString("\x1b[38;2;127;211;155m " + l + "\x1b[0m\x1b[K\n")
		}
	} else if v.act != nil && v.act.msg != "" {
		b.WriteString(v.act.msgLine(W))
	} else {
		b.WriteString("\x1b[2m " + output.TruncMiddle(sel, W-2) + "\x1b[0m\x1b[K\n")
	}
	for _, row := range grid {
		for _, c := range row {
			if c.bold {
				b.WriteString("\x1b[1m")
			}
			b.WriteString(rgbBG(c.bg) + rgbFG(c.fg) + c.r + "\x1b[0m")
		}
		b.WriteString("\n")
	}
	hint := " ←↑↓→/hjkl move · ⏎ open · esc/⌫ back · g home · tab/1 2 3 views · q quit"
	b.WriteString(v.bottom(hint, W))
	return b.String()
}

func padRight(s string, w int) string {
	n := len([]rune(s))
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// interactive runs the raw-mode key loop on a terminal.
func (v *treeView) interactive(in *os.File, out io.Writer) error {
	old, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return err
	}
	defer term.Restore(int(in.Fd()), old)
	defer func() { // a prompt still open at exit lets go of the busboy lock
		if v.act != nil && v.act.confirm != nil {
			v.act.confirm.release()
		}
	}()
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(out, "\x1b[?25h\x1b[?1049l")
	if v.act != nil { // clickable bar, menu and tiles
		fmt.Fprint(out, "\x1b[?1000h\x1b[?1006h")
		defer fmt.Fprint(out, "\x1b[?1006l\x1b[?1000l")
	}
	keys := make(chan string)
	errs := make(chan error, 1)
	stop := make(chan struct{})
	// The reader stops when the view returns, so later keys and
	// confirmations reach the app or the shell, not this view.
	defer close(stop)
	go func() {
		defer recordGoroutinePanic()
		readKeysUntil(in, stop, keys, errs)
	}()
	for {
		W, H, err := term.GetSize(int(in.Fd()))
		if err != nil || W < 40 {
			W, H = 100, 30
		}
		if v.rows > 0 && v.rows+4 < H {
			H = v.rows + 4
		}
		fmt.Fprint(out, "\x1b[H"+strings.ReplaceAll(v.frame(W, H), "\n", "\r\n"))
		select {
		case k := <-keys:
			for _, part := range splitInput(k) {
				if v.key(part) {
					return nil
				}
			}
		case <-v.ready:
		case err := <-errs:
			return err
		}
	}
}

// readKeysUntil sends what arrives on in to keys until stop is closed. It
// waits for input with select and a short timeout and reads only when input
// is there, so once stop is closed it reads nothing more: no key typed
// after the view returned is lost to it.
func readKeysUntil(in *os.File, stop <-chan struct{}, keys chan<- string, errs chan<- error) {
	fd := int(in.Fd())
	buf := make([]byte, 64)
	for {
		select {
		case <-stop:
			return
		default:
		}
		var rs unix.FdSet
		rs.Set(fd)
		tv := unix.Timeval{Usec: 50000}
		n, err := unix.Select(fd+1, &rs, nil, nil, &tv)
		if err == unix.EINTR || (err == nil && n == 0) {
			continue
		}
		if err != nil {
			select {
			case errs <- err:
			default:
			}
			return
		}
		select {
		case <-stop:
			return
		default:
		}
		r, err := in.Read(buf)
		if err != nil {
			select {
			case errs <- err:
			default:
			}
			return
		}
		select {
		case keys <- string(buf[:r]):
		case <-stop:
			return
		}
	}
}

// splitInput splits a read into key presses, keeping escape and mouse sequences whole.
func splitInput(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && (s[i+1] == '[' || s[i+1] == 'O') {
			j := i + 2
			if strings.HasPrefix(s[i:], "\x1b[<") {
				for j < len(s) && s[j] != 'M' && s[j] != 'm' {
					j++
				}
			} else {
				for j < len(s) && !(s[j] >= 0x40 && s[j] <= 0x7e) {
					j++
				}
			}
			if j < len(s) {
				j++
			}
			out = append(out, s[i:j])
			i = j
			continue
		}
		out = append(out, s[i:i+1])
		i++
	}
	return out
}
