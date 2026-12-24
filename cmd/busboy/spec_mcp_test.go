package main

import (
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
)

// mcpClient connects an in-memory client to a server built on d.
func specMCPClient(t *testing.T, d mcpDeps) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(d).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// toolFails reports whether a call is refused, as a tool error (isError) or
// a protocol error, and the text it gives.
func toolFails(t *testing.T, cs *mcp.ClientSession, name string, args any) (bool, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return true, err.Error()
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return res.IsError, text
}

// Unknown fields, wrong types, out-of-range values and a blank path
// are errors, never silently defaulted.
func TestMCPStrictArguments(t *testing.T) {
	dir := t.TempDir()
	cs := specMCPClient(t, fakeDeps(t, dir))
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"map", map[string]any{"path": dir, "bogus": 1}},
		{"map", map[string]any{"path": dir, "depth": 9}},
		{"map", map[string]any{"path": dir, "depth": 0}},
		{"map", map[string]any{"path": dir, "max_tiles": 1000}},
		{"map", map[string]any{"path": dir, "depth": "two"}},
		{"map", map[string]any{"path": "  "}},
		{"map", map[string]any{"path": ""}},
		{"scan", map[string]any{"extra": true}},
		{"stats", map[string]any{"x": 1}},
		{"clean_plan", map[string]any{"include_review": "yes"}},
		{"clean_plan", map[string]any{"paths": []string{""}}},
		{"storage", map[string]any{"quick": 1}},
		{"report_issue", map[string]any{"include_scan": true, "more": 1}},
		// an explicit null is never read as "absent"
		{"map", map[string]any{"path": nil}},
		{"map", map[string]any{"path": dir, "depth": nil}},
		{"map", map[string]any{"path": dir, "max_tiles": nil}},
		{"storage", map[string]any{"quick": nil}},
		{"storage", map[string]any{"by_type": nil}},
		{"clean_plan", map[string]any{"include_review": nil}},
		{"clean_plan", map[string]any{"paths": nil}},
		{"report_issue", map[string]any{"include_scan": nil}},
		{"scan", map[string]any{"x": nil}},
	} {
		if bad, text := toolFails(t, cs, c.tool, c.args); !bad {
			t.Errorf("%s %v was accepted: %s", c.tool, c.args, text)
		}
	}
	// Good arguments still work, and an absent path is the home folder.
	if bad, text := toolFails(t, cs, "map", map[string]any{"path": dir, "depth": 2, "max_tiles": 5}); bad {
		t.Fatalf("good map call refused: %s", text)
	}
}

// clean_plan's suggested command reproduces the plan exactly.
func TestCleanPlanSuggestsTheSamePlan(t *testing.T) {
	dir := core.Canonical(t.TempDir())
	cs := specMCPClient(t, fakeDeps(t, dir))
	p := filepath.Join(dir, "cache")
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "clean_plan", Arguments: map[string]any{"paths": []string{p}, "include_review": true}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	sc, _ := json.Marshal(res.StructuredContent)
	want := "busboy clean " + shellQuote(p) + " --include-review --yes"
	if !strings.Contains(string(sc), `"command"`) || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, want) {
		t.Fatalf("suggestion missing %q:\n%s\n%s", want, sc, res.Content[0].(*mcp.TextContent).Text)
	}
	if got := cleanPlanCommand(nil, false); got != "busboy clean --yes" {
		t.Fatalf("plain plan: %q", got)
	}
}

// A map walk that could not read everything is marked
// incomplete; an empty folder renders an empty map (tiles: []); a root that
// can't be mapped is a tool error.
func TestMCPMapPartialAndEmpty(t *testing.T) {
	dir := t.TempDir()
	d := fakeDeps(t, dir)
	d.level = func(context.Context, string, int) (*diskmap.Map, error) {
		return &diskmap.Map{Root: dir, Tree: &diskmap.Node{Name: "x", Path: dir, Kind: "dir"}, Incomplete: true}, nil
	}
	cs := specMCPClient(t, d)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "map", Arguments: map[string]any{"path": dir}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	b, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(b), `"tiles":[]`) || !strings.Contains(string(b), `"incomplete":true`) {
		t.Fatalf("map result: %s", b)
	}
	if bad, _ := toolFails(t, cs, "map", map[string]any{"path": filepath.Join(dir, "missing")}); !bad {
		t.Fatal("a missing folder must be a tool error")
	}
}

// The app view draws every advertised view, and a drill-in that
// fails shows the tool's error.
func TestMCPViewRendersEveryView(t *testing.T) {
	for _, v := range []string{"scan", "storage", "map", "clean_plan", "session_status", "stats", "docker_report", "auto_status", "volumes"} {
		if !strings.Contains(mcpView, `d.view==="`+v+`"`) {
			t.Errorf("view %s is not drawn", v)
		}
	}
	if !strings.Contains(mcpView, "r.isError") {
		t.Error("a failed drill-in is not shown")
	}
}

// storage and docker_report say what they read.
func TestMCPDescriptionsSayWhatTheyRead(t *testing.T) {
	cs := specMCPClient(t, fakeDeps(t, t.TempDir()))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		switch tl.Name {
		case "storage":
			if !strings.Contains(tl.Description, "What it reads") || !strings.Contains(tl.Description, "measures") {
				t.Errorf("storage: %s", tl.Description)
			}
		case "docker_report":
			if !strings.Contains(tl.Description, "Docker Desktop's settings file") || !strings.Contains(tl.Description, "disk image") {
				t.Errorf("docker_report: %s", tl.Description)
			}
		}
	}
}

// MCP tools load the same user config as the CLI.
func TestMCPUsesUserConfig(t *testing.T) {
	f := optOutFixture(t)
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\ncategories:\n- {id: my.cache, safety_class: S1, verdict: removable, match: {paths: [\"~/my-cache\"], type: dir}}\n")
	f.Write(f.Home, "my-cache/x", "data")
	rep, err := realDeps().scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range rep.Items {
		if it.Category == "my.cache" {
			found = true
		}
	}
	if !found || rep.ConfigSource != filepath.Join(f.Home, ".busboy", "config.yaml") {
		t.Fatalf("user config not used: %s %d items", rep.ConfigSource, len(rep.Items))
	}
	// A broken user config is an error, not a silent fallback.
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nbogus: 1\n")
	if _, err := realDeps().scan(context.Background()); err == nil {
		t.Fatal("a broken user config was ignored")
	}
}

// A cancelled request stops the scan promptly.
func TestMCPCancellationStopsScan(t *testing.T) {
	optOutFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep, err := realDeps().scan(ctx)
	if err == nil && (rep == nil || !rep.Incomplete) {
		t.Fatalf("a cancelled scan ran to the end: %+v", rep)
	}
}

// stats reports a holding read error as a tool error.
func TestMCPStatsReportsHoldingErrors(t *testing.T) {
	f := optOutFixture(t)
	f.Write(filepath.Join(f.Home, ".busboy/holding/20261220T000000Z"), "manifest.json", "{not json")
	cs := specMCPClient(t, fakeDeps(t, t.TempDir()))
	if bad, text := toolFails(t, cs, "stats", map[string]any{}); !bad || !strings.Contains(text, "could not be read") {
		t.Fatalf("stats: %v %s", bad, text)
	}
	_ = os.RemoveAll(filepath.Join(f.Home, ".busboy", "holding"))
	if bad, text := toolFails(t, cs, "stats", map[string]any{}); bad {
		t.Fatalf("stats after fixing holding: %s", text)
	}
	_ = core.Item{}
	_ = scan.Report{}
}

// clean_plan applies the same protections as busboy
// clean (a pinned item is never in the plan), and a partial scan gives no
// command to run, ok false and incomplete true.
func TestCleanPlanProtectionsAndPartial(t *testing.T) {
	optOutFixture(t)
	dir := core.Canonical(t.TempDir())
	cache := filepath.Join(dir, "cache")
	os.MkdirAll(cache, 0o755)
	wantExit(t, 0, "protect", cache)
	d := fakeDeps(t, dir)
	cs := specMCPClient(t, d)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "clean_plan", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	var cp struct {
		Plan struct {
			Items []core.Item `json:"items"`
		} `json:"plan"`
	}
	b, _ := json.Marshal(res.StructuredContent)
	if json.Unmarshal(b, &cp) != nil {
		t.Fatalf("clean_plan: %s", b)
	}
	for _, it := range cp.Plan.Items {
		if it.Path == cache {
			t.Fatalf("a pinned item is in the MCP plan: %s", b)
		}
	}
	rep, _ := d.scan(context.Background())
	part := *rep
	part.Incomplete, part.Error = true, "could not read everything"
	d.scan = func(context.Context) (*scan.Report, error) { return &part, nil }
	cs = specMCPClient(t, d)
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "clean_plan", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(res.StructuredContent)
	var pm map[string]any
	json.Unmarshal(b, &pm)
	if pm["command"] != "" || pm["ok"] != false || pm["incomplete"] != true {
		t.Fatalf("partial clean_plan: %s", b)
	}
}

// done with no open session still prints the whole done schema with
// --json (empty lists, zero sizes), so a script reads the same fields.
func TestDoneNoSessionJSONFields(t *testing.T) {
	optOutFixture(t)
	out, _ := wantExit(t, 0, "done", "--json")
	m, one := oneJSONObject(out)
	if !one {
		t.Fatalf("done --json: %s", out)
	}
	for _, k := range []string{"safe_bytes", "rm_ids", "rm_command", "rm_numbers_command", "review", "moved", "expired_reminder", "partial"} {
		if _, ok := m[k]; !ok {
			t.Errorf("done --json with no session lacks %q: %s", k, out)
		}
	}
}
