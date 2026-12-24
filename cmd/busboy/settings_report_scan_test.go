package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/redact"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/stats"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestSettingsWritersRefuseInvalidFiles(t *testing.T) {
	f := optOutFixture(t)
	path := filepath.Join(f.Home, ".busboy", "settings.json")
	writers := [][]string{{"stats", "--price-per-gb", "0.4"}, {"telemetry", "off"}}
	refuses := func(t *testing.T) {
		t.Helper()
		for _, args := range writers {
			if code, _, stderr := bb(t, args...); code == 0 || !strings.Contains(stderr, "settings.json") {
				t.Errorf("%v exited %d: %q", args, code, stderr)
			}
		}
	}
	for name, contents := range map[string]string{"empty": "", "whitespace": " \t\n", "bad JSON": "{", "non-object": "null", "trailing JSON": "{} {}"} {
		t.Run(name, func(t *testing.T) {
			f.Write(f.Home, ".busboy/settings.json", contents)
			refuses(t)
			if b, err := os.ReadFile(path); err != nil || string(b) != contents {
				t.Fatalf("settings changed: %q %v", b, err)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read chmod 000")
		}
		const contents = "{\"protect_days\":7}\n"
		f.Write(f.Home, ".busboy/settings.json", contents)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		refuses(t)
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != contents {
			t.Fatalf("settings changed: %q %v", b, err)
		}
	})
	t.Run("dangling symlink", func(t *testing.T) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("missing.json", path); err != nil {
			t.Fatal(err)
		}
		refuses(t)
		if target, err := os.Readlink(path); err != nil || target != "missing.json" {
			t.Fatalf("settings link changed: %q %v", target, err)
		}
	})
}

func TestSettingsPreserveNumberSpellingAndRejectNonFinitePrice(t *testing.T) {
	f := optOutFixture(t)
	path := filepath.Join(f.Home, ".busboy", "settings.json")
	const initial = `{"value":9007199254740993,"nested":{"values":[-9223372036854775809,1.2300e+104]},"error_reports":0}`
	f.Write(f.Home, ".busboy/settings.json", initial)
	if saved, err := saveConsentAnswer(true); err != nil || saved {
		t.Fatalf("overrode existing numeric opt-out: saved=%v err=%v", saved, err)
	}
	for _, args := range [][]string{{"stats", "--price-per-gb", "0.4"}, {"telemetry", "on"}} {
		if code, _, stderr := bb(t, args...); code != 0 {
			t.Fatalf("%v exited %d: %q", args, code, stderr)
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"9007199254740993", "-9223372036854775809", "1.2300e+104", "\"stats_price_per_gb\": 0.4", "\"error_reports\": true"} {
		if !bytes.Contains(before, []byte(want)) {
			t.Errorf("missing %q after rewrite: %s", want, before)
		}
	}
	for _, price := range []string{"NaN", "+Inf", "-Inf"} {
		if code, _, stderr := bb(t, "stats", "--price-per-gb", price); code == 0 || !strings.Contains(stderr, "price-per-gb") {
			t.Errorf("%q exited %d: %q", price, code, stderr)
		}
	}
	for _, price := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if stats.SavePrice(price) == nil {
			t.Errorf("SavePrice accepted %v", price)
		}
	}
	if err := clean.UpdateSettings(func(s map[string]any) { s["invalid"] = math.NaN() }); err == nil {
		t.Fatal("settings writer ignored marshal error")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("rejected write changed settings: %q %v", after, err)
	}
}

func TestReportScanMatchesSchema(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("schema-private-repo")
	f.Worktree(repo, "schema-private-worktree", "schema-private-branch")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/*-worktrees']\n")
	rawSchema, err := os.ReadFile("../../schema/report.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(rawSchema, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{BaseURI: "https://busboy.sh/schema/"})
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr := bb(t, "report", "--scan", "--json")
	if code != 0 {
		t.Fatalf("report exited %d: %s", code, stderr)
	}
	var report map[string]any
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(report); err != nil {
		t.Fatal(err)
	}
	decoded := reportJSON{bugReport: &bugReport{}}
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || decoded.Scan == nil || len(decoded.Scan.Items) == 0 {
		t.Fatalf("expected a real scan with items: %v %s", err, out)
	}
	for _, it := range decoded.Scan.Items {
		if it.Verdict != verdictUnknown || it.UniqueCommits != nil || it.Path != "" || it.Branch != "" || it.Repo != "" {
			t.Errorf("unexpected item: %+v", it)
		}
	}
}

func TestReportReadsLinkedWorktreeRegistrationsAndRefs(t *testing.T) {
	f := optOutFixture(t)
	repo := core.Canonical(f.Repo("git-files"))
	first := f.Worktree(repo, "first", "packed")
	gone := f.Worktree(repo, "gone", "stale")
	f.Git(repo, "pack-refs", "--all")
	loose := f.Worktree(repo, "sibling", "loose")
	unborn := f.Worktree(repo, "missing-ref", "missing")
	head := f.Git(repo, "rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(repo, ".git", "refs", "heads", "missing")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	gd := filepath.Join(repo, ".git", "worktrees", "first")
	relative, err := filepath.Rel(first, gd)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(first, ".git", "gitdir: "+relative+"\n")
	goneRegistration := filepath.Join(repo, ".git", "worktrees", "gone")
	relative, err = filepath.Rel(goneRegistration, filepath.Join(gone, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write(goneRegistration, "gitdir", relative+"\n")

	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/git-files-worktrees/first']\n")
	code, out, stderr := bb(t, "report", "--scan", "--json", "--include-names")
	report := reportJSON{bugReport: &bugReport{}}
	if err := json.Unmarshal([]byte(out), &report); code != 0 || err != nil || report.Scan == nil || report.Scan.Incomplete {
		t.Fatalf("report exited %d: %v %s %s", code, err, stderr, out)
	}
	items := map[string]scanItem{}
	for _, it := range report.Scan.Items {
		items[filepath.Base(it.Path)] = it
	}
	for _, tc := range []struct {
		path, branch, kind string
		resolved           bool
	}{
		{first, "packed", "worktree", true},
		{loose, "loose", "worktree", true},
		{gone, "stale", "stale_registration", true},
		{unborn, "missing", "worktree", false},
	} {
		it := items[filepath.Base(tc.path)]
		unresolved := false
		for _, reason := range it.Reasons {
			unresolved = unresolved || reason.Code == reasonHeadUnresolved
		}
		if it.Kind != tc.kind || it.Branch != tc.branch || it.UniqueCommits != nil || unresolved == tc.resolved ||
			it.RepoID == "" || it.RepoID != items[filepath.Base(first)].RepoID || tc.kind == "stale_registration" && it.SizeBytes != 0 {
			t.Errorf("%s: %+v", tc.path, it)
		}
	}
	// The main working tree is only read for its worktree list, as in bb scan.
	if _, listed := items[filepath.Base(repo)]; listed || len(items) != 4 {
		t.Errorf("report listed %d items, want the 4 worktrees and registrations: %v", len(items), items)
	}
	if strings.Contains(out, head) {
		t.Fatal("report leaked a Git object ID")
	}
}

func TestReportScanDeadlines(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("timeout")
	wt := f.Worktree(repo, "worktree", "test")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/timeout-worktrees/worktree']\n")

	t.Run("worktree measurement", func(t *testing.T) {
		var measured bool
		rep, err := scanReportFilesystem(context.Background(), io.Discard, reportScanBudget, func(ctx context.Context, path string) core.SizeInfo {
			if path == wt {
				measured = true
				dl, ok := ctx.Deadline()
				// The same per-folder budget as bb scan.
				if !ok || time.Until(dl) > worktrees.SizeBudget || time.Until(dl) < worktrees.SizeBudget-time.Second {
					t.Errorf("wrong item deadline: %v", dl)
				}
				return core.SizeInfo{Bytes: 512, Complete: false}
			}
			return core.SizeInfo{Complete: true}
		})
		// As in bb scan, a folder that couldn't be measured in full says so
		// itself; the report is incomplete only when the scan ran out of time.
		var partial bool
		for _, it := range rep.Items {
			partial = partial || it.Path == core.Canonical(wt) && !it.SizeComplete && it.SizeBytes == 512
		}
		if err != nil || !measured || !partial || rep.Incomplete {
			t.Fatalf("partial worktree: %v %+v", err, rep)
		}
	})

	t.Run("whole scan", func(t *testing.T) {
		const budget = 250 * time.Millisecond
		start := time.Now()
		calls := 0
		rep, err := scanReportFilesystem(context.Background(), io.Discard, budget, func(ctx context.Context, _ string) core.SizeInfo {
			calls++
			got, ok := ctx.Deadline()
			if !ok || got.Sub(start) < budget || got.Sub(start) > budget+time.Second {
				t.Fatalf("missing overall deadline: %v", got)
			}
			<-ctx.Done()
			return core.SizeInfo{Complete: true}
		})
		if err != nil || calls != 1 || !rep.Incomplete || reportScanBudget != 90*time.Second {
			t.Fatalf("expected incomplete scan after one measurement, got %d: %v %+v", calls, err, rep)
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDetachedErrorSenderDoesNotFollowRedirects(t *testing.T) {
	optOutFixture(t)
	if err := setErrorReports(true); err != nil {
		t.Fatal(err)
	}
	oldEndpoint, oldClient := telemetryEndpoint, telemetryHTTP
	t.Cleanup(func() { telemetryEndpoint, telemetryHTTP = oldEndpoint, oldClient })
	telemetryEndpoint = "https://telemetry.example.test/original"
	body, err := json.Marshal(errorReport{Schema: errorReportSchema, Version: canonicalVersion(), OS: runtime.GOOS,
		Arch: runtime.GOARCH, InstallID: supportSettings().InstallID, Command: "scan", Kind: kindConfig, ExitCode: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := *oldClient
			var requests []string
			client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				requests = append(requests, r.Method+" "+r.URL.Path)
				w := httptest.NewRecorder()
				if r.URL.Path == "/original" {
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(status)
				}
				return w.Result(), nil
			})
			telemetryHTTP = &client
			runSendReport(bytes.NewReader(body))
			if strings.Join(requests, ", ") != "POST /original" {
				t.Fatalf("sender requests: %v", requests)
			}
		})
	}
}

func TestJSONMapRecordsUnreadableRoot(t *testing.T) {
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
	code, out, stderr := bb(t, "map", "--json", "--no-scan", root)
	var m diskmap.Map
	if err := json.Unmarshal([]byte(out), &m); code != 1 || err != nil || m.Unreadable != 1 || m.Tree == nil ||
		m.Tree.Note != "unreadable" || !strings.Contains(strings.ToLower(stderr), "permission denied") {
		t.Fatalf("map exited %d: %v %s %s", code, err, stderr, out)
	}
	if e := readLastError(); e == nil || e.Command != "map" || e.Kind != kindPermission || e.ExitCode != code {
		t.Fatalf("wrong last error: %+v", e)
	}
}

func TestReportDoesNotDoubleCountNestedCategories(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("nested")
	wt := f.Worktree(repo, "wt", "nested-wt")
	f.Write(wt, "cache/blob", strings.Repeat("x", 8192))
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/nested-worktrees']\ncategories:\n"+
		"  - id: nesting\n    labels: {en: Cache}\n    safety_class: S2\n    verdict: review\n    match: {paths: ['~/code/nested-worktrees/wt/cache'], type: dir}\n")
	code, out, stderr := bb(t, "report", "--scan", "--json")
	report := reportJSON{bugReport: &bugReport{}}
	if err := json.Unmarshal([]byte(out), &report); code != 0 || err != nil || report.Scan == nil || len(report.Scan.Items) != 2 {
		t.Fatalf("expected a worktree and a category: %d %v %s %s", code, err, stderr, out)
	}
	parent, child := report.Scan.Items[0], report.Scan.Items[1]
	totals := report.Scan.Totals
	if parent.Kind != "worktree" || child.Kind != "category" || child.SizeBytes == 0 || child.NestedInID != parent.ID || totals.Items != 1 ||
		totals.ByVerdict[verdictUnknown] != 1 || totals.Bytes != parent.SizeBytes || totals.BytesByVerdict[verdictUnknown] != parent.SizeBytes {
		t.Fatalf("wrong nesting or totals: parent=%+v child=%+v totals=%+v", parent, child, totals)
	}
}

func TestTruncatedReportRedactsNonNormalizedHome(t *testing.T) {
	f := optOutFixture(t)
	useFakeScan(t, f, 180)
	t.Setenv("HOME", f.Home+"/../"+filepath.Base(f.Home)+"//.")
	code, out, stderr := bb(t, "report", "--scan", "--json")
	report := reportJSON{bugReport: &bugReport{}}
	if err := json.Unmarshal([]byte(out), &report); code != 0 || err != nil || !report.Truncated ||
		!strings.HasPrefix(report.SavedTo, "~/.busboy/reports/") || strings.Contains(out, f.Home) {
		t.Fatalf("wrong attachment path: code=%d err=%v stderr=%s saved_to=%q", code, err, stderr, report.SavedTo)
	}
	saved := filepath.Join(f.Home, strings.TrimPrefix(report.SavedTo, "~/"))
	if _, err := os.Stat(saved); err != nil {
		t.Fatalf("missing attachment: %v", err)
	}
}

func TestReportNamesRedactOnlyUsernamePathComponents(t *testing.T) {
	f := optOutFixture(t)
	u, err := user.Current()
	if err != nil {
		t.Skipf("current username unavailable: %v", err)
	}
	rep := fakeSensitiveScan(f, 1)
	it := &rep.Items[0]
	it.Path = "/Volumes/shared/" + u.Username + "/" + u.Username + "-project"
	it.OwnerRepo = "/Volumes/" + u.Username + "/repo"
	it.Branch, it.Label = u.Username, u.Username
	for _, names := range []bool{false, true} {
		s := summarizeScan(rep, redact.NewHasher("test"), names).Items[0]
		if names {
			if s.Path != "/Volumes/shared/<user>/"+u.Username+"-project" || s.Repo != "/Volumes/<user>/repo" ||
				s.Branch != u.Username || s.Label != u.Username {
				t.Errorf("wrong named fields: %+v", s)
			}
		} else if s.Path != "" || s.Repo != "" || s.Branch != "" || s.Label != "" {
			t.Errorf("default report leaked named fields: %+v", s)
		}
	}
}
