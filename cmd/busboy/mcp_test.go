package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/storage"
)

func fakeDeps(t *testing.T, dir string) mcpDeps {
	rep := &scan.Report{Items: []core.Item{
		{Path: filepath.Join(dir, "cache"), Kind: "category", Label: "npm cache", Verdict: core.Removable, SizeBytes: 5e9},
		{Path: filepath.Join(dir, "wt"), Kind: "worktree", Verdict: core.Keep, SizeBytes: 2e9},
	}}
	rep.Totals = scan.Totals{Items: 2, Bytes: 7e9, ByVerdict: map[string]int{"removable": 1, "keep": 1}, BytesByVerdict: map[string]int64{"removable": 5e9, "keep": 2e9}}
	st := &storage.Report{Volumes: []storage.Volume{{Name: "Macintosh HD", Boot: true, Kind: "internal", Capacity: 500e9, Used: 300e9, Free: 200e9}},
		Categories: []storage.Category{{ID: "applications", Label: "Applications", Bytes: 100e9, Basis: storage.Measured}, {ID: "system_data", Label: "System Data", Bytes: 200e9, Basis: storage.Remainder}}}
	tree := &diskmap.Node{Name: "x", Path: dir, Kind: "dir", Size: 7e9, Children: []*diskmap.Node{
		{Name: "cache", Path: filepath.Join(dir, "cache"), Kind: "dir", Size: 5e9, Verdict: "removable"},
		{Name: "wt", Path: filepath.Join(dir, "wt"), Kind: "dir", Size: 2e9}}}
	return mcpDeps{
		scan:       func(context.Context) (*scan.Report, error) { return rep, nil },
		reportScan: func(context.Context) (*scan.Report, error) { return rep, nil },
		storage:    func(context.Context, bool) (*storage.Report, *diskmap.Map, error) { return st, nil, nil },
		level: func(context.Context, string, int) (*diskmap.Map, error) {
			return &diskmap.Map{Root: dir, Tree: tree}, nil
		},
	}
}

func TestMCPToolsReturnTextImageAndJSON(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "cache"), 0o755)
	before := snapshotDir(t, dir)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	d := fakeDeps(t, dir)
	held := filepath.Join(dir, "held")
	rep, _ := d.scan(ctx)
	rep.Items = append(rep.Items, core.Item{Path: held, Kind: "category", Verdict: core.Removable, SizeBytes: 3e9})
	scan.MarkHeldBack(rep, func(it core.Item) string {
		if it.Path == held {
			return "pinned"
		}
		return ""
	})
	d.level = func(context.Context, string, int) (*diskmap.Map, error) {
		tree := &diskmap.Node{Name: "x", Path: dir, Kind: "dir", Size: 8e9, Children: []*diskmap.Node{
			{Name: "cache", Path: filepath.Join(dir, "cache"), Kind: "dir", Size: 5e9, Verdict: "removable"},
			{Name: "held", Path: held, Kind: "dir", Size: 3e9, Verdict: "keep", HeldBack: "pinned"},
		}}
		return &diskmap.Map{Root: dir, Tree: tree}, nil
	}
	srv := newMCPServer(d)
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
		if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
			t.Fatalf("%s must be marked read-only", tl.Name)
		}
		ui, _ := tl.Meta["ui"].(map[string]any)
		if ui["resourceUri"] != ViewURI && tl.Name != "report_issue" { // report_issue is text only: no chart view
			t.Fatalf("%s lacks the MCP Apps resourceUri: %v", tl.Name, tl.Meta)
		}
	}
	if strings.Join(names, ",") != "auto_status,clean_plan,docker_report,map,report_issue,scan,session_status,stats,storage,volumes" {
		t.Fatalf("tools = %v (clean/empty/restore must not be exposed)", names)
	}
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"scan", nil, "Safe to clear"},
		{"storage", map[string]any{"quick": true}, "Macintosh HD"},
		{"map", map[string]any{"path": dir}, "cache/"},
		{"clean_plan", nil, "Dry run: nothing moved"},
		{"docker_report", nil, "nothing to report"},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.name, Arguments: c.args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", c.name, err, res)
		}
		if len(res.Content) != 2 {
			t.Fatalf("%s: want text + image, got %d parts", c.name, len(res.Content))
		}
		txt, ok := res.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(txt.Text, c.want) || strings.Contains(txt.Text, "\x1b") {
			t.Fatalf("%s text:\n%v", c.name, res.Content[0])
		}
		img, ok := res.Content[1].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/png" || !bytes.HasPrefix(img.Data, []byte("\x89PNG")) {
			t.Fatalf("%s: second part is not a PNG", c.name)
		}
		sc, ok := res.StructuredContent.(map[string]any)
		if !ok || sc["view"] != c.name {
			t.Fatalf("%s structured content: %T %v", c.name, res.StructuredContent, sc["view"])
		}
		if c.name == "scan" {
			report, _ := sc["report"].(map[string]any)
			raw, err := json.Marshal(report["totals"])
			if err != nil {
				t.Fatal(err)
			}
			var totals scan.Totals
			if err := json.Unmarshal(raw, &totals); err != nil {
				t.Fatal(err)
			}
			if totals.SafeToClear != 1 || totals.SafeToClearBytes != 5e9 || totals.HeldBack != 1 || totals.HeldBackBytes != 3e9 {
				t.Errorf("MCP scan lost the split totals: %s", raw)
			}
		}
		if c.name == "map" {
			tiles, _ := sc["tiles"].([]any)
			var found bool
			for _, raw := range tiles {
				tile, _ := raw.(map[string]any)
				if tile["path"] == held && tile["held_back"] == "pinned" && tile["verdict"] == "keep" {
					found = true
				}
			}
			if !found {
				t.Errorf("MCP map lost the held-back tile: %v", tiles)
			}
		}
	}
	rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: ViewURI})
	if err != nil || len(rr.Contents) != 1 || rr.Contents[0].MIMEType != ViewMIME || !strings.Contains(rr.Contents[0].Text, "ui/initialize") {
		t.Fatalf("view resource: %v %+v", err, rr)
	}
	if snapshotDir(t, dir) != before {
		t.Fatal("MCP tools changed files")
	}
}

func snapshotDir(t *testing.T, dir string) string {
	var b strings.Builder
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			b.WriteString(p + fi.ModTime().String() + "\n")
		}
		return nil
	})
	return b.String()
}
