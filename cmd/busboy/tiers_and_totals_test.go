package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/space"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func bbRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

// Flags documented in help work after the command, before it, and when
// the whole command line arrives as one argument (zsh doesn't split "$cmd").
func TestFlagsAccepted(t *testing.T) {
	f := testfix.New(t)
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	for _, args := range [][]string{
		{"now", "--json", "--config", cfg},
		{"--json", "now", "--config", cfg},
		{"now --json --config " + cfg},
	} {
		code, out, e := bb(t, args...)
		if code != 0 || !strings.Contains(out, `"schema": "busboy.now.v1"`) {
			t.Fatalf("%q: exit %d\n%s\n%s", args, code, out, e)
		}
	}
	for _, args := range [][]string{
		{"scan", "--json", "--config", cfg},
		{"--json", "scan", "--config", cfg},
		{"scan --json --config " + cfg},
	} {
		code, out, e := bb(t, args...)
		if code != 0 || !strings.Contains(out, `"schema": "busboy.scan.v1"`) {
			t.Fatalf("%q: exit %d\n%s\n%s", args, code, out, e)
		}
	}
	code, out, e := bb(t, "history --limit 1")
	if code != 0 || strings.Contains(e, "doesn't have") {
		t.Fatalf("history --limit 1 as one arg: %d %s %s", code, out, e)
	}
	code, out, e = bb(t, "storage", "--by-type", "--quick")
	_ = out
	// A single argument that is not a command plus flags is still unknown.
	code, _, e = bb(t, "now please")
	if code != 2 || !strings.Contains(e, `unknown command "now please"`) {
		t.Fatalf("\"now please\" should stay unknown: %d %s", code, e)
	}
}

func dfScan(t *testing.T, f *testfix.Fix) scan.Report {
	t.Helper()
	code, out, e := bb(t, "scan", "--json", "--all")
	if code != 0 {
		t.Fatalf("scan exit %d: %s", code, e)
	}
	var rep scan.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func itemAt(rep scan.Report, p string) *core.Item {
	cp := core.Canonical(p)
	for i := range rep.Items {
		if rep.Items[i].Path == cp {
			return &rep.Items[i]
		}
	}
	return nil
}

func oldDir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	_ = filepath.Walk(p, func(q string, _ os.FileInfo, err error) error {
		if err == nil {
			os.Chtimes(q, old, old)
		}
		return nil
	})
}

// The Go build cache and the Codex cache in ~/Library/Caches are safe to
// clear (still moved to holding by bb quick, never deleted directly).
func TestRebuildableCachesAreSafe(t *testing.T) {
	f := testfix.New(t)
	gb := filepath.Join(f.Home, "Library", "Caches", "go-build")
	cx := filepath.Join(f.Home, "Library", "Caches", "Codex")
	other := filepath.Join(f.Home, "Library", "Caches", "SomeApp")
	for _, p := range []string{gb, cx, other} {
		f.Write(p, "data.bin", strings.Repeat("x", 4096))
	}
	rep := dfScan(t, f)
	for _, p := range []string{gb, cx} {
		it := itemAt(rep, p)
		if it == nil || it.Verdict != core.Removable {
			t.Fatalf("%s should be safe to clear: %+v", p, it)
		}
	}
	if it := itemAt(rep, other); it == nil || it.Verdict != core.Review {
		t.Fatalf("other app caches stay review: %+v", it)
	}
}

// A git clone that an agent tool keeps in its own folder
// (~/.codex/.tmp/plugins) is not "Main checkout of a repo". It still gets the
// git checks, so local changes or commits that exist only there keep it.
func useFakeGH(t *testing.T, f *testfix.Fix) {
	t.Helper()
	ghFor = func(core.Runner) core.GH { return f.GH }
	t.Cleanup(func() { ghFor = func(r core.Runner) core.GH { return core.NewGH(r) } })
}

func TestAgentPluginCloneIsNotMainCheckout(t *testing.T) {
	f := testfix.New(t)
	useFakeGH(t, f)
	repo := f.Repo("app")
	plugins := filepath.Join(f.Home, ".codex", ".tmp", "plugins")
	os.MkdirAll(filepath.Dir(plugins), 0o755)
	f.Git(filepath.Dir(plugins), "clone", "-q", repo, "plugins")
	oldDir(t, plugins)
	rep := dfScan(t, f)
	it := itemAt(rep, plugins)
	if it == nil {
		t.Fatalf("plugin clone not listed: %+v", rep.Items)
	}
	if it.Has(core.MainWorktree) {
		t.Fatalf("agent plugin clone labeled main checkout: %+v", it.Reasons)
	}
	if it.Verdict == core.Keep {
		t.Fatalf("clean, pushed plugin clone should not be kept: %+v", it.Reasons)
	}

	// Unpushed commit inside the plugin clone: must stay kept.
	f.Commit(plugins, "local.txt", "local work")
	oldDir(t, plugins)
	rep = dfScan(t, f)
	if it := itemAt(rep, plugins); it == nil || it.Verdict != core.Keep {
		t.Fatalf("plugin clone with an unpushed commit must be kept: %+v", it)
	}

	// A real project checkout is still a main checkout.
	rep = dfScan(t, f)
	if it := itemAt(rep, repo); it != nil && !it.Has(core.MainWorktree) {
		t.Fatalf("user repo lost main checkout protection: %+v", it)
	}
}

// bb now labels AI leftovers with the verdict bb scan gave them.
func TestNowAndScanAgreeOnAITiers(t *testing.T) {
	f := testfix.New(t)
	useFakeGH(t, f)
	repo := f.Repo("app")
	plugins := filepath.Join(f.Home, ".codex", ".tmp", "plugins")
	os.MkdirAll(filepath.Dir(plugins), 0o755)
	f.Git(filepath.Dir(plugins), "clone", "-q", repo, "plugins")
	f.Commit(plugins, "local.txt", "unpushed") // keeps it
	oldDir(t, plugins)
	rep := dfScan(t, f)
	it := itemAt(rep, plugins)
	if it == nil || it.Verdict != core.Keep {
		t.Fatalf("setup: %+v", it)
	}
	code, out, e := bb(t, "now", "--json")
	if code != 0 {
		t.Fatalf("now: %d %s", code, e)
	}
	var n struct {
		AI []struct {
			Category string `json:"category"`
			Tier     string `json:"tier"`
		} `json:"ai_leftovers"`
	}
	if err := json.Unmarshal([]byte(out), &n); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range n.AI {
		if r.Category == it.Category {
			found = true
			if r.Tier != "keep" {
				t.Fatalf("now says %q for %s, scan says keep", r.Tier, r.Category)
			}
		}
	}
	if !found {
		t.Fatalf("ai leftovers missing %s: %s", it.Category, out)
	}
}

// One tier vocabulary, and storage shows the same review total as scan.
func TestTierNamesAndStorageTotals(t *testing.T) {
	f := testfix.New(t)
	f.Write(filepath.Join(f.Home, "Library", "Caches", "SomeApp"), "d.bin", strings.Repeat("x", 8192))
	f.Write(filepath.Join(f.Home, "Downloads"), "old.pdf", "x")
	_, out, _ := bb(t, "scan", "--all")
	if strings.Contains(out, "Removable") || strings.Contains(out, "Report only") {
		t.Fatalf("scan uses old tier names:\n%s", out)
	}
	if !strings.Contains(out, "Review") {
		t.Fatalf("scan output:\n%s", out)
	}
	rep := dfScan(t, f)
	_, sj, e := bb(t, "storage", "--json")
	var st struct {
		ScanTotals *struct {
			ReviewBytes int64 `json:"review_bytes"`
			ReviewItems int   `json:"review_items"`
			SafeBytes   int64 `json:"safe_bytes"`
		} `json:"scan_totals"`
	}
	if err := json.Unmarshal([]byte(sj), &st); err != nil {
		t.Fatalf("storage json: %v %s", err, e)
	}
	if st.ScanTotals == nil {
		t.Fatal("storage --json lacks scan_totals")
	}
	if st.ScanTotals.ReviewBytes != rep.Totals.BytesByVerdict["review"] || st.ScanTotals.ReviewItems != rep.Totals.ByVerdict["review"] {
		t.Fatalf("storage review %+v != scan review %d/%d", st.ScanTotals, rep.Totals.BytesByVerdict["review"], rep.Totals.ByVerdict["review"])
	}
}

// Free space is shown the way df shows it, with purgeable named separately.
func TestDiskFreeMatchesDF(t *testing.T) {
	fr := space.Result{Available: 100_100_000_000, Plain: 96_500_000_000, Total: 500_000_000_000, Source: "macos_available"}
	s := diskFreeText("en", fr)
	if !strings.HasPrefix(s, "96.5 GB") || !strings.Contains(s, "3.6 GB purgeable") {
		t.Fatalf("disk free text: %q", s)
	}
	if p, pu := diskLikeDF(fr); p != fr.Plain || pu != 3_600_000_000 {
		t.Fatalf("plain %d purgeable %d", p, pu)
	}
	if s := diskFreeText("en", space.Result{Available: 5_000_000_000, Plain: 5_000_000_000, Total: 10_000_000_000}); strings.Contains(s, "purgeable") {
		t.Fatalf("no purgeable, no label: %q", s)
	}
}

// Stats says it only counts what busboy itself moved.
func TestStatsDocumentsOutsideCleanup(t *testing.T) {
	testfix.New(t)
	_, out, _ := bb(t, "stats")
	if !strings.Contains(out, "outside busboy") {
		t.Fatalf("stats lacks the limitation note:\n%s", out)
	}
}

// A protected item says why it is kept (for example an open PR or
// commits that exist only here) and the project-activity reason says what
// was actually seen, never a bare "commits in the last 14 days".
func TestProtectedReasonIsAccurate(t *testing.T) {
	f := testfix.New(t)
	useFakeGH(t, f)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "local.txt", "only here")
	code, out, e := bbRun(t, "review", "--json")
	if code != 0 {
		t.Fatalf("review: %d %s", code, e)
	}
	var rv struct {
		Items []struct {
			Path string `json:"path"`
			Tier string `json:"tier"`
			Why  string `json:"protected_why"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &rv); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rv.Items {
		if r.Path != core.Canonical(wt) {
			continue
		}
		found = true
		if r.Tier != "protected" && r.Tier != "keep" {
			t.Fatalf("worktree with an unpushed commit must not be removable: %+v", r)
		}
		if strings.Contains(r.Why, "project had commits in the last") {
			t.Fatalf("old vague reason: %q", r.Why)
		}
		if r.Tier == "protected" && !strings.Contains(r.Why, "only on this Mac") && !strings.Contains(r.Why, "No PR proves") {
			t.Fatalf("protected reason should include why the worktree is kept: %q", r.Why)
		}
	}
	if !found {
		t.Fatalf("worktree missing from review: %s", out)
	}
}
