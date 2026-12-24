package chart

import (
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/storage"
)

func sample() *storage.Report {
	return &storage.Report{
		Volumes: []storage.Volume{
			{Name: "Macintosh HD", Mount: "/", Kind: "internal", Emoji: "💻", Boot: true, Capacity: 1000e9, Used: 600e9, Free: 380e9, Purgeable: 20e9},
			{Name: "External", Mount: "/Volumes/External", Kind: "external", Emoji: "💽", Capacity: 2000e9, Used: 1200e9, Free: 800e9},
			{Name: "Installer", Mount: "/Volumes/Installer", Kind: "image", Emoji: "💿", Capacity: 8e9, Used: 7e9, Free: 1e9},
		},
		BootUsed: 600e9,
		Categories: []storage.Category{
			{ID: "applications", Label: "Applications", Emoji: "🧩", Bytes: 100e9, Basis: storage.Measured},
			{ID: "documents", Label: "Documents", Emoji: "📄", Bytes: 200e9, Basis: storage.Estimated},
			{ID: "mail", Label: "Mail", Emoji: "✉️", Bytes: 0, Basis: storage.NotMeasured},
			{ID: "system_data", Label: "System Data", Emoji: "⚙️", Bytes: 300e9, Basis: storage.Remainder},
		},
		Busboy:     []storage.Group{{ID: "deps", Label: "Dependencies", Emoji: "📦", Bytes: 40e9, Removable: 10e9, Review: 5e9}},
		BusboyRoot: "/Users/x",
	}
}

func TestChartPlainHasNoEscapesOrEmoji(t *testing.T) {
	out := strings.Join(Storage(sample(), Plain(100)), "\n")
	if strings.Contains(out, "\x1b") || strings.ContainsAny(out, "💻📦█") {
		t.Fatalf("plain output has escapes, emoji or blocks:\n%s", out)
	}
	for _, want := range []string{"Macintosh HD", "≈", "Documents", "External", "1 other volume", "Dependencies", "#", "protected"} {
		if !strings.Contains(out, want) {
			t.Fatalf("plain output misses %q:\n%s", want, out)
		}
	}
}

func TestChartChatUsesBlocksWithoutEscapes(t *testing.T) {
	out := strings.Join(Storage(sample(), Chat(90)), "\n")
	if strings.Contains(out, "\x1b") {
		t.Fatal("chat output must not contain ANSI escapes")
	}
	if !strings.Contains(out, "█") || !strings.Contains(out, "░") || !strings.Contains(out, "📦") {
		t.Fatalf("chat output should use blocks and emoji:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if Width(l) > 90 {
			t.Fatalf("line wider than 90: %q (%d)", l, Width(l))
		}
	}
}

func TestChartTerminalIsColoured(t *testing.T) {
	out := strings.Join(Storage(sample(), Terminal(100)), "\n")
	if !strings.Contains(out, "\x1b[38;2;91;141;239m") || !strings.Contains(out, "●") {
		t.Fatal("terminal output should colour bars and category dots")
	}
}

func TestChartByTypeAndLevel(t *testing.T) {
	bt := &diskmap.ByType{TotalSize: 50e9, Groups: []diskmap.Group{
		{ID: "deps", Label: "Dependencies", Size: 30e9, ByVerdict: map[string]int64{"removable": 10e9},
			Items: []*diskmap.TypeItem{{Path: "/x/a/node_modules", Size: 20e9, Verdict: "removable"}, {Path: "/x/b/node_modules", Size: 10e9}}},
		{ID: "caches", Label: "Caches", Size: 20e9},
	}}
	out := strings.Join(ByType(bt, "/x", 3, Chat(100)), "\n")
	for _, want := range []string{"By type", "Dependencies", "/x/a/node_modules", "Caches", "10.0 GB safe"} {
		if !strings.Contains(out, want) {
			t.Fatalf("by type misses %q:\n%s", want, out)
		}
	}
	n := &diskmap.Node{Name: "x", Path: "/x", Kind: "dir", Size: 30, Children: []*diskmap.Node{
		{Name: "a", Path: "/x/a", Kind: "dir", Size: 20, Verdict: "removable"}, {Name: "b", Path: "/x/b", Kind: "file", Size: 10}}}
	lv := strings.Join(Level(n, 12, Chat(100)), "\n")
	if !strings.Contains(lv, "a/") || !strings.Contains(lv, "safe to clear") || strings.Contains(lv, "\x1b") {
		t.Fatalf("level:\n%s", lv)
	}
}
