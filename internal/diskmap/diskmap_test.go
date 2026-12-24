package diskmap_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
)

// Everything below writes only inside t.TempDir().

func put(t *testing.T, root, rel string, n int) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func opts() diskmap.Options { return diskmap.Options{Depth: 8} } // no roll-up

func build(t *testing.T, root string, o diskmap.Options) *diskmap.Map {
	t.Helper()
	m, err := diskmap.Build(context.Background(), root, o)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func walkNodes(n *diskmap.Node, f func(*diskmap.Node)) {
	f(n)
	for _, c := range n.Children {
		walkNodes(c, f)
	}
}

// Sizes aggregate up the tree and match the scanner's own measurement.
func TestMapTreeAggregation(t *testing.T) {
	root := core.Canonical(t.TempDir())
	put(t, root, "a/x.bin", 100_000)
	put(t, root, "a/b/y.bin", 200_000)
	put(t, root, "c/z.bin", 50_000)
	m := build(t, root, opts())
	if want := core.Measure(context.Background(), root).Bytes; m.TotalSize != want {
		t.Fatalf("total %d, Measure says %d", m.TotalSize, want)
	}
	if m.Files != 3 {
		t.Fatalf("files = %d", m.Files)
	}
	walkNodes(m.Tree, func(n *diskmap.Node) {
		var sum int64
		for _, c := range n.Children {
			sum += c.Size
		}
		if len(n.Children) > 0 && (sum > n.Size || n.Size-sum > 1<<16) {
			t.Errorf("%s: size %d vs children %d", n.Path, n.Size, sum)
		}
	})
	a := m.Find(filepath.Join(root, "a"))
	b := m.Find(filepath.Join(root, "a", "b"))
	if a == nil || b == nil || a.Size < 300_000 || b.Size < 200_000 || a.Size <= b.Size {
		t.Fatalf("a=%v b=%v", a, b)
	}
}

// A file with two hardlinks is counted once.
func TestMapHardlinksCountedOnce(t *testing.T) {
	root := core.Canonical(t.TempDir())
	f := put(t, root, "d1/f.bin", 400_000)
	if err := os.MkdirAll(filepath.Join(root, "d2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f, filepath.Join(root, "d2", "g.bin")); err != nil {
		t.Skip("hardlinks unsupported:", err)
	}
	m := build(t, root, opts())
	var big, zero int
	walkNodes(m.Tree, func(n *diskmap.Node) {
		if n.Kind == "file" && n.Size >= 400_000 {
			big++
		}
		if n.Kind == "file" && n.Size == 0 {
			zero++
		}
	})
	if big != 1 || zero != 1 {
		t.Fatalf("big=%d zero=%d", big, zero)
	}
	if m.TotalSize >= 600_000 {
		t.Fatalf("total %d counts the file twice", m.TotalSize)
	}
}

// Symlinks are measured as links and never followed.
func TestMapSymlinksNotFollowed(t *testing.T) {
	base := core.Canonical(t.TempDir())
	outside := filepath.Join(base, "outside")
	put(t, outside, "huge.bin", 5_000_000)
	root := filepath.Join(base, "root")
	put(t, root, "real/small.bin", 10_000)
	if err := os.Symlink(outside, filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "reallink")); err != nil {
		t.Fatal(err)
	}
	m := build(t, root, opts())
	if m.TotalSize > 1_000_000 {
		t.Fatalf("followed a symlink: total %d", m.TotalSize)
	}
	for _, name := range []string{"dirlink", "reallink"} {
		n := m.Find(filepath.Join(root, name))
		if n == nil || n.Kind != "link" || len(n.Children) != 0 {
			t.Fatalf("%s: %+v", name, n)
		}
	}
}

// Small children roll up into one "other" node, parent size unchanged.
func TestMapRollupSmallChildren(t *testing.T) {
	root := core.Canonical(t.TempDir())
	put(t, root, "big1.bin", 900_000)
	put(t, root, "big2.bin", 800_000)
	for i := 0; i < 8; i++ {
		put(t, root, filepath.Join("small", string(rune('a'+i))+".bin"), 5_000)
	}
	full := build(t, root, opts())
	o := opts()
	o.MaxChildren = 2
	m := build(t, root, o)
	if m.TotalSize != full.TotalSize {
		t.Fatal("rollup changed the total")
	}
	if len(m.Tree.Children) != 3 {
		t.Fatalf("root children = %d", len(m.Tree.Children))
	}
	// the "small" dir has 8 files; with MaxChildren 2 it keeps 2 + other(6)
	small := m.Find(filepath.Join(root, "small"))
	var other *diskmap.Node
	for _, c := range small.Children {
		if c.Kind == "other" {
			other = c
		}
	}
	if len(small.Children) != 3 || other == nil || other.Count != 6 || other.Name != "6 smaller items" {
		t.Fatalf("small = %+v", small.Children)
	}
	// byte floor
	o = opts()
	o.FloorBytes = 100_000
	m = build(t, root, o)
	if sm := m.Find(filepath.Join(root, "small")); sm == nil || sm.Kind != "dir" {
		t.Fatalf("dir should be kept or rolled consistently: %v", sm)
	}
	var kids int
	var visit func(n *diskmap.Node)
	visit = func(n *diskmap.Node) { // an "other" node's children are its shallow list, not tree nodes
		if n.Kind == "file" && n.Size < 100_000 {
			kids++
		}
		if n.Kind == "other" {
			return
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(m.Tree)
	if kids != 0 {
		t.Fatal("files under the floor should be rolled up")
	}
}

// Verdicts, labels and reason codes land on matching nodes; pinned
// items stay visible even below the depth limit.
func TestMapVerdictOverlay(t *testing.T) {
	root := core.Canonical(t.TempDir())
	deep := filepath.Join(root, "l1", "l2", "l3", "node_modules")
	put(t, deep, "pkg/a.js", 200_000)
	put(t, root, "keepme/w.txt", 100_000)
	put(t, root, "docs/readme.txt", 10)
	items := []core.Item{
		{Path: deep, Verdict: core.Removable, SizeBytes: 1234, Category: "dev.node_modules", Label: "Stale node_modules",
			Reasons: []core.Reason{{Code: core.RegenerableByRule, Severity: core.Proof, Message: "Regenerable"}, {Code: core.CategoryMatch, Severity: core.Info}}},
		{Path: filepath.Join(root, "keepme"), Verdict: core.Keep, Reasons: []core.Reason{{Code: core.UniqueCommits, Severity: core.Block, Message: "1 commit only here"}}},
		{Path: filepath.Join(root, "gone"), Verdict: core.Review}, // not on disk: ignored
		{Path: "/elsewhere/x", Verdict: core.Review},
	}
	o := diskmap.Options{Depth: 1, Pins: diskmap.PinsFor(root, items)}
	m := build(t, root, o)
	n := diskmap.Overlay(m, items)
	if n != 2 {
		t.Fatalf("annotated %d nodes", n)
	}
	d := m.Find(deep)
	if d == nil || d.Path != deep || d.Verdict != "removable" || d.Category != "dev.node_modules" || d.Label != "Stale node_modules" {
		t.Fatalf("deep node: %+v", d)
	}
	if len(d.Reasons) != 1 || d.Reasons[0].Code != core.RegenerableByRule {
		t.Fatalf("reasons (info must be dropped): %+v", d.Reasons)
	}
	if k := m.Find(filepath.Join(root, "keepme")); k.Verdict != "keep" || k.Reasons[0].Code != core.UniqueCommits {
		t.Fatalf("keepme: %+v", k)
	}
	if m.Summary.Removable != 1 || m.Summary.RemovableBytes != 1234 || m.Summary.Keep != 1 {
		t.Fatalf("summary %+v", m.Summary)
	}
	// depth limit still applies to unpinned paths
	if docs := m.Find(filepath.Join(root, "docs")); docs != nil && len(docs.Children) != 0 {
		t.Fatalf("docs should be a leaf at depth 1: %+v", docs.Children)
	}
}

func TestMapOverlayStaleRegistrations(t *testing.T) {
	root := core.Canonical(t.TempDir())
	put(t, root, "reused/data.bin", 100_000)
	path := filepath.Join(root, "reused")
	live := core.Item{
		Path: path, Kind: "worktree", Verdict: core.Keep, SizeBytes: 1234, Category: "worktree", Label: "Live worktree",
		Reasons: []core.Reason{{Code: core.UniqueCommits, Severity: core.Block, Message: "1 commit only here"}},
	}
	stale := core.Item{
		Path: path + string(filepath.Separator) + ".", Kind: "stale_registration", Verdict: core.Review,
		Category: "stale", Label: "Stale registration",
	}
	for _, tc := range []struct {
		name  string
		items []core.Item
	}{
		{"stale after live", []core.Item{live, stale}},
		{"stale before live", []core.Item{stale, live}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := build(t, root, opts())
			if n := diskmap.Overlay(m, tc.items); n != 1 {
				t.Fatalf("annotated %d nodes, want 1", n)
			}
			node := m.Find(path)
			if node == nil || node.Verdict != string(live.Verdict) || node.Category != live.Category || node.Label != live.Label {
				t.Fatalf("node: %+v", node)
			}
			wantReason := diskmap.NodeReason{Code: core.UniqueCommits, Severity: string(core.Block), Message: "1 commit only here"}
			if len(node.Reasons) != 1 || node.Reasons[0] != wantReason {
				t.Fatalf("reasons: %+v, want [%+v]", node.Reasons, wantReason)
			}
			if want := (diskmap.Summary{Keep: 1, KeepBytes: live.SizeBytes}); m.Summary != want {
				t.Fatalf("summary: %+v, want %+v", m.Summary, want)
			}
		})
	}
	t.Run("stale only", func(t *testing.T) {
		later := stale
		later.Path = path
		later.Verdict = core.Removable
		later.Label = "Another stale registration"
		m := build(t, root, opts())
		if n := diskmap.Overlay(m, []core.Item{stale, later}); n != 1 {
			t.Fatalf("annotated %d nodes, want 1", n)
		}
		node := m.Find(path)
		if node == nil || node.Size == 0 || node.Verdict != string(stale.Verdict) || node.Label != stale.Label {
			t.Fatalf("node: %+v", node)
		}
		if m.Summary != (diskmap.Summary{}) {
			t.Fatalf("summary: %+v, want zero counts and bytes", m.Summary)
		}
	})
}

// Unreadable folders are marked, not fatal; a spent budget is flagged.
func TestMapUnreadableAndBudget(t *testing.T) {
	root := core.Canonical(t.TempDir())
	put(t, root, "ok/a.bin", 1000)
	locked := filepath.Join(root, "locked")
	put(t, root, "locked/secret.bin", 1000)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	if os.Geteuid() != 0 {
		m := build(t, root, opts())
		n := m.Find(locked)
		if n == nil || n.Note != "unreadable" || m.Unreadable != 1 {
			t.Fatalf("locked: %+v unreadable=%d", n, m.Unreadable)
		}
	}
	os.Chmod(locked, 0o755)
	o := opts()
	o.Budget = time.Nanosecond
	if m := build(t, root, o); !m.Incomplete {
		t.Fatal("expired budget must set incomplete")
	}
}

// faviconRe is the one allowed <link>: the inline Busboy mark as a data: URI.
var faviconRe = regexp.MustCompile(`<link rel="icon" type="image/svg\+xml" href="(__BUSBOY_FAVICON__|data:image/svg\+xml;base64,[A-Za-z0-9+/=]+)">`)

func stripFavicon(s string) string { return faviconRe.ReplaceAllString(s, "") }

var urlRe = regexp.MustCompile(`(?i)(https?:|ftp:|//[a-z0-9.-]+\.[a-z]{2,}|\bsrc\s*=|<link\b|@import|url\()`)

// The HTML is self-contained: no URLs, no external loads, and data
// that contains "<" + "/script>" cannot break out of its tag.
func TestMapHTMLSelfContained(t *testing.T) {
	if urlRe.MatchString(stripFavicon(diskmap.Template())) {
		t.Fatalf("template has an external reference: %q", urlRe.FindString(stripFavicon(diskmap.Template())))
	}
	root := core.Canonical(t.TempDir())
	put(t, root, "evil<"+"/script><img src=x>/f.bin", 5000)
	m := build(t, root, opts())
	var buf bytes.Buffer
	if err := diskmap.RenderHTML(&buf, m); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	if strings.Contains(strings.ToLower(html), "http") {
		t.Fatal("output contains 'http'")
	}
	if strings.Count(html, "<"+"/script>") != 3 || strings.Contains(html, "<img") {
		t.Fatal("data escaped incorrectly")
	}
	start := strings.Index(html, `id="data">`) + len(`id="data">`)
	end := start + strings.Index(html[start:], "<"+"/script>")
	var back diskmap.Map
	if err := json.Unmarshal([]byte(html[start:end]), &back); err != nil || back.Schema != diskmap.SchemaVersion || back.Tree == nil {
		t.Fatalf("embedded data unreadable: %v", err)
	}
	if !strings.Contains(html, "id=\"tiles\"") {
		t.Fatal("no treemap container")
	}
}
