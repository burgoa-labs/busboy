package stats

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setup(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".busboy"), 0o700)
	return filepath.Join(home, ".busboy")
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLogAndBackfill(t *testing.T) {
	d := setup(t)
	write(t, filepath.Join(d, "clean.log"),
		`{"action":"move","batch":"b1","path":"/h/a/.next","bytes":100,"time":"2026-11-02T10:00:00Z"}
{"action":"move","batch":"b1","path":"/h/b/node_modules","bytes":300,"time":"2026-11-02T10:00:01Z"}
{"action":"restore","batch":"b1","path":"/h/b/node_modules","time":"2026-11-03T10:00:00Z"}
{"action":"move","batch":"b2","path":"/h/c/.next","bytes":50,"time":"2026-11-10T10:00:00Z"}
{"action":"empty","batch":"b2","bytes":50,"items":1,"time":"2026-11-20T10:00:00Z"}
`)
	// b1's .next is still in holding; manifest backfills nothing new. b3 exists only as a manifest.
	write(t, filepath.Join(d, "holding", "b1", "manifest.json"), `{"id":"b1","items":[{"orig":"/h/a/.next","size":100,"kind":"category","verdict":"removable","category":"dev.build_artifacts","moved_at":"2026-11-02T10:00:00Z"}]}`)
	write(t, filepath.Join(d, "holding", "b3", "manifest.json"), `{"id":"b3","items":[{"orig":"/h/d/cache","size":70,"kind":"category","verdict":"removable","category":"caches.bun","moved_at":"2026-10-01T10:00:00Z"}]}`)
	if n := len(ReadLog()); n != 5 {
		t.Fatalf("log events = %d", n)
	}
	st := Build(time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))
	if st.FreedBytes != 50 || st.FreedItems != 1 {
		t.Errorf("freed = %d/%d", st.FreedBytes, st.FreedItems)
	}
	if st.HoldingBytes != 170 || st.HoldingItems != 2 {
		t.Errorf("holding = %d/%d", st.HoldingBytes, st.HoldingItems)
	}
	if st.ItemsCleaned != 3 || st.CleanedBytes != 220 || st.Cleanups != 3 {
		t.Errorf("cleaned = %d items %d bytes %d cleanups", st.ItemsCleaned, st.CleanedBytes, st.Cleanups)
	}
	if st.RestoredItems != 1 || st.ReinstallsSaved != 1 {
		t.Errorf("restored %d reinstalls %d", st.RestoredItems, st.ReinstallsSaved)
	}
	if st.BiggestWin == nil || st.BiggestWin.Bytes != 100 {
		t.Errorf("biggest = %+v", st.BiggestWin)
	}
	if st.Backfilled != 1 {
		t.Errorf("backfilled = %d", st.Backfilled)
	}
	if st.TrackingSince.Format("2006-01-02") != "2026-10-01" {
		t.Errorf("since = %v", st.TrackingSince)
	}
	if st.PricePerGB != nil || st.CostSaved != nil {
		t.Error("cost must be unset by default")
	}
	if st.TimeSavedMin != 6 || st.MinutesPerItem != 2 {
		t.Errorf("time = %v", st.TimeSavedMin)
	}
	if len(st.ByCategory) != 2 || len(st.ByTier) == 0 {
		t.Errorf("groups: %+v %+v", st.ByCategory, st.ByTier)
	}
	if err := SavePrice(0.5); err != nil {
		t.Fatal(err)
	}
	st = Build(time.Now())
	if st.CostSaved == nil || *st.CostSaved != 50/1e9*0.5 {
		t.Errorf("cost = %v", st.CostSaved)
	}
}
