package core

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzWithin: Within never says a path is inside a root it only shares a prefix
// with (/a/bc is not inside /a/b), and every path is within itself and within /.
func FuzzWithin(f *testing.F) {
	f.Add("/a/b", "/a/bc")
	f.Add("/Users/x/code", "/Users/x")
	f.Add("/", "/")
	f.Add("/a/b/../c", "/a")
	f.Fuzz(func(t *testing.T, p, root string) {
		p, root = filepath.Clean("/"+p), filepath.Clean("/"+root)
		if !Within(p, p) || !Within(p, "/") {
			t.Fatalf("%q not within itself or /", p)
		}
		if Within(p, root) && p != root && root != "/" && !strings.HasPrefix(p, root+"/") {
			t.Fatalf("Within(%q, %q) without a separator boundary", p, root)
		}
	})
}
