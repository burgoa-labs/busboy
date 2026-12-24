// Package render draws busboy's charts as PNG images in pure Go (no CGO),
// for agent chats that show images.
package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sort"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// Scale renders at 2x so images stay sharp on retina screens.
const Scale = 2

var (
	paper = layout.RGB{250, 250, 247}
	ink   = layout.RGB{20, 22, 26}
	mute  = layout.RGB{112, 118, 128}
	line  = layout.RGB{228, 228, 222}
	track = layout.RGB{236, 236, 231}
)

var (
	fontsOnce sync.Once
	reg, bold *opentype.Font
	faces     = map[string]font.Face{}
	facesMu   sync.Mutex
	// glyphMu serializes every use of a cached face: opentype faces keep a glyph
	// buffer and are not safe for concurrent use. Concurrent MCP tool calls that
	// each drew a PNG used to panic inside image/draw (index out of range).
	glyphMu sync.Mutex
)

func face(b bool, size float64) font.Face {
	fontsOnce.Do(func() {
		reg, _ = opentype.Parse(goregular.TTF)
		bold, _ = opentype.Parse(gobold.TTF)
	})
	key := fmt.Sprintf("%v-%v", b, size)
	facesMu.Lock()
	defer facesMu.Unlock()
	if f, ok := faces[key]; ok {
		return f
	}
	f := reg
	if b {
		f = bold
	}
	fc, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: size * Scale, DPI: 72, Hinting: font.HintingFull})
	faces[key] = fc
	return fc
}

// Canvas is an image in logical pixels (drawn at Scale).
type Canvas struct {
	Img  *image.RGBA
	W, H int
}

func NewCanvas(w, h int) *Canvas {
	c := &Canvas{Img: image.NewRGBA(image.Rect(0, 0, w*Scale, h*Scale)), W: w, H: h}
	draw.Draw(c.Img, c.Img.Bounds(), &image.Uniform{rgba(paper)}, image.Point{}, draw.Src)
	return c
}

func rgba(c layout.RGB) color.RGBA {
	return color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255}
}

// Rect fills a rounded rectangle (r = corner radius) in logical pixels.
func (c *Canvas) Rect(x, y, w, h, r float64, col layout.RGB) {
	X0, Y0, X1, Y1 := int(x*Scale), int(y*Scale), int((x+w)*Scale), int((y+h)*Scale)
	R := r * Scale
	cc := rgba(col)
	for py := Y0; py < Y1; py++ {
		for px := X0; px < X1; px++ {
			if R > 0 {
				dx, dy := 0.0, 0.0
				fx, fy := float64(px)+.5, float64(py)+.5
				if fx < float64(X0)+R {
					dx = float64(X0) + R - fx
				} else if fx > float64(X1)-R {
					dx = fx - (float64(X1) - R)
				}
				if fy < float64(Y0)+R {
					dy = float64(Y0) + R - fy
				} else if fy > float64(Y1)-R {
					dy = fy - (float64(Y1) - R)
				}
				if dx > 0 && dy > 0 && dx*dx+dy*dy > R*R {
					continue
				}
			}
			if image.Pt(px, py).In(c.Img.Rect) {
				c.Img.SetRGBA(px, py, cc)
			}
		}
	}
}

// Text draws s with its baseline at y; returns its width.
func (c *Canvas) Text(x, y float64, s string, size float64, b bool, col layout.RGB) float64 {
	f := face(b, size)
	glyphMu.Lock()
	defer glyphMu.Unlock()
	d := &font.Drawer{Dst: c.Img, Src: &image.Uniform{rgba(col)}, Face: f, Dot: fixed.P(int(x*Scale), int(y*Scale))}
	d.DrawString(s)
	return float64(font.MeasureString(f, s).Round()) / Scale
}

// Measure returns the width of s in logical pixels.
func Measure(s string, size float64, b bool) float64 {
	f := face(b, size)
	glyphMu.Lock()
	defer glyphMu.Unlock()
	return float64(font.MeasureString(f, s).Round()) / Scale
}

// TextRight draws s right-aligned at x.
func (c *Canvas) TextRight(x, y float64, s string, size float64, b bool, col layout.RGB) {
	c.Text(x-Measure(s, size, b), y, s, size, b, col)
}

// Fit trims s with an ellipsis to fit w.
func Fit(s string, w, size float64, b bool) string {
	if Measure(s, size, b) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if Measure(string(r)+"…", size, b) <= w {
			return string(r) + "…"
		}
	}
	return ""
}

// PNG encodes the canvas.
func (c *Canvas) PNG() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, c.Img)
	return b.Bytes()
}

// Crop trims the canvas to height h.
func (c *Canvas) Crop(h int) *Canvas {
	if h >= c.H {
		return c
	}
	sub := c.Img.SubImage(image.Rect(0, 0, c.W*Scale, h*Scale)).(*image.RGBA)
	return &Canvas{Img: sub, W: c.W, H: h}
}

func sz(n int64) string { return i18n.Size("en", n) }

// Size formats bytes like the rest of busboy.
func Size(n int64) string { return sz(n) }

// stacked draws segments scaled to total in a rounded track.
func (c *Canvas) stacked(x, y, w, h float64, total int64, segs []chart.Seg) {
	c.Rect(x, y, w, h, h/2, track)
	if total <= 0 {
		return
	}
	cx := x
	for _, s := range segs {
		if s.N <= 0 || s.C == chart.Track {
			continue
		}
		sw := float64(s.N) / float64(total) * w
		if sw < 2 {
			sw = 2
		}
		if cx+sw > x+w {
			sw = x + w - cx
		}
		col := s.C
		if s.Shade == '▒' {
			col = layout.Mix(s.C, paper, .45)
		}
		c.Rect(cx, y, sw, h, 0, col)
		cx += sw
	}
	// round the ends by repainting corners with the paper colour
	c.roundEnds(x, y, w, h)
}

func (c *Canvas) roundEnds(x, y, w, h float64) {
	r := h / 2 * Scale
	X0, Y0, X1, Y1 := x*Scale, y*Scale, (x+w)*Scale, (y+h)*Scale
	pc := rgba(paper)
	for py := int(Y0); py < int(Y1); py++ {
		for px := int(X0); px < int(X1); px++ {
			fx, fy := float64(px)+.5, float64(py)+.5
			var cx float64
			switch {
			case fx < X0+r:
				cx = X0 + r
			case fx > X1-r:
				cx = X1 - r
			default:
				continue
			}
			cy := Y0 + r
			if (fx-cx)*(fx-cx)+(fy-cy)*(fy-cy) > r*r {
				c.Img.SetRGBA(px, py, pc)
			}
		}
	}
}

// Storage draws the Storage tab: volume cards with stacked bars, the
// startup disk's categories and busboy's categories with mini bars.
func Storage(st *storage.Report) []byte {
	const W = 900
	c := NewCanvas(W, 2400)
	pad := 32.0
	y := 44.0
	c.Text(pad, y, "Storage", 24, true, ink)
	y += 22
	vols := append([]storage.Volume(nil), st.Volumes...)
	sort.SliceStable(vols, func(i, j int) bool { return vols[i].Boot && !vols[j].Boot })
	for _, v := range vols {
		if !v.Boot && v.Capacity < 16e9 {
			continue
		}
		y += 18
		top := y
		h := 104.0
		cats := v.Boot && len(st.Categories) > 0
		if cats {
			h += float64((len(st.Categories)+1)/2)*30 + 20
		}
		c.Rect(pad, top, W-2*pad, h, 14, layout.RGB{255, 255, 255})
		x := pad + 22
		y = top + 36
		kind := map[string]string{"internal": "internal", "external": "external", "image": "disk image", "network": "network"}[v.Kind]
		nw := c.Text(x, y, Fit(v.Name, 420, 18, true), 18, true, ink)
		c.Text(x+nw+10, y, kind, 13, false, mute)
		right := W - pad - 22
		ofs := " of " + sz(v.Capacity)
		c.TextRight(right, y, ofs, 15, false, mute)
		c.TextRight(right-Measure(ofs, 15, false), y, sz(v.Used), 20, true, ink)
		y += 16
		var segs []chart.Seg
		if cats {
			for _, k := range st.Categories {
				segs = append(segs, chart.Seg{N: k.Bytes, C: chart.CatColor[k.ID], Shade: '█'})
			}
		} else {
			segs = append(segs, chart.Seg{N: v.Used, C: chart.Blue, Shade: '█'})
		}

		c.stacked(x, y, right-x, 14, v.Capacity, segs)
		y += 36
		free := sz(v.Free) + " free"
		if v.Purgeable > 0 {
			free += " · plus " + sz(v.Purgeable) + " purgeable"
		}
		c.Text(x, y, free, 13, false, mute)
		if cats {
			cs := append([]storage.Category(nil), st.Categories...)
			sort.SliceStable(cs, func(i, j int) bool { return cs[i].Bytes > cs[j].Bytes })
			half := (len(cs) + 1) / 2
			colW := (right - x - 40) / 2
			y += 18
			for i, k := range cs {
				col, row := i/half, i%half
				cx := x + float64(col)*(colW+40)
				cy := y + float64(row)*30 + 22
				c.Rect(cx, cy-10, 10, 10, 5, chart.CatColor[k.ID])
				c.Text(cx+20, cy, k.Label, 14, false, ink)
				val := sz(k.Bytes)
				switch k.Basis {
				case storage.Estimated:
					val = "≈ " + val
				case storage.NotMeasured:
					val = "protected"
				}
				c.TextRight(cx+colW, cy, val, 14, k.Basis != storage.NotMeasured, ink)
				c.Rect(cx, cy+9, colW, 1, 0, line)
			}
		}
		y = top + h
	}
	var small []string
	for _, v := range vols {
		if !v.Boot && v.Capacity < 16e9 {
			small = append(small, v.Name+" ("+sz(v.Used)+" of "+sz(v.Capacity)+")")
		}
	}
	if len(small) > 0 {
		y += 28
		c.Text(pad+4, y, Fit("Also mounted: "+strings.Join(small, ", "), W-2*pad, 13, false), 13, false, mute)
	}
	if len(st.Busboy) > 0 {
		y += 46
		var clear, review, max int64
		for _, g := range st.Busboy {
			clear += g.Removable
			review += g.Review
			if g.Bytes > max {
				max = g.Bytes
			}
		}
		c.Text(pad+4, y, "busboy categories", 17, true, ink)
		s := sz(clear) + " safe to clear  ·  " + sz(review) + " to review"
		c.TextRight(W-pad, y, s, 13, true, layout.RGB{40, 150, 80})
		y += 12
		for _, g := range st.Busboy {
			y += 30
			c.Text(pad+4, y, Fit(g.Label, 190, 14, false), 14, false, ink)
			rest := g.Bytes - g.Removable - g.Review
			c.stacked(pad+210, y-11, 360, 12, max, []chart.Seg{{N: g.Removable, C: chart.Green, Shade: '█'}, {N: g.Review, C: chart.Amber, Shade: '█'}, {N: rest, C: layout.RGB{176, 182, 192}, Shade: '█'}})
			c.TextRight(pad+670, y, sz(g.Bytes), 14, true, ink)
			if g.Removable > 0 {
				c.Text(pad+690, y, sz(g.Removable)+" safe", 13, false, layout.RGB{40, 150, 80})
			} else if g.Review > 0 {
				c.Text(pad+690, y, sz(g.Review)+" review", 13, false, layout.RGB{190, 120, 10})
			}
		}
		y += 30
		lx := pad + 4
		for _, l := range []struct {
			c layout.RGB
			t string
		}{{chart.Green, "safe to clear"}, {chart.Amber, "review"}, {layout.RGB{176, 182, 192}, "everything else"}} {
			c.Rect(lx, y-9, 10, 10, 5, l.c)
			lx += 16 + c.Text(lx+16, y, l.t, 12, false, mute) + 18
		}
	}
	y += 28
	c.Text(pad+4, y, "busboy · read-only · ≈ = busboy's own count of the files in those folders", 11, false, mute)
	return c.Crop(int(y + 22)).PNG()
}

// Bar is one row of a ranked bar chart.
type Bar struct {
	Label string
	Sub   string
	Bytes int64
	Color layout.RGB
}

// Bars draws a titled ranked bar chart (scan, clean plan, by type).
func Bars(title, subtitle string, rows []Bar, foot string) []byte {
	const W = 900
	pad := 32.0
	h := 120 + len(rows)*44
	c := NewCanvas(W, h+40)
	y := 44.0
	c.Text(pad, y, title, 22, true, ink)
	y += 24
	c.Text(pad, y, subtitle, 13, false, mute)
	var max int64
	for _, r := range rows {
		if r.Bytes > max {
			max = r.Bytes
		}
	}
	y += 14
	for _, r := range rows {
		y += 44
		c.Text(pad, y-14, Fit(r.Label, 500, 14, true), 14, true, ink)
		if r.Sub != "" {
			c.Text(pad, y+2, Fit(r.Sub, 500, 11, false), 11, false, mute)
		}
		c.stacked(pad+520, y-20, 220, 12, max, []chart.Seg{{N: r.Bytes, C: r.Color, Shade: '█'}})
		c.TextRight(W-pad, y-10, sz(r.Bytes), 14, true, ink)
	}
	if len(rows) == 0 {
		y += 40
		c.Text(pad, y, "Nothing here.", 15, false, mute)
	}
	y += 40
	c.Text(pad, y, foot, 11, false, mute)
	return c.Crop(int(y + 20)).PNG()
}

// Level draws one folder level as a squarified treemap.
func Level(node *diskmap.Node, max int) []byte {
	const W, H = 900, 560
	c := NewCanvas(W, H+70)
	pad := 24.0
	title := chart.ShortHome(node.Path)
	if node.Path == "" || node.Kind == "fold" {
		title = node.Label
		if title == "" {
			title = node.Name
		}
	}
	c.Text(pad, 38, Fit(title, 640, 20, true), 20, true, ink)
	c.TextRight(W-pad, 38, sz(node.Size), 18, true, ink)
	tiles := diskmap.LevelTiles(node.Children, max, node.Kind == "fold")
	sizes := make([]float64, len(tiles))
	var top int64
	for i, t := range tiles {
		sizes[i] = float64(t.Size)
		if t.Size > top {
			top = t.Size
		}
	}
	ox, oy, w, h := pad, 56.0, float64(W)-2*pad, float64(H)-10
	for _, r := range layout.Squarify(sizes, 0, 0, w, h) {
		t := tiles[r.Index]
		var tone layout.Tone
		switch {
		case t.Verdict == "removable":
			tone = layout.ToneFor(layout.Mix(chart.Green, paper, .35))
		case t.Verdict == "review":
			tone = layout.ToneFor(layout.Mix(chart.Amber, paper, .35))
		case t.Kind == "fold" || t.Kind == "tiny":
			tone = layout.ToneFor(layout.RGB{214, 216, 220})
		default:
			tone = layout.InkTone(math.Sqrt(float64(t.Size)/float64(top)), false)
		}
		x, y, tw, th := ox+r.X+1.5, oy+r.Y+1.5, r.W-3, r.H-3
		if tw <= 0 || th <= 0 {
			continue
		}
		c.Rect(x, y, tw, th, 6, tone.BG)
		if tw > 60 && th > 34 {
			name := t.Name
			if t.Kind == "dir" {
				name += "/"
			}
			c.Text(x+10, y+22, Fit(name, tw-20, 14, true), 14, true, tone.FG)
			sub := sz(t.Size)
			if t.Verdict == "removable" {
				sub += " · safe to clear"
			} else if t.Verdict == "review" {
				sub += " · review"
			}
			if th > 50 {
				c.Text(x+10, y+40, Fit(sub, tw-20, 12, false), 12, false, tone.Mute)
			}
		}
	}
	c.Text(pad, float64(H)+60, "busboy map · one level · green = safe to clear, amber = review", 11, false, mute)
	return c.PNG()
}
