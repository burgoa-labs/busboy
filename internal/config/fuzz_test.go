package config

import (
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

// FuzzParse: no config text panics the parser, and whatever it accepts keeps the
// rule that only S1 categories may be removable. Run longer with:
// go test -fuzz FuzzParse -fuzztime 60s ./internal/config
func FuzzParse(f *testing.F) {
	f.Add(DefaultYAML)
	f.Add([]byte("version: 1\ncategories: []\n"))
	f.Add([]byte("{\"version\":1,\"categories\":[{\"id\":\"x\",\"safety_class\":\"S0\",\"verdict\":\"removable\"}]}"))
	f.Add([]byte("version: 1\nworktree_roots: [\"~/../../\", \"/\"]\n"))
	f.Add([]byte("\x00\xff: [[["))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := Parse(data, "fuzz")
		if err != nil {
			return
		}
		for _, cat := range c.Categories {
			if cat.Verdict == core.Removable && cat.SafetyClass != core.S1 {
				t.Fatalf("accepted removable %s with class %s", cat.ID, cat.SafetyClass)
			}
		}
	})
}
