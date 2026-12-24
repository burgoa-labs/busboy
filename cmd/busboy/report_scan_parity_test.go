package main

import (
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/redact"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bb report --scan lists exactly what bb scan lists, with the same kind,
// rule, owner, nesting and byte-exact size, on one fixture: linked,
// orphaned, escaped and stale worktrees, a stale entry found only through
// the -worktrees sibling rule, folders past the walk depth or inside
// node_modules, and categories with age and require_gitignored filters.
// Build output that is ignored, tracked, or re-included by a negation
// (only the ignored one is listed). Two repos' stale records of one
// path, and a stale record at a path a category lists, all stay separate.
// The public outputs (bb report --scan --json and MCP report_issue with
// include_scan) carry the same items under the same hashed ids. Only bb
// scan may run git.
func TestReportScanMatchesScan(t *testing.T) {
	f := optOutFixture(t)
	t.Setenv("BUSBOY_LANG", "en")
	ghFor = func(core.Runner) core.GH { return f.GH }
	t.Cleanup(func() { ghFor = func(r core.Runner) core.GH { return core.NewGH(r) } })

	proj := f.Repo("proj")
	f.Worktree(proj, "live", "live")
	built := f.Worktree(proj, "built", "built")
	f.Write(built, ".gitignore", "build/\n!plain/build/\n")
	f.Write(built, "build/out.bin", strings.Repeat("b", 4096))
	f.Write(built, "tracked/build/keep.o", strings.Repeat("t", 1000))
	f.Git(built, "add", "-f", "tracked/build/keep.o")
	f.Write(built, "plain/build/src.c", strings.Repeat("p", 1000))
	f.Write(built, "cache/blob", strings.Repeat("c", 4096))
	f.Write(built, "fresh/new.txt", "new\n")
	gone := f.Worktree(proj, "gone", "gone")
	orphan := f.Worktree(proj, "orphan", "orphan")
	outside := filepath.Join(f.Home, "elsewhere", "outside")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Git(proj, "worktree", "add", "-q", "-b", "outside", outside)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(proj, ".git", "worktrees", "orphan")); err != nil {
		t.Fatal(err)
	}

	// Every folder of "other" is gone; only the sibling rule finds its entry.
	other := f.Repo("other")
	if err := os.RemoveAll(f.Worktree(other, "lost", "lost")); err != nil {
		t.Fatal(err)
	}
	// proj and other both registered "twice", now gone; proj's
	// "reused" is gone too but a plain folder a category lists sits there.
	twice := filepath.Join(f.Home, "code", "proj-worktrees", "twice")
	f.Git(proj, "worktree", "add", "-q", "-b", "twice-a", twice)
	if err := os.RemoveAll(twice); err != nil {
		t.Fatal(err)
	}
	f.Git(other, "worktree", "add", "-q", "-b", "twice-b", twice)
	if err := os.RemoveAll(twice); err != nil {
		t.Fatal(err)
	}
	reused := f.Worktree(proj, "reused", "reused")
	if err := os.RemoveAll(reused); err != nil {
		t.Fatal(err)
	}
	f.Write(reused, "data/blob", strings.Repeat("r", 3000))

	// A repo outside the roots whose worktrees sit too deep or in node_modules.
	hidden := f.Repo("hidden")
	if err := os.Rename(hidden, filepath.Join(f.Home, "hidden")); err != nil {
		t.Fatal(err)
	}
	hidden = filepath.Join(f.Home, "hidden")
	for _, p := range []string{"code/deep/a/b/c/d/wt", "code/deep/node_modules/wt"} {
		dst := filepath.Join(f.Home, p)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		f.Git(hidden, "worktree", "add", "-q", "-b", strings.ReplaceAll(p, "/", "-"), dst)
	}
	f.Age(40, built+"/build", built+"/cache")

	f.Write(f.Home, ".busboy/config.yaml", "version: 1\n"+
		"worktree_roots: ['~/code/*-worktrees', '~/code/deep']\n"+
		"categories:\n"+
		"  - id: m1.cache\n    labels: {en: Cache}\n    safety_class: S2\n    verdict: review\n"+
		"    match: {paths: ['~/code/proj-worktrees/*/cache'], type: dir}\n"+
		"  - id: m1.fresh\n    labels: {en: Fresh}\n    safety_class: S2\n    verdict: review\n"+
		"    match: {paths: ['~/code/proj-worktrees/*/fresh'], type: dir, min_age_days: 30}\n"+
		"  - id: m1.build\n    labels: {en: Build}\n    safety_class: S1\n    verdict: removable\n"+
		"    match: {names: [build], roots: ['~/code/proj-worktrees', '~/elsewhere'], max_depth: 3, require_gitignored: true, type: dir}\n"+
		"  - id: m1.reused\n    labels: {en: Reused}\n    safety_class: S2\n    verdict: review\n"+
		"    match: {paths: ['~/code/proj-worktrees/reused'], type: dir}\n"+
		"  - id: m1.loose\n    labels: {en: Loose}\n    safety_class: S1\n    verdict: removable\n"+
		"    match: {names: [build], roots: ['~/loose'], max_depth: 3, require_gitignored: true, type: dir}\n")
	f.Write(f.Home, "loose/build/x", "x\n") // not in a repo: bb scan drops it

	code, out, stderr := bb(t, "scan", "--json", "--all")
	if code != 0 {
		t.Fatalf("scan exited %d: %s", code, stderr)
	}
	var normal scan.Report
	if err := json.Unmarshal([]byte(out), &normal); err != nil {
		t.Fatal(err)
	}

	// The report scan, with every way of running git trapped.
	bin := t.TempDir()
	marker := filepath.Join(bin, "called")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho called >> '"+marker+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var attempts atomic.Int64
	command := core.CommandContext
	core.CommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		attempts.Add(1)
		return command(ctx, filepath.Join(bin, "git"), args...)
	}
	t.Cleanup(func() { core.CommandContext = command })
	report, err := reportScan(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(marker); attempts.Load() != 0 || len(b) != 0 {
		t.Fatalf("report scan ran a program %d times", attempts.Load())
	}

	type entry struct {
		path, kind, rule, nested, owner string
		size                            int64
		complete                        bool
	}
	list := func(rep *scan.Report) []entry {
		paths := map[string]string{}
		for _, it := range rep.Items {
			paths[it.ID] = it.Path
		}
		var out []entry
		for _, it := range rep.Items {
			out = append(out, entry{strings.TrimPrefix(it.Path, f.Home), it.Kind, it.Rule, strings.TrimPrefix(paths[it.NestedIn], f.Home),
				strings.TrimPrefix(it.OwnerRepo, f.Home), it.SizeBytes, it.SizeComplete})
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].path+"\x00"+out[i].rule+"\x00"+out[i].owner < out[j].path+"\x00"+out[j].rule+"\x00"+out[j].owner
		})
		return out
	}
	want, got := list(&normal), list(report)
	if len(want) != len(got) {
		t.Fatalf("bb scan listed %d items, the report %d:\nscan:   %v\nreport: %v", len(want), len(got), want, got)
	}
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("item %d: scan %+v, report %+v", i, want[i], got[i])
		}
	}
	if normal.Totals.Items != report.Totals.Items || normal.Totals.Bytes != report.Totals.Bytes {
		t.Errorf("totals: scan %+v, report %+v", normal.Totals, report.Totals)
	}

	// The fixture must really cover every case.
	kinds := map[string]bool{}
	for _, e := range got {
		kinds[e.kind+" "+e.path] = true
	}
	for _, k := range []string{
		"worktree /code/proj-worktrees/live", "worktree /code/proj-worktrees/built", "worktree /elsewhere/outside",
		"orphan_dir " + strings.TrimPrefix(orphan, f.Home), "stale_registration " + strings.TrimPrefix(gone, f.Home),
		"stale_registration /code/other-worktrees/lost", "category /code/proj-worktrees/built/cache",
		"category /code/proj-worktrees/built/build", "category /code/proj-worktrees/reused",
		"stale_registration /code/proj-worktrees/reused",
	} {
		if !kinds[k] {
			t.Errorf("missing %s in %v", k, got)
		}
	}
	owners := map[string]bool{}
	for _, e := range got {
		if e.path == "/code/proj" || e.path == "/code/other" || strings.Contains(e.path, "deep") || strings.Contains(e.path, "fresh") ||
			strings.HasPrefix(e.path, "/loose") || strings.Contains(e.path, "tracked/build") || strings.Contains(e.path, "plain/build") {
			t.Errorf("listed %+v", e)
		}
		if e.path == "/code/proj-worktrees/twice" && e.kind == "stale_registration" {
			owners[e.owner] = true
		}
		if e.size == 0 && e.kind != "stale_registration" {
			t.Errorf("not measured: %+v", e)
		}
	}
	if len(owners) != 2 {
		t.Errorf("two repos' stale records of one path collapsed: %v", owners)
	}
	if report.Incomplete || normal.Incomplete {
		t.Errorf("incomplete: scan %v, report %v", normal.Incomplete, report.Incomplete)
	}

	// The public outputs: bb report --scan --json, then MCP report_issue
	// (same install, so the same salt), against bb scan's items hashed the
	// way the report hashes them.
	type pub struct {
		ID, Kind, Rule, Nested string
		Size                   int64
		Complete               bool
	}
	pubList := func(s *scanSummary) []pub {
		var out []pub
		for _, it := range s.Items {
			out = append(out, pub{it.ID, it.Kind, it.Rule, it.NestedInID, it.SizeBytes, it.SizeComplete})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return out
	}
	code, out, stderr = bb(t, "report", "--scan", "--json")
	if code != 0 {
		t.Fatalf("report exited %d: %s", code, stderr)
	}
	var cli bugReport
	if err := json.Unmarshal([]byte(out), &cli); err != nil || cli.Scan == nil {
		t.Fatalf("report JSON: %v %s", err, out)
	}
	cs := mcpClient(t, mcpDeps{reportScan: func(ctx context.Context) (*scan.Report, error) { return reportScanCtx(ctx, io.Discard) }})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{"include_scan": true}})
	if err != nil || res.IsError {
		t.Fatalf("report_issue: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var viaMCP struct {
		Report bugReport `json:"report"`
	}
	if err := json.Unmarshal(raw, &viaMCP); err != nil || viaMCP.Report.Scan == nil {
		t.Fatalf("report_issue content: %v %s", err, raw)
	}
	wantPub := pubList(summarizeScan(&normal, redact.NewHasher(reportSalt(false)), false))
	ids := map[string]bool{}
	for _, p := range wantPub {
		ids[p.ID] = true
	}
	if len(ids) != len(wantPub) {
		t.Errorf("hashed ids collide: %v", wantPub)
	}
	for name, s := range map[string]*scanSummary{"bb report --scan --json": cli.Scan, "MCP report_issue": viaMCP.Report.Scan} {
		gotPub := pubList(s)
		if len(gotPub) != len(wantPub) {
			t.Errorf("%s: %d items, bb scan %d:\n%v\n%v", name, len(gotPub), len(wantPub), gotPub, wantPub)
			continue
		}
		for i := range wantPub {
			if gotPub[i] != wantPub[i] {
				t.Errorf("%s item %d: %+v, bb scan %+v", name, i, gotPub[i], wantPub[i])
			}
		}
		if s.Totals.Items != normal.Totals.Items || s.Totals.Bytes != normal.Totals.Bytes {
			t.Errorf("%s totals %+v, bb scan %+v", name, s.Totals, normal.Totals)
		}
	}
	if b, _ := os.ReadFile(marker); attempts.Load() != 0 || len(b) != 0 {
		t.Fatalf("a public report output ran a program %d times", attempts.Load())
	}
}

// The report scan's files can't start a program or reach the network
// even through a direct import, and MCP never falls back to the normal scan.
func TestReportScanImports(t *testing.T) {
	files, _ := filepath.Glob("reportscan_*.go")
	files = append(files, "../../internal/scan/worktrees/discover.go")
	ign, _ := filepath.Glob("../../internal/scan/gitignore/*.go")
	for _, f := range ign {
		if !strings.HasSuffix(f, "_test.go") {
			files = append(files, f)
		}
	}
	if len(files) < 7 {
		t.Fatalf("no report scan files: %v", files)
	}
	banned := []string{"os/exec", "syscall", "net", "net/http", "net/url", "plugin", "golang.org/x/sys/unix", "unsafe"}
	for _, file := range files {
		pf, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range pf.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			for _, b := range banned {
				if path == b {
					t.Errorf("%s imports %s", file, path)
				}
			}
		}
	}
}

func TestMCPReportScanNeverFallsBack(t *testing.T) {
	optOutFixture(t)
	d := fakeDeps(t, t.TempDir())
	d.reportScan = nil
	d.scan = func(context.Context) (*scan.Report, error) {
		t.Error("report_issue ran the normal scan")
		return nil, errors.New("normal scan")
	}
	cs := mcpClient(t, d)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{"include_scan": true}})
	if err != nil || !res.IsError {
		t.Fatalf("want a tool error, got %v %+v", err, res)
	}
}

// A root the text map can't list fails like --json does: a permission
// failure and a non-zero exit, never an empty map.
func TestTextMapUnreadableRootFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000")
	}
	optOutFixture(t)
	withRecordErrors(t)
	root := t.TempDir()
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	for _, args := range [][]string{
		{"map", "--no-scan", "--no-open", root},
		{"map", "--no-scan", "--frame", "80x20", root},
	} {
		code, out, stderr := bb(t, args...)
		if code != 1 || !strings.Contains(strings.ToLower(stderr), "permission denied") || strings.Contains(out, ".html") {
			t.Fatalf("%v exited %d: %s %s", args, code, stderr, out)
		}
		if e := readLastError(); e == nil || e.Command != "map" || e.Kind != kindPermission || e.ExitCode != 1 {
			t.Fatalf("%v: wrong last error: %+v", args, e)
		}
	}
}

// A mistyped map root is a usage mistake (exit 2), never sent as an error report;
// A root that can't even be stat'ed is a permission failure
// (exit 1).
func TestMapRootErrors(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	if err := setErrorReports(true); err != nil {
		t.Fatal(err)
	}
	setEndpoint(t, "https://telemetry.example.test/report")
	var sent []errorReport
	old := spawnErrorSender
	spawnErrorSender = func(body []byte) error {
		var r errorReport
		_ = json.Unmarshal(body, &r)
		sent = append(sent, r)
		return nil
	}
	t.Cleanup(func() { spawnErrorSender = old })

	for _, args := range [][]string{{"map", "/no-such-folder-typo"}, {"map", "--json", "/no-such-folder-typo"}} {
		code, _, _ := bb(t, args...)
		if e := readLastError(); code != 2 || e == nil || e.Kind != kindUsage {
			t.Fatalf("%v exited %d: %+v", args, code, e)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("a typo was sent: %+v", sent)
	}

	if os.Geteuid() == 0 {
		t.Skip("root can stat anything")
	}
	locked := filepath.Join(f.Home, "locked")
	if err := os.MkdirAll(filepath.Join(locked, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	// A folder that exists but can't be looked at is a failure, exit 1, recorded as what it is.
	code, _, _ := bb(t, "map", "--json", "--no-scan", filepath.Join(locked, "inside"))
	if e := readLastError(); code != 1 || e == nil || e.Kind != kindPermission {
		t.Fatalf("unstattable root exited %d: %+v", code, e)
	}
	if len(sent) != 1 || sent[0].Kind != kindPermission {
		t.Fatalf("permission failure not sent once: %+v", sent)
	}
}

// Only a missing path or a non-folder is a usage mistake for bb map;
// any other failure to stat the root (here a symlink loop) keeps its own
// kind, so it isn't hidden as a typo.
func TestMapRootStatErrorKinds(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	f.Write(f.Home, "afile", "x")
	notDirChild := filepath.Join(f.Home, "afile", "below")
	loop := filepath.Join(f.Home, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, kind string }{
		{filepath.Join(f.Home, "afile"), kindUsage},
		{notDirChild, kindUsage},
		{filepath.Join(f.Home, "missing"), kindUsage},
		{loop, kindOther},
	} {
		code, _, _ := bb(t, "map", "--json", "--no-scan", c.path)
		want := 2 // a typo or a file: usage
		if c.kind != kindUsage {
			want = 1 // can't be looked at: a failure
		}
		if e := readLastError(); code != want || e == nil || e.Kind != c.kind {
			t.Errorf("%s: exited %d, %+v, want kind %s", filepath.Base(c.path), code, e, c.kind)
		}
	}
}

// With a settings.json busboy can't parse, the question isn't asked
// (its answer couldn't be saved). A save that fails after the
// answer doesn't count as asked, so a later run asks again.
func TestConsentWithBrokenSettings(t *testing.T) {
	f := optOutFixture(t)
	setEndpoint(t, "http://127.0.0.1:1/never-called")
	settings := filepath.Join(f.Home, ".busboy", "settings.json")
	f.Write(f.Home, ".busboy/settings.json", "{not json")
	for range 2 {
		interactive(t, "y\n")
		var w strings.Builder
		maybeAskErrorReports(&w)
		if w.Len() != 0 {
			t.Fatalf("asked with a broken settings.json: %q", w.String())
		}
	}
	if b, _ := os.ReadFile(settings); string(b) != "{not json" {
		t.Fatalf("settings changed: %q", b)
	}
	asked := filepath.Join(f.Home, ".busboy", "error-reports-asked")
	if b, _ := os.ReadFile(asked); len(b) != 0 {
		t.Fatalf("counted as asked: %q", b)
	}

	// The file breaks while the question is open: the save fails.
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	old := afterConsentAsk
	t.Cleanup(func() { afterConsentAsk = old })
	afterConsentAsk = func() { f.Write(f.Home, ".busboy/settings.json", "[1]") }
	interactive(t, "y\n")
	var w strings.Builder
	maybeAskErrorReports(&w)
	if !strings.Contains(w.String(), "y/N") || !strings.Contains(w.String(), "busboy: ") {
		t.Fatalf("expected the question and a save error: %q", w.String())
	}
	if b, _ := os.ReadFile(asked); len(b) != 0 {
		t.Fatalf("a failed save counted as asked: %q", b)
	}
	// Fixed: the next run asks again, and this time the answer is saved.
	afterConsentAsk = func() {}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	interactive(t, "y\n")
	w.Reset()
	maybeAskErrorReports(&w)
	if p := supportSettings(); !strings.Contains(w.String(), "y/N") || p.ErrorReports == nil || !*p.ErrorReports {
		t.Fatalf("not asked again: %q %+v", w.String(), p)
	}
}

// Refused writes are recorded by kind, not as other, and concurrent
// volumes allow/deny never lose an entry.
func TestSettingsWritersRecordKindAndKeepEntries(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	f.Write(f.Home, ".busboy/settings.json", "{broken")
	if code, _, _ := bb(t, "auto", "on", "--time", "03:30"); code != 1 {
		t.Fatalf("auto on exited %d", code)
	}
	if e := readLastError(); e == nil || e.Command != "auto" || e.Kind != kindBadJSON {
		t.Fatalf("auto on: %+v", e)
	}
	if code, _, _ := bb(t, "volumes", "deny", "/Volumes/X"); code != 1 {
		t.Fatalf("volumes deny exited %d", code)
	}
	if e := readLastError(); e == nil || e.Command != "volumes" || e.Kind != kindBadJSON {
		t.Fatalf("volumes: %+v", e)
	}

	// The list is edited inside the lock: N concurrent edits keep N entries.
	f.Write(f.Home, ".busboy/settings.json", `{"volumes":["/Volumes/Keep", 7, "/"]}`)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := "/Volumes/V" + strconv.Itoa(i)
			if err := clean.UpdateSettings(func(s map[string]any) { s["volumes"] = editVolumes(s["volumes"], p, true) }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := allowedVolumes(); len(got) != 9 || got[0] != "/Volumes/Keep" {
		t.Fatalf("lost entries: %v", got)
	}
	if got := editVolumes([]any{"/Volumes/A", "/Volumes/B"}, "/Volumes/A", false); len(got) != 1 || got[0] != "/Volumes/B" {
		t.Fatalf("deny: %v", got)
	}
}

// A symlinked settings.json (dotfiles) stays a symlink; the write lands
// in the file it points to.
func TestSymlinkedSettingsStaysALink(t *testing.T) {
	f := optOutFixture(t)
	target := filepath.Join(f.Home, "dotfiles", "busboy-settings.json")
	f.Write(f.Home, "dotfiles/busboy-settings.json", `{"protect_days": 9}`)
	link := filepath.Join(f.Home, ".busboy", "settings.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := setErrorReports(false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("settings.json is no longer a symlink: %v %v", fi.Mode(), err)
	}
	b, _ := os.ReadFile(target)
	if !strings.Contains(string(b), `"protect_days": 9`) || !strings.Contains(string(b), `"error_reports": false`) {
		t.Fatalf("target not updated: %s", b)
	}
	// A dangling link is still refused, and left alone.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := setErrorReports(true); err == nil {
		t.Fatal("wrote through a dangling settings symlink")
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("created the dangling link's target")
	}
}

// The detached sender is reaped while busboy keeps running.
func TestDetachedSenderIsReaped(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "cat >/dev/null")
	if err := startWithInput(cmd, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil { // a zombie still answers signal 0
		if time.Now().After(deadline) {
			t.Fatalf("sender %d was never reaped", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The detached update fetch is reaped too, never released.
func TestDetachedUpdateFetchIsReaped(t *testing.T) {
	dir := t.TempDir()
	stand := filepath.Join(dir, "busboy")
	args := filepath.Join(dir, "args")
	if err := os.WriteFile(stand, []byte("#!/bin/sh\necho \"$@\" > '"+args+"'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := updateFetchExe
	updateFetchExe = func() (string, error) { return stand, nil }
	t.Cleanup(func() { updateFetchExe = old })
	cmd, err := startUpdateFetch("tok")
	if err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil { // a zombie still answers signal 0
		if time.Now().After(deadline) {
			t.Fatalf("update fetch %d was never reaped", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, _ := os.ReadFile(args); strings.TrimSpace(string(b)) != updateFetchArg+" tok" {
		t.Fatalf("child ran with %q", b)
	}
}

// A report item with an unreadable entry inside is not complete
// (its size is partial), while the report itself is incomplete only when
// the scan ran out of time.
func TestReportUnreadableChildIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := optOutFixture(t)
	f.Write(f.Home, "partial/data/a", strings.Repeat("a", 2000))
	f.Write(f.Home, "partial/locked/b", strings.Repeat("b", 2000))
	f.Write(f.Home, "whole/data/a", strings.Repeat("a", 2000))
	locked := filepath.Join(f.Home, "partial", "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/none']\ncategories:\n"+
		"  - id: r9.partial\n    labels: {en: P}\n    safety_class: S2\n    verdict: review\n"+
		"    match: {paths: ['~/partial', '~/whole'], type: dir}\n")
	rep, err := reportScan(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]core.Item{}
	for _, it := range rep.Items {
		got[filepath.Base(it.Path)] = it
	}
	if it, ok := got["partial"]; !ok || it.SizeComplete || it.SizeBytes == 0 {
		t.Errorf("partial folder: %+v", it)
	}
	if it, ok := got["whole"]; !ok || !it.SizeComplete {
		t.Errorf("readable folder: %+v", it)
	}
	if rep.Incomplete {
		t.Error("an unreadable entry made the whole report incomplete")
	}
}

// A claim that expired unused-or-used is replaced by a fresh,
// unused one, which its fetch can take exactly once.
func TestExpiredUpdateClaimStartsUnused(t *testing.T) {
	optOutFixture(t)
	slowRelease(t, 0)
	now := time.Now()
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour), ClaimedAt: now.Add(-updateClaimFor - time.Minute), ClaimToken: "old-token", ClaimUsed: true})
	var token string
	old := spawnUpdateFetch
	spawnUpdateFetch = func(tok string) error { token = tok; return nil }
	t.Cleanup(func() { spawnUpdateFetch = old })
	startUpdateCheck(now)
	c := readUpdateCache()
	if token == "" || c.ClaimToken != token || c.ClaimUsed {
		t.Fatalf("the replaced claim kept used=%v (token %q, cache %+v)", c.ClaimUsed, token, c)
	}
	if _, ok := takeFetchClaim(token, now); !ok {
		t.Fatal("the fresh claim was refused")
	}
	if _, ok := takeFetchClaim(token, now); ok {
		t.Fatal("the claim was taken twice")
	}
}

// The report schema also holds with names, a recorded last error and a
// truncated report.
func TestReportSchemaVariants(t *testing.T) {
	f := optOutFixture(t)
	rawSchema, err := os.ReadFile("../../schema/report.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var sch jsonschema.Schema
	if err := json.Unmarshal(rawSchema, &sch); err != nil {
		t.Fatal(err)
	}
	resolved, err := sch.Resolve(&jsonschema.ResolveOptions{BaseURI: "https://busboy.sh/schema/"})
	if err != nil {
		t.Fatal(err)
	}
	validate := func(name string, args ...string) map[string]any {
		t.Helper()
		code, out, stderr := bb(t, args...)
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); code != 0 || err != nil {
			t.Fatalf("%s: exited %d: %v %s", name, code, err, stderr)
		}
		if err := resolved.Validate(m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return m
	}
	seedLastError(t, f)
	repo := f.Repo("schema-names")
	f.Worktree(repo, "named", "named-branch")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/*-worktrees']\n")
	m := validate("names and last error", "report", "--scan", "--json", "--include-names")
	if m["names_included"] != true || m["last_error"] == nil {
		t.Fatalf("variant not exercised: %v", m)
	}
	useFakeScan(t, f, 180)
	m = validate("truncated", "report", "--scan", "--json")
	if m["truncated"] != true {
		t.Fatalf("not truncated: %v", m["truncated"])
	}
	validate("truncated with names", "report", "--scan", "--json", "--include-names")
}

// The committed site/ pages are what scripts/site.mjs generates from
// today's help text and CHANGELOG.md (run make site when this
// fails), and their install commands use the burgoa-labs owner.
func TestSiteIsGenerated(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil || testing.Short() {
		t.Skip("needs node")
	}
	repo, _ := filepath.Abs(filepath.Join("..", ".."))
	tmp := t.TempDir()
	copyFile := func(rel string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(repo, rel))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var pages []string
	_ = filepath.WalkDir(filepath.Join(repo, "site"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".html") {
			rel, _ := filepath.Rel(repo, p)
			pages = append(pages, rel)
			copyFile(rel)
		}
		return nil
	})
	for _, rel := range []string{"scripts/site.mjs", "CHANGELOG.md"} {
		copyFile(rel)
	}
	bin := filepath.Join(tmp, "busboy")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	gen := exec.Command(node, filepath.Join(tmp, "scripts", "site.mjs"), bin)
	gen.Env = append(os.Environ(), "HOME="+filepath.Join(tmp, "home"))
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("site.mjs: %v\n%s", err, out)
	}
	if len(pages) < 4 {
		t.Fatalf("no site pages: %v", pages)
	}
	for _, rel := range pages {
		want, _ := os.ReadFile(filepath.Join(tmp, rel))
		got, _ := os.ReadFile(filepath.Join(repo, rel))
		if string(want) != string(got) {
			t.Errorf("%s is stale: run make site", rel)
		}
	}
	js, _ := os.ReadFile(filepath.Join(repo, "site", "assets", "site.js"))
	for _, rel := range append(pages, "site/assets/site.js") {
		b, _ := os.ReadFile(filepath.Join(repo, rel))
		if strings.Contains(string(b), "example-org") {
			t.Errorf("%s still names an old repo owner", rel)
		}
	}
	if !strings.Contains(string(js), "brew install burgoa-labs/tap/busboy") || !strings.Contains(string(js), "github.com/burgoa-labs/busboy/cmd/busboy") {
		t.Error("site.js install commands don't use burgoa-labs")
	}
}

// The v1.0.0 release ships the license and README in every archive,
// releases to burgoa-labs/busboy with the formula in burgoa-labs/homebrew-tap, and
// never builds in an error-report endpoint: only an optional repository
// variable can, and none is written down anywhere.
func TestReleaseConfig(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	gr, rel := read(".goreleaser.yaml"), read(".github/workflows/release.yml")
	for _, want := range []string{"      - src: LICENSE.md\n", "      - src: README.md\n", "    owner: burgoa-labs\n    name: busboy\n",
		`{{ envOrDefault "BUSBOY_TELEMETRY_ENDPOINT" "" }}`} {
		if !strings.Contains(gr, want) {
			t.Errorf(".goreleaser.yaml lacks %q", want)
		}
	}
	if !strings.Contains(read("LICENSE.md"), "FSL-1.1-MIT") {
		t.Error("LICENSE.md is not the FSL-1.1-MIT license")
	}
	if regexp.MustCompile(`TELEMETRY_ENDPOINT:\s*"?http`).MatchString(rel) || !strings.Contains(rel, "github.com/burgoa-labs/homebrew-tap") || !strings.Contains(rel, "BUSBOY_TELEMETRY_ENDPOINT: ${{ vars.BUSBOY_TELEMETRY_ENDPOINT }}") {
		t.Error("release.yml must not write an endpoint down")
	}
	if telemetryEndpoint != "" || devVersion != "1.0.0-dev" || !strings.HasPrefix(issueNewURL, "https://github.com/burgoa-labs/busboy/") {
		t.Errorf("endpoint %q, dev version %q, issue URL %q", telemetryEndpoint, devVersion, issueNewURL)
	}
}

func TestRmSelectorsWithLiveAndStaleAtSamePath(t *testing.T) {
	for _, selector := range []string{"path", "number", "live review ID", "stale review ID", "stale number", "live scan ID", "stale scan ID"} {
		t.Run(selector, func(t *testing.T) {
			f := optOutFixture(t)
			repo := filepath.Join(f.Home, "code", "owner")
			f.Git(f.Home, "init", "-q", repo)
			f.Commit(repo, "tracked.txt", "initial")
			path := f.Worktree(repo, "reused", "reused")
			if err := os.RemoveAll(f.SafePath(path)); err != nil {
				t.Fatal(err)
			}
			f.Write(path, "data/file", "live category data")
			f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code']\ncategories:\n"+
				"  - id: reuse.cache\n    safety_class: S2\n    verdict: review\n"+
				"    match: {paths: ['~/code/owner-worktrees/reused'], type: dir}\n")
			writeSettings(t, f.Home, map[string]any{"protect_days": 0})
			if code, out, stderr := bb(t, "review", "--json"); code != 0 {
				t.Fatalf("review exited %d: %s %s", code, out, stderr)
			}
			rv, ok := clean.LoadReview()
			if !ok {
				t.Fatal("review was not saved")
			}
			var live, stale clean.ReviewEntry
			for _, e := range rv.Items {
				if e.Path == path {
					if e.Kind == "stale_registration" {
						stale = e
					} else {
						live = e
					}
				}
			}
			if live.N == 0 || stale.N == 0 || live.ID == stale.ID || live.ItemID == stale.ItemID {
				t.Fatalf("expected distinct review records, got live %+v and stale %+v", live, stale)
			}

			arg := map[string]string{
				"path": path, "number": strconv.Itoa(live.N), "live review ID": live.ID,
				"stale review ID": stale.ID, "stale number": strconv.Itoa(stale.N),
				"live scan ID": live.ItemID, "stale scan ID": stale.ItemID,
			}[selector]
			args := []string{"rm", arg, "--yes", "--json"}
			if strings.HasSuffix(selector, "number") {
				args = append(args, "--review", rv.ID)
			}
			code, out, stderr := bb(t, args...)
			_, diskErr := os.Stat(path)
			if strings.HasPrefix(selector, "stale") {
				if code != 1 || !strings.Contains(out, "nothing on disk to move") || diskErr != nil {
					t.Fatalf("stale selector moved or misidentified live folder: %d %v\n%s\n%s", code, diskErr, out, stderr)
				}
			} else if code != 0 || !errors.Is(diskErr, os.ErrNotExist) {
				t.Fatalf("live selector did not move folder: %d %v\n%s\n%s", code, diskErr, out, stderr)
			}
		})
	}
}

func TestRmDependencyFallbackKeepsUnconfirmedGit(t *testing.T) {
	f := optOutFixture(t)
	path := filepath.Join(f.Home, "scratch", "node_modules")
	f.Write(path, ".git", "gitdir:/does-not-exist\n")
	f.Write(path, "index.js", "dep")
	// Force the explicit-path fallback instead of a worktree or category.
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/none']\ncategories: []\n")
	code, out, stderr := bb(t, "rm", path, "--yes", "--reinstall-ok", "--json")
	if code != 1 || !strings.Contains(out, "tier is keep") {
		t.Fatalf("rm should keep the dependency folder: %d\n%s\n%s", code, out, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestReportIgnoreDeadline(t *testing.T) {
	f := optOutFixture(t)
	repo := filepath.Join(f.Home, "repo")
	f.Git(f.Home, "init", "-q", repo)
	name := strings.Repeat("a", 200)
	for _, suffix := range []string{"c", "d", "e"} {
		f.Write(repo, name+suffix+"/output", "output")
	}
	f.Write(repo, ".gitignore", strings.Repeat("*a", 300000)+"b\n")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/none']\n"+
		"categories:\n  - id: deadline.ignore\n    safety_class: S1\n    verdict: removable\n"+
		"    match: {paths: ['~/repo/a*'], type: dir, require_gitignored: true}\n")
	var measured atomic.Int32
	start := time.Now()
	rep, err := scanReportFilesystem(context.Background(), io.Discard, 250*time.Millisecond, func(ctx context.Context, path string) core.SizeInfo {
		measured.Add(1)
		return core.SizeInfo{Complete: true}
	})
	if err != nil || !rep.Incomplete || measured.Load() == 0 || len(rep.Items) != 0 {
		t.Fatalf("expected incomplete ignore scan: measured %d, error %v, report %+v", measured.Load(), err, rep)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("ignore workers exceeded the scan deadline: %v", elapsed)
	}
}

func TestReportUnknownIgnoreWarningIsRedacted(t *testing.T) {
	f := optOutFixture(t)
	repo := filepath.Join(f.Home, "repo")
	f.Git(f.Home, "init", "-q", repo)
	f.Write(repo, ".git/HEAD", "invalid test HEAD")
	f.Write(repo, ".gitignore", "build/\n")
	f.Write(repo, "build/output", "output")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/none']\n"+
		"categories:\n  - id: warning.ignore\n    safety_class: S1\n    verdict: removable\n"+
		"    match: {paths: ['~/repo/build'], type: dir, require_gitignored: true}\n")
	rep, err := reportScan(io.Discard)
	if err != nil || rep.Incomplete || len(rep.Items) != 0 {
		t.Fatalf("expected only a warning for the omitted item: %v %+v", err, rep)
	}
	rep.Warnings = append(rep.Warnings, repo)
	summary := summarizeScan(rep, redact.NewHasher("fixture-salt"), false)
	if strings.Join(summary.WarningCodes, ",") != warningGitNotRun+","+warningIgnoreUnknown || summary.Warnings != 3 {
		t.Fatalf("unexpected warning summary: %+v", summary)
	}
}
