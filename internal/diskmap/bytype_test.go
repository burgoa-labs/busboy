package diskmap_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
)

func old(t *testing.T, p string, days int) {
	tm := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	filepath.Walk(p, func(q string, _ os.FileInfo, _ error) error { return os.Chtimes(q, tm, tm) })
}

func groups(m *diskmap.Map) map[string]diskmap.Group {
	out := map[string]diskmap.Group{}
	for _, g := range m.ByType.Groups {
		out[g.ID] = g
	}
	return out
}

func itemPaths(g diskmap.Group) map[string]diskmap.TypeItem {
	out := map[string]diskmap.TypeItem{}
	for _, it := range g.Items {
		out[it.Path] = *it
	}
	return out
}

// fixtureHome builds a fake home with one example of every group.
func fixtureHome(t *testing.T) string {
	home := core.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	mb := 1_000_000
	put(t, home, "Library/Caches/com.example.app/blob", 3*mb)
	put(t, home, ".cache/go-build/x", 2*mb)
	put(t, home, ".bun/install/cache/pkg", 2*mb)
	put(t, home, "code/app/node_modules/lib/index.js", 4*mb)
	put(t, home, "code/app/node_modules/.cache/babel/x", 1*mb)
	put(t, home, "go/pkg/mod/example.com/m@v1/f", 2*mb)
	put(t, home, "code/app/.next/build.js", 3*mb)
	put(t, home, "code/app/dist/bundle.js", 2*mb)
	put(t, home, "code/app/src/index.js", 1000)
	if out, err := exec.Command("git", "init", "-q", filepath.Join(home, "code/app")).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	os.WriteFile(filepath.Join(home, "code/app/.gitignore"), []byte(".next\ndist\nnode_modules\n"), 0o644)
	put(t, home, "loose/dist/not-a-repo.bin", 1*mb) // dist outside a git repo: not build output
	put(t, home, "Library/Containers/com.docker.docker/Data/Docker.raw", 5*mb)
	put(t, home, "vms/disk.qcow2", 2*mb)
	put(t, home, ".codex/sessions/s.json", 1*mb)
	put(t, home, ".codex/worktrees/wt/file", 2*mb)
	put(t, home, "code/app-worktrees/feature/file", 2*mb)
	put(t, home, "code/app-worktrees/feature/node_modules/lib/x.js", 3*mb) // inside an agent worktree: AI, not dependencies
	put(t, home, ".claude/projects/p.jsonl", 1*mb)
	put(t, home, "Library/Logs/app/log.txt", 1*mb)
	put(t, home, "Downloads/old.zip", 3*mb)
	put(t, home, "Downloads/new.zip", 1*mb)
	old(t, filepath.Join(home, "Downloads", "old.zip"), 120)
	put(t, home, "Movies/big.mov", 0) // sized below
	put(t, home, "Library/Application Support/BigApp/data", 4*mb)
	put(t, home, "Documents/notes.txt", 1000)
	return home
}

func buildHome(t *testing.T, home string) *diskmap.Map {
	m, err := diskmap.Build(context.Background(), home, diskmap.Options{Depth: 8, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Fixture paths land in the right groups.
func TestTypeClassification(t *testing.T) {
	home := fixtureHome(t)
	m := buildHome(t, home)
	g := groups(m)
	j := func(p string) string { return filepath.Join(home, p) }
	want := map[string][]string{
		diskmap.GroupCaches:       {"Library/Caches", ".cache", ".bun/install/cache"},
		diskmap.GroupDependencies: {"code/app/node_modules", "go/pkg/mod"},
		diskmap.GroupBuild:        {"code/app/.next", "code/app/dist"},
		diskmap.GroupDockerVMs:    {"Library/Containers/com.docker.docker", "vms/disk.qcow2"},
		diskmap.GroupAIAgents:     {".codex", "code/app-worktrees", ".claude"},
		diskmap.GroupLogsTemp:     {"Library/Logs"},
		diskmap.GroupDownloads:    {"Downloads/old.zip"},
		diskmap.GroupAppData:      {"Library/Application Support/BigApp"},
	}
	where := map[string]string{}
	for id, grp := range g {
		for p := range itemPaths(grp) {
			where[p] = id
		}
	}
	for id, paths := range want {
		for _, p := range paths {
			if where[j(p)] != id {
				t.Errorf("%s: got group %q, want %q", p, where[j(p)], id)
			}
		}
	}
	for _, p := range []string{"Downloads/new.zip", "loose/dist", "loose"} {
		if w := where[j(p)]; w != "" && w != diskmap.GroupOther {
			t.Errorf("%s should be Other, got %q", p, w)
		}
	}
	// node_modules/.cache is inside node_modules of the same... no: build vs dependencies.
	if w := where[j("code/app/node_modules/.cache")]; w != diskmap.GroupBuild {
		t.Errorf("node_modules/.cache should be build output, got %q", w)
	}
	_ = g
}

// Groups sum to the total and no byte is counted twice.
func TestTypeNoDoubleCounting(t *testing.T) {
	home := fixtureHome(t)
	m := buildHome(t, home)
	var sum int64
	seen := map[string]string{}
	for _, g := range m.ByType.Groups {
		var gs int64
		for _, it := range g.Items {
			gs += it.Size
			if prev, ok := seen[it.Path]; ok {
				t.Errorf("%s appears in %s and %s", it.Path, prev, g.ID)
			}
			seen[it.Path] = g.ID
		}
		if gs != g.Size && g.ID != diskmap.GroupOther {
			t.Errorf("%s: items sum %d, group size %d", g.ID, gs, g.Size)
		}
		sum += g.Size
	}
	if sum != m.TotalSize {
		t.Fatalf("groups sum %d, total %d", sum, m.TotalSize)
	}
	// nested: node_modules item excludes its .cache child, which is counted in build
	g := groups(m)
	nm := itemPaths(g[diskmap.GroupDependencies])[filepath.Join(home, "code/app/node_modules")]
	full := core.Measure(context.Background(), filepath.Join(home, "code/app/node_modules")).Bytes
	cache := itemPaths(g[diskmap.GroupBuild])[filepath.Join(home, "code/app/node_modules/.cache")]
	if cache.Size == 0 || nm.Size != full-cache.Size {
		t.Fatalf("node_modules item %d, full %d, nested cache %d", nm.Size, full, cache.Size)
	}
	deps := itemPaths(g[diskmap.GroupDependencies])
	if _, bad := deps[filepath.Join(home, "code/app-worktrees/feature/node_modules")]; bad {
		t.Fatal("node_modules inside an agent worktree should belong to AI agent leftovers")
	}
	// .codex/worktrees is absorbed by .codex (same group), not listed twice
	ai := itemPaths(g[diskmap.GroupAIAgents])
	if _, dup := ai[filepath.Join(home, ".codex/worktrees")]; dup {
		t.Fatal(".codex/worktrees listed separately inside .codex")
	}
}

// Single files >= 500 MB outside classified folders are large files.
func TestTypeLargeFiles(t *testing.T) {
	home := core.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	big := make([]byte, 1<<20)
	writeBig := func(rel string, mb int) {
		p := filepath.Join(home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		f, _ := os.Create(p)
		for i := 0; i < mb; i++ {
			f.Write(big)
		}
		f.Close()
	}
	writeBig("Movies/movie.mov", 520)
	writeBig("Movies/small.mov", 10)
	writeBig(".codex/huge.bin", 520) // inside AI leftovers: stays there
	m := buildHome(t, home)
	g := groups(m)
	lf := itemPaths(g[diskmap.GroupLargeFiles])
	if _, ok := lf[filepath.Join(home, "Movies/movie.mov")]; !ok {
		t.Fatalf("520 MB file not detected: %v", lf)
	}
	if _, ok := lf[filepath.Join(home, "Movies/small.mov")]; ok {
		t.Fatal("10 MB file counted as large")
	}
	if _, ok := lf[filepath.Join(home, ".codex/huge.bin")]; ok {
		t.Fatal("file inside a classified folder counted twice as large")
	}
	var sum int64
	for _, gr := range m.ByType.Groups {
		sum += gr.Size
	}
	if sum != m.TotalSize {
		t.Fatalf("sum %d total %d", sum, m.TotalSize)
	}
}

// Verdicts from the scan attach to type items with the same path.
func TestTypeVerdictsOnTypeItems(t *testing.T) {
	home := fixtureHome(t)
	m := buildHome(t, home)
	m.ByType.AttachVerdicts([]core.Item{{Path: filepath.Join(home, ".bun/install/cache"), Verdict: core.Removable, Category: "caches.bun"}})
	it := itemPaths(groups(m)[diskmap.GroupCaches])[filepath.Join(home, ".bun/install/cache")]
	if it.Verdict != "removable" || groups(m)[diskmap.GroupCaches].ByVerdict["removable"] != it.Size {
		t.Fatalf("verdict not attached: %+v", it)
	}
}

// The page has both tabs.
func TestTypeTemplateHasTabs(t *testing.T) {
	tpl := diskmap.Template()
	for _, w := range []string{"Everything", "By type", "function buildTypeTree(", "data-v=\"type\""} {
		if !contains(tpl, w) {
			t.Errorf("missing %s", w)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
