package space

import "testing"

func TestSpaceFallbackToStatfs(t *testing.T) {
	oldI, oldOS := Important, GOOS
	defer func() { Important, GOOS = oldI, oldOS }()
	free, total := Statfs(t.TempDir())
	if free <= 0 || total <= 0 {
		t.Fatalf("statfs free %d total %d", free, total)
	}
	GOOS = "darwin"
	Important = func(string) (int64, bool) { return 0, false }
	if r := Read(t.TempDir()); r.Source != "statfs" || r.Available != r.Plain {
		t.Fatalf("failed osascript should fall back to statfs: %+v", r)
	}
	// a margin far above any change in free space between the two reads (other
	// packages' tests write and delete files meanwhile)
	Important = func(string) (int64, bool) { return free + 1<<40, true }
	if r := Read(t.TempDir()); r.Source != "macos_available" || r.Available < r.Plain {
		t.Fatalf("important usage should be used: %+v", r)
	}
	GOOS = "linux"
	called := false
	Important = func(string) (int64, bool) { called = true; return 1, true }
	if r := Read(t.TempDir()); r.Source != "statfs" || called {
		t.Fatalf("non-darwin must use statfs: %+v", r)
	}
}

func TestParseSwap(t *testing.T) {
	sw, ok := ParseSwap("total = 12288.00M  used = 11458.19M  free = 829.81M  (encrypted)\n")
	if !ok || sw.Total != 12288<<20 || sw.Used < 11458<<20 || sw.Used > 11459<<20 {
		t.Fatalf("%+v %v", sw, ok)
	}
	if _, ok := ParseSwap("garbage"); ok {
		t.Fatal("garbage parsed")
	}
}
