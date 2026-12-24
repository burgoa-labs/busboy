// Package chart draws busboy's charts as text: coloured blocks for a
// terminal, plain Unicode blocks for agent chats (no ANSI), or ASCII when
// output is piped or NO_COLOR is set.
package chart

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// Style picks how charts render.
type Style struct {
	ANSI   bool // 24-bit colour escapes
	Emoji  bool // emoji icons
	Blocks bool // Unicode block bars (false = ASCII # + .)
	Width  int
	Lang   string
}

// Terminal is the full-colour style; Plain is for pipes and NO_COLOR;
// Chat is Unicode blocks and emoji without escape codes (agent chats).
func Terminal(w int) Style { return Style{ANSI: true, Emoji: true, Blocks: true, Width: w} }
func Plain(w int) Style    { return Style{Width: w} }
func Chat(w int) Style     { return Style{Emoji: true, Blocks: true, Width: w} }

// CatColor matches the HTML page's category colours.
var CatColor = map[string]layout.RGB{
	"applications": {91, 141, 239}, "documents": {242, 166, 64}, "developer": {155, 109, 215}, "mail": {77, 182, 172},
	"messages": {98, 196, 98}, "photos": {236, 112, 99}, "icloud": {93, 173, 226}, "macos": {150, 156, 166},
	"system_data": {108, 114, 124},
}

var (
	Blue   = layout.RGB{91, 141, 239}
	Green  = layout.RGB{72, 199, 116}
	Amber  = layout.RGB{245, 166, 35}
	Gray   = layout.RGB{120, 126, 136}
	Track  = layout.RGB{62, 66, 74}
	Purg   = layout.RGB{170, 176, 186}
	reset  = "\x1b[0m"
	boldOn = "\x1b[1m"
	dimOn  = "\x1b[2m"
)

func FG(c layout.RGB) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", int(c[0]), int(c[1]), int(c[2]))
}
func BG(c layout.RGB) string {
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", int(c[0]), int(c[1]), int(c[2]))
}

func (s Style) sz(n int64) string { return i18n.Size(s.Lang, n) }
func (s Style) wrap(code, x string) string {
	if !s.ANSI || x == "" {
		return x
	}
	return code + x + reset
}
func (s Style) bold(x string) string              { return s.wrap(boldOn, x) }
func (s Style) dim(x string) string               { return s.wrap(dimOn, x) }
func (s Style) col(c layout.RGB, x string) string { return s.wrap(FG(c), x) }

// Title is a bold heading with an optional emoji.
func (s Style) Title(e, x string) string { return s.bold(s.em(e) + x) }

// Dim greys out x on a colour terminal.
func (s Style) Dim(x string) string { return s.dim(x) }

func (s Style) em(e string) string {
	if !s.Emoji || e == "" {
		return ""
	}
	return e + " "
}

// Seg is one part of a stacked bar.
type Seg struct {
	N     int64
	C     layout.RGB
	Shade rune // block used without colour: █ ▓ ▒ ░
}

// Bar draws segments scaled to total over width cells.
func (s Style) Bar(segs []Seg, total int64, width int) string {
	if total <= 0 || width <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for i, g := range segs {
		n := int(math.Round(float64(g.N) / float64(total) * float64(width)))
		if g.N > 0 && n == 0 {
			n = 1
		}
		if used+n > width {
			n = width - used
		}
		if i == len(segs)-1 && g.Shade == '░' {
			n = width - used
		}
		if n <= 0 {
			continue
		}
		used += n
		ch := string(g.Shade)
		if s.ANSI {
			ch = "█"
			if g.C == Purg {
				ch = "▒" // purgeable stays hatched, like the HTML bar
			}
			b.WriteString(FG(g.C) + strings.Repeat(ch, n) + reset)
			continue
		}
		if !s.Blocks {
			ch = map[rune]string{'█': "#", '▓': "=", '▒': "+", '░': "."}[g.Shade]
		}
		b.WriteString(strings.Repeat(ch, n))
	}
	if used < width {
		pad := strings.Repeat(" ", width-used)
		if s.ANSI {
			b.WriteString(FG(Track) + strings.Repeat("░", width-used) + reset)
		} else {
			b.WriteString(pad)
		}
	}
	return b.String()
}

// Width counts display cells, ignoring escapes (emoji count as 2).
func Width(x string) int {
	n, esc := 0, false
	for _, r := range x {
		switch {
		case r == 0x1b:
			esc = true
		case esc:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				esc = false
			}
		case r == 0xFE0F || r == 0x200D:
		case r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || r == 0x2B50:
			n += 2
		default:
			n++
		}
	}
	return n
}

// PadTo pads x with spaces to w display cells.
func PadTo(x string, w int) string {
	if d := w - Width(x); d > 0 {
		return x + strings.Repeat(" ", d)
	}
	return x
}

func trunc(s string, n int) string {
	if n <= 1 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	h := (n - 1) / 2
	return string(r[:h]) + "…" + string(r[len(r)-(n-1-h):])
}

// ShortHome turns /Users/x/... into ~/...
func ShortHome(p string) string {
	home, _ := os.UserHomeDir()
	if home != "" && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + p[len(home):]
	}
	return p
}

// sides lays out left and right text on one line of width w.
func sides(l, r string, w int) string {
	gap := w - Width(l) - Width(r)
	if gap < 2 {
		gap = 2
	}
	return l + strings.Repeat(" ", gap) + r
}

const smallVol = 16e9

// Storage draws the Storage tab: a stacked bar per volume, the startup
// disk's categories with coloured dots (≈ = estimated), and busboy's own
// categories with mini bars.
func Storage(st *storage.Report, s Style) []string {
	w := s.Width
	if w <= 0 || w > 100 {
		w = 100
	}
	if w < 50 {
		w = 50
	}
	var out []string
	add := func(x string) { out = append(out, x) }
	var boot, big, small []storage.Volume
	for _, v := range st.Volumes {
		switch {
		case v.Boot:
			boot = append(boot, v)
		case v.Capacity >= smallVol:
			big = append(big, v)
		default:
			small = append(small, v)
		}
	}
	for _, v := range boot {
		out = append(out, s.volume(v, st, w, false)...)
		add("")
	}
	for _, v := range big {
		out = append(out, s.volume(v, st, w, true)...)
		add("")
	}
	if len(small) > 0 {
		add(s.dim(fmt.Sprintf("%d other %s under 16 GB:", len(small), plural(len(small), "volume"))))
		for _, v := range small {
			add("  " + s.em(v.Emoji) + v.Name + "  " + s.Bar([]Seg{{v.Used, Blue, '█'}, {v.Free, Track, '░'}}, v.Capacity, 16) + "  " + s.dim(s.sz(v.Used)+" of "+s.sz(v.Capacity)))
		}
		add("")
	}
	if len(st.Busboy) > 0 {
		out = append(out, s.groups(st, w)...)
	}
	return out
}

func plural(n int, x string) string {
	if n == 1 {
		return x
	}
	return x + "s"
}

func (s Style) volume(v storage.Volume, st *storage.Report, w int, mini bool) []string {
	var out []string
	kind := map[string]string{"internal": "internal", "external": "external", "image": "disk image", "network": "network"}[v.Kind]
	left := s.em(v.Emoji) + s.bold(v.Name) + "  " + s.dim(kind)
	right := s.bold(s.sz(v.Used)) + s.dim(" of "+s.sz(v.Capacity))
	out = append(out, sides(left, right, w))
	var segs []Seg
	shades := []rune{'█', '▓'}
	if v.Boot && len(st.Categories) > 0 {
		for i, k := range st.Categories {
			segs = append(segs, Seg{k.Bytes, CatColor[k.ID], shades[i%2]})
		}
	} else {
		segs = append(segs, Seg{v.Used, Blue, '█'})
	}
	segs = append(segs, Seg{v.Free + v.Purgeable, Track, '░'})
	bw := w
	if mini {
		bw = w * 2 / 3
	}
	out = append(out, s.Bar(segs, v.Capacity, bw))
	free := s.sz(v.Free) + " free" // plain free space, as df and diskutil show it
	if v.Purgeable > 0 {
		free += " · plus " + s.sz(v.Purgeable) + " purgeable"
	}
	out = append(out, s.dim(free))
	if !v.Boot || len(st.Categories) == 0 {
		return out
	}
	cs := append([]storage.Category(nil), st.Categories...)
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].Bytes > cs[j].Bytes })
	half := (len(cs) + 1) / 2
	colW := (w - 4) / 2
	if colW > 38 {
		colW = 38
	}
	cell := func(c storage.Category) string {
		dot := "-"
		if s.Blocks || s.ANSI {
			dot = "●"
		}
		dot = s.col(CatColor[c.ID], dot)
		val := s.bold(s.sz(c.Bytes))
		switch c.Basis {
		case storage.Estimated:
			val = s.dim("≈ ") + val
		case storage.NotMeasured:
			val = s.dim("protected")
			if s.Emoji {
				val = "🔒"
			}
		}
		l := dot + " " + s.em(c.Emoji) + c.Label
		return sides(l, val, colW)
	}
	out = append(out, "")
	for i := 0; i < half; i++ {
		line := cell(cs[i])
		if i+half < len(cs) {
			line = PadTo(line, colW) + "    " + cell(cs[i+half])
		}
		out = append(out, line)
	}
	for _, c := range cs {
		if c.Basis == storage.NotMeasured {
			out = append(out, "", s.dim("🔒 locked by macOS: run bb access (Full Disk Access)"))
			break
		}
	}
	return out
}

func (s Style) groups(st *storage.Report, w int) []string {
	var out []string
	var clear, review, max int64
	for _, g := range st.Busboy {
		clear += g.Removable
		review += g.Review
		if g.Bytes > max {
			max = g.Bytes
		}
	}
	head := s.em("🏷️") + s.bold("busboy categories") + s.dim(" in "+ShortHome(st.BusboyRoot))
	if st.ScanTotals != nil { // same totals as bb scan and bb now
		clear, review = st.ScanTotals.SafeBytes, st.ScanTotals.ReviewBytes
	}
	sum := s.col(Green, s.em("🧹")+s.sz(clear)+" safe to clear") + s.dim(" · ") + s.col(Amber, s.sz(review)+" to review")
	if st.ScanTotals != nil && st.ScanTotals.HeldBackItems > 0 {
		sum += s.dim(" · ") + s.col(Blue, s.sz(st.ScanTotals.HeldBackBytes)+" held back as protected")
	}
	out = append(out, sides(head, sum, w))
	labelW := 0
	for _, g := range st.Busboy {
		if n := Width(s.em(g.Emoji) + g.Label); n > labelW {
			labelW = n
		}
	}
	barW := 24
	for _, g := range st.Busboy {
		rest := g.Bytes - g.Removable - g.Review
		if rest < 0 {
			rest = 0
		}
		bar := s.Bar([]Seg{{g.Removable, Green, '█'}, {g.Review, Amber, '▓'}, {rest, Gray, '▒'}}, max, barW)
		bar = strings.TrimRight(bar, " ")
		bar = PadTo(bar, barW)
		extra := ""
		if g.Removable > 0 {
			extra += s.col(Green, " · "+s.sz(g.Removable)+" safe")
		}
		if g.Review > 0 {
			extra += s.col(Amber, " · "+s.sz(g.Review)+" review")
		}
		out = append(out, PadTo(s.em(g.Emoji)+g.Label, labelW)+"  "+bar+"  "+s.bold(fmt.Sprintf("%9s", s.sz(g.Bytes)))+extra)
	}
	if l := s.legend("other"); l != "" {
		out = append(out, s.dim(l))
	}
	return out
}

// ByType draws each busboy type group as a bar with its biggest items.
func ByType(bt *diskmap.ByType, root string, top int, s Style) []string {
	w := s.Width
	if w <= 0 || w > 100 {
		w = 100
	}
	var out []string
	if bt == nil {
		return []string{"By type was not collected."}
	}
	var max int64
	gs := append([]diskmap.Group(nil), bt.Groups...)
	sort.SliceStable(gs, func(i, j int) bool { return gs[i].Size > gs[j].Size })
	for _, g := range gs {
		if g.Size > max {
			max = g.Size
		}
	}
	out = append(out, sides(s.em("🏷️")+s.bold("By type")+s.dim(" in "+ShortHome(root)), s.bold(s.sz(bt.TotalSize)), w))
	out = append(out, "")
	for _, g := range gs {
		if g.Size <= 0 {
			continue
		}
		rm, rv := g.ByVerdict["removable"], g.ByVerdict["review"]
		rest := g.Size - rm - rv
		if rest < 0 {
			rest = 0
		}
		bar := PadTo(strings.TrimRight(s.Bar([]Seg{{rm, Green, '█'}, {rv, Amber, '▓'}, {rest, Blue, '▒'}}, max, 30), " "), 30)
		label := PadTo(s.em(storage.GroupEmoji(g.ID))+g.Label, 24)
		extra := ""
		if rm > 0 {
			extra = s.col(Green, " · "+s.sz(rm)+" safe")
		}
		out = append(out, label+" "+bar+"  "+s.bold(fmt.Sprintf("%9s", s.sz(g.Size)))+extra)
		for i, it := range g.Items {
			if i >= top {
				break
			}
			mark := " "
			switch it.Verdict {
			case "removable":
				mark = s.col(Green, "●")
			case "review":
				mark = s.col(Amber, "●")
			}
			if !s.ANSI && !s.Blocks && mark != " " {
				mark = "*"
			}
			p := ShortHome(it.Path)
			out = append(out, "   "+mark+" "+s.dim(fmt.Sprintf("%9s", s.sz(it.Size)))+"  "+trunc(p, w-18))
		}
	}
	if l := s.legend("everything else"); l != "" {
		out = append(out, "", s.dim(l))
	}
	return out
}

// legend explains the mono shades when there is no colour.
func (s Style) legend(other string) string {
	if s.ANSI {
		return ""
	}
	if s.Blocks {
		return "█ safe to clear  ▓ review  ▒ " + other
	}
	return "# safe to clear  = review  + " + other
}

// Level draws one folder level as a ranked bar list (used by MCP).
func Level(node *diskmap.Node, max int, s Style) []string {
	w := s.Width
	if w <= 0 || w > 100 {
		w = 100
	}
	var out []string
	out = append(out, sides(s.em("📁")+s.bold(ShortHome(node.Path)), s.bold(s.sz(node.Size)), w))
	tiles := diskmap.LevelTiles(node.Children, max, node.Kind == "fold")
	var top int64
	for _, t := range tiles {
		if t.Size > top {
			top = t.Size
		}
	}
	for _, t := range tiles {
		c := Blue
		switch t.Verdict {
		case "removable":
			c = Green
		case "review":
			c = Amber
		}
		bar := PadTo(strings.TrimRight(s.Bar([]Seg{{t.Size, c, '█'}}, top, 24), " "), 24)
		name := t.Name
		if t.Kind == "dir" {
			name += "/"
		}
		pct := 0.0
		if node.Size > 0 {
			pct = float64(t.Size) / float64(node.Size) * 100
		}
		tag := ""
		if t.Verdict == "removable" {
			tag = s.col(Green, " safe to clear")
		} else if t.Verdict == "review" {
			tag = s.col(Amber, " review")
		}
		out = append(out, bar+"  "+s.bold(fmt.Sprintf("%9s", s.sz(t.Size)))+s.dim(fmt.Sprintf(" %4.1f%%", pct))+"  "+trunc(name, w-46)+tag)
	}
	return out
}

// heldBack is the Scan row for removable items a protection holds back.
const heldBack core.Verdict = "held_back"

// Scan draws the scan as verdict bars plus the biggest items to clear or review.
func Scan(items []core.Item, top int, s Style) []string {
	w := s.Width
	if w <= 0 || w > 100 {
		w = 100
	}
	type agg struct {
		n     int
		bytes int64
		items []core.Item
	}
	by := map[core.Verdict]*agg{}
	var total int64
	for _, it := range items {
		if it.NestedIn != "" {
			continue
		}
		v := it.Verdict
		if v == core.Removable && it.HeldBack != "" { // removable but protected: not safe to clear
			v = heldBack
		}
		a := by[v]
		if a == nil {
			a = &agg{}
			by[v] = a
		}
		a.n++
		a.bytes += it.SizeBytes
		a.items = append(a.items, it)
		total += it.SizeBytes
	}
	var max int64
	for _, a := range by {
		if a.bytes > max {
			max = a.bytes
		}
	}
	rows := []struct {
		v     core.Verdict
		emoji string
		title string
		c     layout.RGB
		shade rune
	}{{core.Removable, "🧹", "Safe to clear", Green, '█'}, {heldBack, "🛡️", "Held back", Blue, '░'}, {core.Review, "👀", "Review", Amber, '▓'},
		{core.ReportOnly, "📄", "Just so you know", Gray, '▒'}, {core.Keep, "🔒", "Keep", Blue, '░'}}
	out := []string{sides(s.em("🔍")+s.bold("busboy scan"), s.bold(s.sz(total)+" found"), w), ""}
	for _, r := range rows {
		a := by[r.v]
		if a == nil {
			continue
		}
		label := PadTo(s.em(r.emoji)+r.title, 20)
		bar := PadTo(strings.TrimRight(s.Bar([]Seg{{a.bytes, r.c, r.shade}}, max, 28), " "), 28)
		out = append(out, label+" "+bar+"  "+s.bold(fmt.Sprintf("%9s", s.sz(a.bytes)))+s.dim(fmt.Sprintf("  %d %s", a.n, plural(a.n, "item"))))
	}
	for _, r := range rows {
		if r.v != core.Removable && r.v != core.Review {
			continue
		}
		a := by[r.v]
		if a == nil || len(a.items) == 0 {
			continue
		}
		sort.SliceStable(a.items, func(i, j int) bool { return a.items[i].SizeBytes > a.items[j].SizeBytes })
		out = append(out, "", s.col(r.c, s.bold(s.em(r.emoji)+r.title)))
		for i, it := range a.items {
			if i >= top {
				out = append(out, s.dim(fmt.Sprintf("   … %d more", len(a.items)-top)))
				break
			}
			lbl := it.Label
			if lbl == "" {
				lbl = strings.ReplaceAll(it.Kind, "_", " ")
			}
			out = append(out, fmt.Sprintf("  %9s  %s%s", s.sz(it.SizeBytes), trunc(ShortHome(it.Path), w-34), s.dim(" · "+lbl)))
		}
	}
	return out
}
