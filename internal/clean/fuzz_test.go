package clean

import "testing"

// FuzzParseAge: ParseAge never panics and never returns a negative age.
func FuzzParseAge(f *testing.F) {
	for _, s := range []string{"7d", "12h", "2w", "30m", "", "-1d", "99999999999999999999d", "d", "1.5d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if d, err := ParseAge(s); err == nil && d < 0 {
			t.Fatalf("ParseAge(%q) = %v", s, d)
		}
	})
}
