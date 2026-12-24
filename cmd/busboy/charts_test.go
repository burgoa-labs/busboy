package main

import (
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/storage"
)

func TestTreeTabsSwitchViews(t *testing.T) {
	root := &diskmap.Node{Name: "x", Path: "/x", Kind: "dir", Size: 30, Children: []*diskmap.Node{
		{Name: "a", Path: "/x/a", Kind: "dir", Size: 20}, {Name: "b", Path: "/x/b", Kind: "file", Size: 10}}}
	m := &diskmap.Map{Root: "/x", Tree: root, ByType: &diskmap.ByType{TotalSize: 30, Groups: []diskmap.Group{{ID: "caches", Label: "Caches", Size: 30}}}}
	v := newTreeView(m)
	if f := v.frame(100, 20); !strings.Contains(f, "1 Everything") || !strings.Contains(f, "a") {
		t.Fatal("first view should be the treemap")
	}
	v.key("2")
	if f := v.frame(100, 20); !strings.Contains(f, "Reading volume sizes") {
		t.Fatalf("storage view before data:\n%s", f)
	}
	v.setStorage(&storage.Report{Volumes: []storage.Volume{{Name: "Macintosh HD", Boot: true, Capacity: 100, Used: 60, Free: 40, Emoji: "💻"}}})
	if f := v.frame(100, 20); !strings.Contains(f, "Macintosh HD") {
		t.Fatalf("storage view:\n%s", f)
	}
	v.key("\t")
	if f := v.frame(100, 20); !strings.Contains(f, "Caches") || !strings.Contains(f, "By type") {
		t.Fatalf("by type view:\n%s", f)
	}
	v.key("\t")
	if v.view != 0 {
		t.Fatal("tab should wrap back to Everything")
	}
}
