package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatsLifetimeSavings(t *testing.T) {
	f := cacheFixture(t)
	_ = f
	code, out, errb := bb(t, "stats")
	if code != 0 || !strings.Contains(out, "Nothing cleaned yet") {
		t.Fatalf("empty stats: %d %s %s", code, out, errb)
	}
	if code, out, errb = bb(t, "clean", "--yes"); code != 0 {
		t.Fatalf("clean %d %s %s", code, out, errb)
	}
	log, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".busboy", "clean.log"))
	if err != nil || !strings.Contains(string(log), `"via":"clean"`) {
		t.Fatalf("event log missing via: %v %s", err, log)
	}
	code, out, errb = bb(t, "stats")
	for _, want := range []string{"Deleted for good", "In holding", "space freed after", "Biggest single win", "By category", "By tier", "Reinstalls avoided", "Time saved", "estimate", "Storage cost saved", "not set", "--price-per-gb", "Over time", "tracking since"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("NO_COLOR output has escapes")
	}
	code, out, _ = bb(t, "stats", "--json")
	var st map[string]any
	if json.Unmarshal([]byte(out), &st) != nil || st["schema"] != "busboy.stats.v1" {
		t.Fatalf("json: %s", out)
	}
	for _, k := range []string{"freed_bytes", "holding_bytes", "items_cleaned", "cleanups", "biggest_win", "by_category", "by_tier", "reinstalls_avoided", "time_saved_minutes_estimate", "price_per_gb", "storage_cost_saved_estimate", "timeline", "tracking_since"} {
		if _, ok := st[k]; !ok {
			t.Errorf("json lacks %s", k)
		}
	}
	if st["price_per_gb"] != nil || st["storage_cost_saved_estimate"] != nil {
		t.Error("cost must be unset by default")
	}
	if st["holding_bytes"].(float64) <= 0 {
		t.Error("holding bytes should be > 0 after clean")
	}
	if code, _, _ = bb(t, "empty", "--yes"); code != 0 {
		t.Fatal("empty")
	}
	_, out, _ = bb(t, "stats", "--json")
	json.Unmarshal([]byte(out), &st)
	if st["freed_bytes"].(float64) <= 0 || st["holding_bytes"].(float64) != 0 {
		t.Errorf("after empty: freed %v holding %v", st["freed_bytes"], st["holding_bytes"])
	}
	bb(t, "stats", "--price-per-gb", "0.25")
	_, out, _ = bb(t, "stats")
	if !strings.Contains(out, "$0.25/GB") || strings.Contains(out, "not set") {
		t.Errorf("price not applied:\n%s", out)
	}
	html := filepath.Join(t.TempDir(), "s.html")
	png := filepath.Join(t.TempDir(), "s.png")
	if code, out, errb = bb(t, "stats", "--html", html, "--png", png); code != 0 {
		t.Fatalf("export %d %s %s", code, out, errb)
	}
	b, _ := os.ReadFile(html)
	if !strings.Contains(string(b), `data-v="stats"`) || !strings.Contains(string(b), `"schema":"busboy.stats.v1"`) {
		t.Error("html lacks stats view")
	}
	if fi, err := os.Stat(png); err != nil || fi.Size() < 1000 {
		t.Error("png missing")
	}
}

func TestHelpGroups(t *testing.T) {
	var out strings.Builder
	_ = out
	code, o, _ := bb(t, "help")
	if code != 0 {
		t.Fatal(code)
	}
	last := -1
	for _, g := range []string{"Everyday:", "Dev sessions:", "Look around:", "Clean up:", "Setup:"} {
		i := strings.Index(o, "\n"+g)
		if i < last {
			t.Fatalf("group %s missing or out of order:\n%s", g, o)
		}
		last = i
	}
	if !strings.Contains(o, "stats, rm") || !strings.Contains(o, "restore, empty, access") {
		t.Errorf("--json line incomplete:\n%s", o)
	}
}
