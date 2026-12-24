package layout

import (
	"math"
	"testing"
)

// Every positive size gets one rectangle; areas are proportional,
// they fill the parent, stay inside it and never overlap.
func TestLayoutSquarifyProportionalAndTiling(t *testing.T) {
	cases := []struct {
		sizes []float64
		w, h  float64
	}{
		{[]float64{6, 6, 4, 3, 2, 2, 1}, 600, 400},
		{[]float64{100, 50, 25, 12, 6, 3, 1, 1, 1}, 800, 300},
		{[]float64{5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5}, 300, 700},
		{[]float64{1}, 200, 100},
		{[]float64{9, 0, 1, -3}, 640, 480},
	}
	for ci, c := range cases {
		rs := Squarify(c.sizes, 10, 20, c.w, c.h)
		pos, sum := 0, 0.0
		for _, s := range c.sizes {
			if s > 0 {
				pos++
				sum += s
			}
		}
		if len(rs) != pos {
			t.Fatalf("case %d: %d rects for %d positive sizes", ci, len(rs), pos)
		}
		area := 0.0
		for i, r := range rs {
			want := c.sizes[r.Index] / sum * c.w * c.h
			if math.Abs(r.W*r.H-want) > 1e-6*c.w*c.h {
				t.Errorf("case %d: rect %d area %.3f want %.3f", ci, i, r.W*r.H, want)
			}
			if r.X < 10-1e-9 || r.Y < 20-1e-9 || r.X+r.W > 10+c.w+1e-6 || r.Y+r.H > 20+c.h+1e-6 {
				t.Errorf("case %d: rect %d outside parent: %+v", ci, i, r)
			}
			area += r.W * r.H
			for j := i + 1; j < len(rs); j++ {
				q := rs[j]
				ox := math.Min(r.X+r.W, q.X+q.W) - math.Max(r.X, q.X)
				oy := math.Min(r.Y+r.H, q.Y+q.H) - math.Max(r.Y, q.Y)
				if ox > 1e-6 && oy > 1e-6 {
					t.Errorf("case %d: rects %d and %d overlap", ci, i, j)
				}
			}
		}
		if math.Abs(area-c.w*c.h) > 1e-6*c.w*c.h {
			t.Errorf("case %d: covered %.2f of %.2f", ci, area, c.w*c.h)
		}
		if rs[0].Index != argmax(c.sizes) {
			t.Errorf("case %d: biggest is not first", ci)
		}
	}
}

func argmax(s []float64) int {
	b := 0
	for i := range s {
		if s[i] > s[b] {
			b = i
		}
	}
	return b
}

// Tones always keep text and muted text at WCAG AA on the fill.
func TestLayoutTonesReachAA(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for i := 0; i <= 20; i++ {
			tt := float64(i) / 20
			for _, tone := range []Tone{InkTone(tt, dark), HueTone(208, 1, tt, dark), HueTone(282, 1, tt, dark)} {
				if Contrast(tone.BG, tone.FG) < 4.5 || Contrast(tone.BG, tone.Mute) < 4.5 {
					t.Fatalf("tone below AA at t=%.2f dark=%v: %+v", tt, dark, tone)
				}
			}
		}
	}
}
