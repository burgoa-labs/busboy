package core

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestMeterProgressText(t *testing.T) {
	var m Meter
	mk := m.Mark()
	if m.ProgressText(mk) != "" {
		t.Fatal("nothing counted yet should print nothing")
	}
	mk.At = time.Now().Add(-2 * time.Second)
	m.Add(12345, 3_210_000_000)
	got := m.ProgressText(mk)
	if !strings.HasPrefix(got, "12,345 files · 3.21 GB · ") || !strings.HasSuffix(got, "/s") {
		t.Fatalf("got %q", got)
	}
	for n, want := range map[int64]string{512: "512 B", 3400: "3.40 KB", 12_500_000: "12.5 MB", 410_000_000: "410 MB"} {
		if HumanBytes(n) != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", n, HumanBytes(n), want)
		}
	}
}

// Measure feeds the shared meter, so a scan that is still sizing one big
// folder shows a growing file count instead of 0.
func TestMeasureFeedsMeter(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		if err := writeFileN(dir+"/"+n, 5000); err != nil {
			t.Fatal(err)
		}
	}
	mk := Read.Mark()
	Measure(t.Context(), dir)
	files, bytes, _ := Read.Since(mk)
	if files < 3 || bytes < 15000 {
		t.Fatalf("meter saw %d files, %d bytes", files, bytes)
	}
}

func writeFileN(p string, n int) error { return os.WriteFile(p, make([]byte, n), 0o644) }
