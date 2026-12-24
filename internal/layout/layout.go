// Package layout holds Busboy's treemap math: the squarified layout
// (Bruls, Huizing, van Wijk) and the colour tones. The HTML page carries a
// line-for-line JavaScript port of the same functions; parity tests in
// internal/diskmap run both on the same inputs and require identical output,
// so the terminal view and the page always draw the same picture.
package layout

import (
	"math"
	"sort"
)

// Rect is one laid-out item. Index points back into the input sizes.
type Rect struct {
	Index      int
	X, Y, W, H float64
}

// Squarify tiles the rectangle (x, y, w, h) with one rectangle per positive
// size, each with area proportional to its size, biggest first. Items with a
// size of zero or less get no rectangle.
func Squarify(sizes []float64, x, y, w, h float64) []Rect {
	var out []Rect
	idx := make([]int, 0, len(sizes))
	for i, s := range sizes {
		if s > 0 {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return sizes[idx[a]] > sizes[idx[b]] })
	if len(idx) == 0 || w <= 0 || h <= 0 {
		return out
	}
	sum := 0.0
	for _, i := range idx {
		sum += sizes[i]
	}
	scale := w * h / sum
	areas := make([]float64, len(idx))
	for k, i := range idx {
		areas[k] = sizes[i] * scale
	}
	worst := func(row []float64, side float64) float64 {
		s, mx, mn := 0.0, math.Inf(-1), math.Inf(1)
		for _, a := range row {
			s += a
			if a > mx {
				mx = a
			}
			if a < mn {
				mn = a
			}
		}
		s2, d2 := s*s, side*side
		return math.Max(d2*mx/s2, s2/(d2*mn))
	}
	cx, cy, cw, ch, i := x, y, w, h, 0
	for i < len(areas) {
		if cw <= 0 || ch <= 0 {
			break
		}
		side := math.Min(cw, ch)
		row := []float64{areas[i]}
		j := i + 1
		for j < len(areas) {
			cand := append(append([]float64{}, row...), areas[j])
			if worst(cand, side) <= worst(row, side) {
				row = cand
				j++
			} else {
				break
			}
		}
		rs := 0.0
		for _, a := range row {
			rs += a
		}
		if cw >= ch { // vertical strip on the left
			sw := math.Min(rs/ch, cw)
			yy := cy
			for k, a := range row {
				hh := 0.0
				if sw > 0 {
					hh = a / sw
				}
				out = append(out, Rect{Index: idx[i+k], X: cx, Y: yy, W: sw, H: hh})
				yy += hh
			}
			cx += sw
			cw -= sw
		} else { // horizontal strip on top
			sh := math.Min(rs/cw, ch)
			xx := cx
			for k, a := range row {
				ww := 0.0
				if sh > 0 {
					ww = a / sh
				}
				out = append(out, Rect{Index: idx[i+k], X: xx, Y: cy, W: ww, H: sh})
				xx += ww
			}
			cy += sh
			ch -= sh
		}
		i += len(row)
	}
	return out
}

// RGB is a colour with 0-255 channels (kept as floats, like the page does).
type RGB [3]float64

// Tone is a tile fill plus text colours that reach WCAG AA (4.5:1) on it.
type Tone struct{ BG, FG, Mute RGB }

func relLum(c RGB) float64 {
	f := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c[0]) + 0.7152*f(c[1]) + 0.0722*f(c[2])
}

// Contrast is the WCAG contrast ratio of two colours.
func Contrast(a, b RGB) float64 {
	l1, l2 := relLum(a), relLum(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// Mix blends a toward b by t.
func Mix(a, b RGB, t float64) RGB {
	return RGB{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, a[2] + (b[2]-a[2])*t}
}

// HSL converts hue (degrees), saturation and lightness (percent) to RGB.
func HSL(h, s, l float64) RGB {
	s /= 100
	l /= 100
	k := func(n float64) float64 { return math.Mod(n+h/30, 12) }
	a := s * math.Min(l, 1-l)
	f := func(n float64) float64 {
		return l - a*math.Max(-1, math.Min(k(n)-3, math.Min(9-k(n), 1)))
	}
	return RGB{255 * f(0), 255 * f(8), 255 * f(4)}
}

var (
	white  = RGB{255, 255, 255}
	inkTxt = RGB{20, 22, 26}
)

// ToneFor picks white or ink text and nudges bg until both text colours pass 4.5:1.
func ToneFor(bg RGB) Tone {
	fg := white
	for i := 0; ; i++ {
		cw, cd := Contrast(bg, white), Contrast(bg, inkTxt)
		if cw >= cd {
			fg = white
			if cw >= 4.6 {
				break
			}
			bg = Mix(bg, RGB{0, 0, 0}, 0.04)
		} else {
			fg = inkTxt
			if cd >= 4.6 {
				break
			}
			bg = Mix(bg, white, 0.04)
		}
		if i+1 > 60 {
			break
		}
	}
	mute := fg
	for m := 0.3; m > 0; m -= 0.05 {
		c := Mix(fg, bg, m)
		if Contrast(bg, c) >= 4.6 {
			mute = c
			break
		}
	}
	return Tone{BG: bg, FG: fg, Mute: mute}
}

// InkTone is the Everything-tab ramp: t in [0,1], bigger = deeper ink (light)
// or brighter (dark).
func InkTone(t float64, dark bool) Tone {
	if dark {
		return ToneFor(Mix(RGB{34, 37, 42}, RGB{205, 209, 216}, t))
	}
	return ToneFor(Mix(RGB{236, 238, 241}, RGB{24, 26, 31}, t))
}

// HueTone is the By type ramp: one muted hue per group.
func HueTone(h, sMul, t float64, dark bool) Tone {
	s := (15 + 9*t) * sMul
	l := 91 - 60*t
	if dark {
		l = 20 + 26*t
	}
	return ToneFor(HSL(h, s, l))
}
