package main

// 0.8.0 tests: update notice, bb report, anonymous error reports and the MCP
// report_issue tool. Every test runs against a fixture HOME; network calls go
// to httptest servers; no test opens a browser.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// ttyBuf is a writer that says it is a terminal, like the app's writers do.
type ttyBuf struct{ bytes.Buffer }

func (*ttyBuf) appTTY() bool  { return true }
func (*ttyBuf) appWidth() int { return 100 }

// optOutFixture: a fixture HOME with every 0.8.0 opt-out env cleared, so the
// tests behave the same on a laptop and in CI.
func optOutFixture(t *testing.T) *testfix.Fix {
	t.Helper()
	f := cacheFixture(t)
	for _, v := range []string{"CI", "CONTINUOUS_INTEGRATION", "GITHUB_ACTIONS", "GITLAB_CI", "BUILDKITE", "CIRCLECI", "TF_BUILD", "JENKINS_URL", "TEAMCITY_VERSION",
		"DO_NOT_TRACK", "BUSBOY_NO_TELEMETRY", "BUSBOY_NO_UPDATE_CHECK", "BUSBOY_LANG", "LANG", "LC_ALL"} {
		t.Setenv(v, "")
	}
	return f
}

// interactive makes run() see a person at a terminal, answering with answers.
func interactive(t *testing.T, answers string) {
	t.Helper()
	stdin = strings.NewReader(answers)
	oldTTY, oldSupport := stdinTTY, supportTTY
	stdinTTY = func() bool { return true }
	supportTTY = func() bool { return true }
	t.Cleanup(func() {
		stdin = os.Stdin
		stdinTTY, supportTTY = oldTTY, oldSupport
	})
}

func ttyRun(args ...string) (int, string, string) {
	var out, errb ttyBuf
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func withRecordErrors(t *testing.T) {
	recordErrors = true
	t.Cleanup(func() { recordErrors = false })
}

// leaks lists what must never appear in anything busboy shares.
func leaks(t *testing.T, f *testfix.Fix, s string, names ...string) []string {
	t.Helper()
	var bad []string
	for _, p := range []string{f.Home, f.Root, strings.TrimPrefix(f.Home, "/private")} {
		if strings.Contains(s, p) {
			bad = append(bad, p)
		}
	}
	if u, err := user.Current(); err == nil && len(u.Username) >= 2 {
		// as a word: "burgoa-labs/busboy" (the project) is not the user
		if regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(u.Username) + `($|[^A-Za-z0-9_-])`).MatchString(s) {
			bad = append(bad, "username "+u.Username)
		}
	}
	if h, _ := os.Hostname(); len(h) >= 3 && strings.Contains(strings.ToLower(s), strings.ToLower(h)) {
		bad = append(bad, "hostname "+h)
	}
	for _, n := range names {
		if strings.Contains(s, n) {
			bad = append(bad, n)
		}
	}
	return bad
}

// seedLastError records a failure whose command line names the home and a
// private repo, as a real one might. Only the command, flag names, kind and
// exit code are kept.
func seedLastError(t *testing.T, f *testfix.Fix) {
	t.Helper()
	withRecordErrors(t)
	recordFailure("scan", []string{"scan", "--roots", filepath.Join(f.Home, "code", "secret-repo-worktrees")}, 1, "permission")
	b, err := os.ReadFile(filepath.Join(f.Home, ".busboy", "last-error.json"))
	if err != nil {
		t.Fatal("last error not recorded:", err)
	}
	// The local record holds no argument value at all.
	if bad := leaks(t, f, string(b), "secret-repo", "code/"); len(bad) > 0 {
		t.Fatalf("last-error.json leaks %v:\n%s", bad, b)
	}
}

// The report (text and JSON) never shows the home path, the user
// or host name, or folder and repo names, with or without --include-names.
func TestReportRedacts(t *testing.T) {
	f := optOutFixture(t)
	seedLastError(t, f)
	code, out, errb := bb(t, "report", "--print")
	if code != 0 || !strings.Contains(out, "busboy report") || !strings.Contains(out, "version:") || !strings.Contains(out, "permission") {
		t.Fatalf("report --print: exit %d %s\n%s", code, errb, out)
	}
	if bad := leaks(t, f, out, "secret-repo", "acme"); len(bad) > 0 {
		t.Fatalf("report leaks %v:\n%s", bad, out)
	}
	if !strings.Contains(out, "scan · exit 1 · permission") || !regexp.MustCompile(`flags: +--roots\n`).MatchString(out) {
		t.Fatalf("report should show the command, kind and flag names:\n%s", out)
	}
	code, js, _ := bb(t, "report", "--json")
	var rep struct {
		Schema    string `json:"schema"`
		IssueURL  string `json:"issue_url"`
		LastError struct {
			Command, Kind, Message string
		} `json:"last_error"`
	}
	if code != 0 || json.Unmarshal([]byte(js), &rep) != nil || rep.Schema != "busboy.report.v1" || rep.LastError.Command != "scan" {
		t.Fatalf("report --json: exit %d\n%s", code, js)
	}
	dec, _ := url.QueryUnescape(js)
	if bad := leaks(t, f, js+dec, "secret-repo", "acme"); len(bad) > 0 {
		t.Fatalf("report --json leaks %v:\n%s", bad, js)
	}
	if !strings.HasPrefix(rep.IssueURL, issueNewURL+"?title=") || len(rep.IssueURL) > maxIssueURL {
		t.Fatalf("issue url: %d %s", len(rep.IssueURL), rep.IssueURL)
	}
	// Hashes are stable: the same name hashes the same way twice.
	_, out2, _ := bb(t, "report", "--print")
	if out2 != out {
		t.Fatal("report is not stable between runs")
	}
	// --include-names adds names only to scan items: an argument never comes back.
	_, named, _ := bb(t, "report", "--print", "--include-names")
	if bad := leaks(t, f, named, "secret-repo"); len(bad) > 0 {
		t.Fatalf("--include-names brought back an argument, leaks %v:\n%s", bad, named)
	}
}

// --scan adds a structured scan summary: no paths, repo or branch names.
func TestReportScanRedacted(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("secret-repo")
	f.Worktree(repo, "feature-secret", "feat/secret-branch")
	ghFor = func(core.Runner) core.GH { return f.GH }
	t.Cleanup(func() { ghFor = func(r core.Runner) core.GH { return core.NewGH(r) } })
	code, js, errb := bb(t, "report", "--scan", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var rep struct {
		Scan struct {
			Items []struct{ ID, Path, Branch, Repo, RepoID string } `json:"items"`
		} `json:"scan"`
	}
	if err := json.Unmarshal([]byte(js), &rep); err != nil || len(rep.Scan.Items) == 0 {
		t.Fatalf("no scan in report (%v):\n%.2000s", err, js)
	}
	if bad := leaks(t, f, js, "secret-repo", "feature-secret", "secret-branch"); len(bad) > 0 {
		t.Fatalf("scan in report leaks %v:\n%.3000s", bad, js)
	}
	for _, it := range rep.Scan.Items {
		if it.Path != "" || it.Branch != "" || it.Repo != "" || !strings.HasPrefix(it.ID, "h-") {
			t.Fatalf("scan item without --include-names: %+v", it)
		}
	}
	// --include-names: names only in the item fields, the home as ~
	_, js, _ = bb(t, "report", "--scan", "--json", "--include-names")
	json.Unmarshal([]byte(js), &rep)
	found := false
	for _, it := range rep.Scan.Items {
		if strings.Contains(it.Path, "feature-secret") {
			found = it.Branch == "feat/secret-branch" && strings.HasPrefix(it.Path, "~/")
		}
	}
	if !found {
		t.Fatalf("--include-names should add the worktree's path (as ~/…) and branch:\n%.3000s", js)
	}
}

// Ask before opening; no means nothing opens; without a terminal
// nothing opens even with --yes; a long report is cut and saved to attach.
func TestReportAsksBeforeOpening(t *testing.T) {
	f := optOutFixture(t)
	seedLastError(t, f)
	var opened []string
	old := openURL
	openURL = func(u string) error { opened = append(opened, u); return nil }
	t.Cleanup(func() { openURL = old })

	// not a terminal: prints the link, opens nothing, even with --yes
	code, out, _ := bb(t, "report", "--yes")
	if code != 0 || len(opened) != 0 || !strings.Contains(out, issueNewURL) {
		t.Fatalf("non-interactive report opened %v (exit %d):\n%s", opened, code, out)
	}
	interactive(t, "n\n")
	if _, out, _ := ttyRun("report"); len(opened) != 0 || !strings.Contains(out, "Open a prefilled GitHub issue? y/N") {
		t.Fatalf("answer no still opened %v:\n%s", opened, out)
	}
	interactive(t, "y\n")
	if _, out, _ := ttyRun("report"); len(opened) != 1 || !strings.Contains(out, "Opened a prefilled issue") {
		t.Fatalf("answer yes: opened %v:\n%s", opened, out)
	}
	u, _ := url.Parse(opened[0])
	body := u.Query().Get("body")
	if !strings.HasPrefix(opened[0], issueNewURL) || len(opened[0]) > maxIssueURL || !strings.Contains(body, "busboy report") || !strings.Contains(body, "```text") {
		t.Fatalf("issue link: %s", opened[0])
	}
	if bad := leaks(t, f, opened[0]+body+u.Query().Get("title"), "secret-repo"); len(bad) > 0 {
		t.Fatalf("issue link leaks %v", bad)
	}

	// A long report: the link holds a cut copy, the full one is saved to attach.
	// (a scan of many items: the report itself has no free text to make it long)
	useFakeScan(t, f, 120)
	interactive(t, "")
	_, out, _ = ttyRun("report", "--yes", "--scan")
	if len(opened) != 2 || len(opened[1]) > maxIssueURL || !strings.Contains(out, "too long for a link") || !strings.Contains(out, "~/.busboy/reports/report-") {
		t.Fatalf("long report: opened %d, out:\n%s", len(opened), out)
	}
	files, _ := filepath.Glob(filepath.Join(f.Home, ".busboy", "reports", "report-*.txt"))
	if len(files) != 1 {
		t.Fatalf("full report not saved: %v", files)
	}
	full, _ := os.ReadFile(files[0])
	if strings.Count(string(full), `"id": "h-`) != 120 || len(leaks(t, f, string(full), sensitive(f)...)) > 0 {
		t.Fatalf("saved report is not the full one:\n%.500s", full)
	}
	if b, _ := url.QueryUnescape(opened[1]); !strings.Contains(b, "cut to fit a link") || !strings.Contains(b, "is in "+filepath.Base(files[0])) ||
		strings.Contains(b, ".busboy") {
		t.Fatal("cut link should say so and name the file (its name only, no folder)")
	}
	// --print never asks, never opens
	interactive(t, "y\n")
	if _, out, _ := ttyRun("report", "--print"); len(opened) != 2 || strings.Contains(out, "y/N") {
		t.Fatalf("--print asked or opened:\n%s", out)
	}
}

// MCP-REPORT: report_issue is read-only, returns the redacted report and a
// prefilled link, and files, opens and writes nothing.
func TestMCPReportIssue(t *testing.T) {
	f := optOutFixture(t)
	seedLastError(t, f)
	dir := filepath.Join(f.Home, "code", "secret-proj")
	os.MkdirAll(filepath.Join(dir, "cache"), 0o755)
	before := testfix.Snapshot(t, f.Home)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(fakeDeps(t, dir)).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, _ := cs.ListTools(ctx, nil)
	found := false
	for _, tl := range tools.Tools {
		if tl.Name == "report_issue" {
			found = true
			if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint || tl.Annotations.DestructiveHint == nil || *tl.Annotations.DestructiveHint {
				t.Fatal("report_issue must be marked read-only and not destructive")
			}
			if !strings.Contains(tl.Description, "ask before filing") || !strings.Contains(tl.Description, "files nothing") {
				t.Fatalf("description must tell the agent to ask first: %s", tl.Description)
			}
		}
	}
	if !found {
		t.Fatal("no report_issue tool")
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{"include_scan": true}})
	if err != nil || res.IsError {
		t.Fatalf("report_issue: %v %+v", err, res)
	}
	txt := res.Content[0].(*mcp.TextContent).Text
	sc, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(txt, "busboy report") || !strings.Contains(txt, issueNewURL) || !strings.Contains(txt, `"verdict"`) {
		t.Fatalf("report_issue text:\n%s", txt)
	}
	dec, _ := url.QueryUnescape(txt + string(sc))
	if bad := leaks(t, f, txt+string(sc)+dec, "secret-proj", "secret-repo", "acme"); len(bad) > 0 {
		t.Fatalf("report_issue leaks %v:\n%s\n%s", bad, txt, sc)
	}
	var s struct {
		View  string `json:"view"`
		Filed bool   `json:"filed"`
		URL   string `json:"issue_url"`
	}
	json.Unmarshal(sc, &s)
	if s.View != "report_issue" || s.Filed || !strings.HasPrefix(s.URL, issueNewURL) {
		t.Fatalf("structured: %s", sc)
	}
	if testfix.Snapshot(t, f.Home) != before {
		t.Fatal("report_issue wrote files")
	}
}

// releaseServer answers GitHub's latest-release call and counts the calls.
func releaseServer(t *testing.T, tag string) *int32 {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("User-Agent") != "busboy/"+version {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		io.WriteString(w, `{"tag_name":"`+tag+`","draft":false,"prerelease":false}`)
	}))
	t.Cleanup(srv.Close)
	old := updateURL
	updateURL = srv.URL
	t.Cleanup(func() { updateURL = old })
	return &hits
}

// Once a day, cached, and the notice once a day on stderr.
func TestUpdateCheckCachesForADay(t *testing.T) {
	f := optOutFixture(t)
	hits := releaseServer(t, "v9.9.9")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clock := now
	oldClock := updateClock
	updateClock = func() time.Time { return clock } // the fetch sees the same made-up time
	t.Cleanup(func() { updateClock = oldClock })
	u := startUpdateCheck(now)
	if u == nil {
		t.Fatal("first run should check")
	}
	waitUpdateCache(t)
	c := readUpdateCache()
	if atomic.LoadInt32(hits) != 1 || c.Latest != "9.9.9" {
		t.Fatalf("hits %d latest %q", *hits, c.Latest)
	}
	// the answer is shown on a later run, never waited for
	u = &updateRun{cache: readUpdateCache()}
	if _, err := os.Stat(filepath.Join(f.Home, ".busboy", "update-check.json")); err != nil {
		t.Fatal("cache not written")
	}
	var e1 bytes.Buffer
	u.notify(&e1, now)
	if !strings.Contains(e1.String(), "busboy 9.9.9 is available (you have "+version+"): run `") || strings.Count(e1.String(), "\n") != 1 {
		t.Fatalf("notice: %q", e1.String())
	}
	for _, later := range []time.Duration{time.Hour, 23 * time.Hour} {
		u := startUpdateCheck(now.Add(later))
		if u == nil || !readUpdateCache().ClaimedAt.IsZero() || atomic.LoadInt32(hits) != 1 {
			t.Fatalf("+%v: must use the cache", later)
		}
		var e bytes.Buffer
		u.notify(&e, now.Add(later))
		if e.Len() != 0 {
			t.Fatalf("+%v: notice again the same day: %q", later, e.String())
		}
	}
	if atomic.LoadInt32(hits) != 1 {
		t.Fatalf("checked again within 24h: %d", *hits)
	}
	clock = now.Add(25 * time.Hour)
	u = startUpdateCheck(now.Add(25 * time.Hour))
	if u == nil {
		t.Fatal("a day later it checks again")
	}
	waitUpdateCache(t)
	u = &updateRun{cache: readUpdateCache()}
	var e2 bytes.Buffer
	u.notify(&e2, now.Add(25*time.Hour))
	if atomic.LoadInt32(hits) != 2 || !strings.Contains(e2.String(), "9.9.9") {
		t.Fatalf("day two: hits %d notice %q", *hits, e2.String())
	}
	// The same or an older release says nothing.
	for _, v := range []string{version, "0.7.5", "0.8.0-alpha"} {
		writeUpdateCache(updateCache{CheckedAt: now, Latest: v})
		var e bytes.Buffer
		(&updateRun{cache: readUpdateCache()}).notify(&e, now)
		if e.Len() != 0 {
			t.Fatalf("latest %s printed %q", v, e.String())
		}
	}
}

// Settings, BUSBOY_NO_UPDATE_CHECK, DO_NOT_TRACK and CI turn the
// check (and the notice) off; --json, MCP and non-terminal runs never print.
func TestUpdateCheckOptOutsAndJSON(t *testing.T) {
	f := optOutFixture(t)
	hits := releaseServer(t, "v9.9.9")
	interactive(t, "")
	stale := updateCache{CheckedAt: time.Now().Add(-48 * time.Hour), Latest: "9.9.9"}
	for _, c := range []struct {
		name string
		set  func()
	}{
		{"settings", func() { writeSettings(t, f.Home, map[string]any{"update_check": false}) }},
		{"settings string", func() { writeSettings(t, f.Home, map[string]any{"update_check": "off"}) }},
		{"BUSBOY_NO_UPDATE_CHECK", func() { t.Setenv("BUSBOY_NO_UPDATE_CHECK", "1") }},
		{"DO_NOT_TRACK", func() { t.Setenv("DO_NOT_TRACK", "1") }},
		{"CI", func() { t.Setenv("CI", "true") }},
		{"GITHUB_ACTIONS", func() { t.Setenv("GITHUB_ACTIONS", "true") }},
	} {
		writeSettings(t, f.Home, map[string]any{})
		for _, v := range []string{"BUSBOY_NO_UPDATE_CHECK", "DO_NOT_TRACK", "CI", "GITHUB_ACTIONS"} {
			t.Setenv(v, "")
		}
		writeUpdateCache(stale)
		c.set()
		if updateCheckOff() == "" || startUpdateCheck(time.Now()) != nil {
			t.Fatalf("%s: check still on", c.name)
		}
		if _, _, errb := ttyRun("history"); strings.Contains(errb, "is available") {
			t.Fatalf("%s: notice printed:\n%s", c.name, errb)
		}
	}
	for _, v := range []string{"BUSBOY_NO_UPDATE_CHECK", "DO_NOT_TRACK", "CI", "GITHUB_ACTIONS"} {
		t.Setenv(v, "")
	}
	flushBackground(time.Second)
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Fatalf("opted out, yet GitHub was asked %d times", n)
	}
	// A bad update_check value never drops the other settings.
	writeSettings(t, f.Home, map[string]any{"update_check": []int{1}, "protect_days": 3})
	if loadSettings().ProtectDays != 3 {
		t.Fatal("a bad update_check value dropped protect_days")
	}

	// Opted in, a newer version known today: the notice goes to stderr on a
	// terminal, and never with --json, to a pipe, or in MCP mode.
	writeSettings(t, f.Home, map[string]any{})
	fresh := updateCache{CheckedAt: time.Now(), Latest: "9.9.9"}
	writeUpdateCache(fresh)
	code, out, errb := ttyRun("history", "--json")
	if code != 0 || strings.Contains(out+errb, "is available") {
		t.Fatalf("--json printed the notice:\n%s\n%s", out, errb)
	}
	if _, out, errb := bb(t, "history"); strings.Contains(out+errb, "is available") {
		t.Fatal("non-terminal run printed the notice")
	}
	_, out, errb = ttyRun("history")
	if strings.Contains(out, "is available") || !strings.Contains(errb, "busboy 9.9.9 is available") {
		t.Fatalf("terminal run: notice belongs on stderr only:\nstdout %q\nstderr %q", out, errb)
	}
	if _, _, errb := ttyRun("history"); strings.Contains(errb, "is available") {
		t.Fatal("notice twice in one day")
	}
	writeUpdateCache(fresh) // notified_at reset
	var mo ttyBuf
	run([]string{"mcp", "--help"}, &mo, &mo)
	if strings.Contains(mo.String(), "is available") {
		t.Fatal("mcp printed the notice")
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Fatal("a fresh cache must not call GitHub")
	}
}

func TestVersionCompare(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.8.0", "0.8.0-dev", true}, {"0.8.0", "0.8.0", false}, {"0.8.1", "0.8.0", true}, {"0.10.0", "0.9.9", true},
		{"0.7.5", "0.8.0-dev", false}, {"1.0", "0.9.9", true}, {"v1.2.3", "1.2.3", false}, {"garbage", "0.8.0", false}, {"1.0.0", "dev", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.latest, c.current, got)
		}
	}
}

// telemetryServer records every report body.
func telemetryServer(t *testing.T) (string, *[]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &bodies, &mu
}

func setEndpoint(t *testing.T, u string) {
	old := telemetryEndpoint
	telemetryEndpoint = u
	t.Cleanup(func() { telemetryEndpoint = old })
}

// Telemetry is off by default; a no-op without an endpoint; when on, the
// payload is only version, OS/arch, command, kind, exit code and install id.
func TestTelemetryOffByDefaultAndPayload(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	srvURL, bodies, mu := telemetryServer(t)
	count := func() int { flushBackground(3 * time.Second); mu.Lock(); defer mu.Unlock(); return len(*bodies) }
	badCfg := filepath.Join(f.Home, "code", "secret-proj", "busboy.yaml")
	fail := func() {
		if code, _, _ := bb(t, "scan", "--config", badCfg); code == 0 {
			t.Fatal("scan with a missing config should fail")
		}
	}
	if st := readTelemetryStatus(); st.Choice != "not_asked" || st.Sending {
		t.Fatalf("default: %+v", st)
	}
	// Turned on, but this build has no endpoint: nothing is sent.
	if code, out, _ := bb(t, "telemetry", "on"); code != 0 || !strings.Contains(out, "no report endpoint") {
		t.Fatalf("telemetry on without endpoint: %s", out)
	}
	fail()
	if count() != 0 {
		t.Fatal("sent without an endpoint")
	}
	// The last error is kept locally either way, and redacted.
	le := readLastError()
	if le == nil || le.Command != "scan" || le.Kind != "config" || le.ExitCode != 2 {
		t.Fatalf("last error: %+v", le)
	}
	b, _ := os.ReadFile(lastErrorPath())
	if bad := leaks(t, f, string(b)); len(bad) > 0 {
		t.Fatalf("last-error.json leaks %v:\n%s", bad, b)
	}

	setEndpoint(t, srvURL)
	// Off (never asked): nothing sent.
	bb(t, "telemetry", "off")
	fail()
	if count() != 0 {
		t.Fatal("sent while off")
	}
	bb(t, "telemetry", "on")
	fail()
	if count() != 1 {
		t.Fatalf("sent %d reports", count())
	}
	mu.Lock()
	body := (*bodies)[0]
	mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	want := "arch,command,exit_code,install_id,kind,os,schema,version"
	if got := strings.Join(sortedStrings(keys), ","); got != want {
		t.Fatalf("payload keys %s, want %s", got, want)
	}
	if m["command"] != "scan" || m["kind"] != "config" || m["version"] != version || len(m["install_id"].(string)) != 32 {
		t.Fatalf("payload: %s", body)
	}
	if bad := leaks(t, f, body, "secret-proj", "busboy.yaml", "--config"); len(bad) > 0 {
		t.Fatalf("payload leaks %v: %s", bad, body)
	}
	// Usage mistakes and refusals are the user's input: recorded, not sent.
	bb(t, "scan", "--no-such-flag")
	if count() != 1 {
		t.Fatal("a usage error was sent")
	}
	// DO_NOT_TRACK and BUSBOY_NO_TELEMETRY win over the setting.
	for _, v := range []string{"DO_NOT_TRACK", "BUSBOY_NO_TELEMETRY"} {
		t.Setenv(v, "1")
		fail()
		if count() != 1 {
			t.Fatalf("%s=1 still sent", v)
		}
		if _, out, _ := bb(t, "telemetry"); !strings.Contains(out, v+" is set") {
			t.Fatalf("status should name %s:\n%s", v, out)
		}
		t.Setenv(v, "")
	}
	// Off removes the install id.
	bb(t, "telemetry", "off")
	if st := readTelemetryStatus(); st.Choice != "off" || supportSettings().InstallID != "" {
		t.Fatalf("off: %+v", st)
	}
	_, js, _ := bb(t, "telemetry", "status", "--json")
	if !strings.Contains(js, `"choice": "off"`) || !strings.Contains(js, `"sending": false`) {
		t.Fatalf("status --json: %s", js)
	}
}

func sortedStrings(s []string) []string {
	out := append([]string(nil), s...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Error reports are off by default and no
// command ever asks about them, interactive or not; only bb telemetry on
// turns them on.
func TestTelemetryAskedOnce(t *testing.T) {
	optOutFixture(t)
	setEndpoint(t, "http://127.0.0.1:1/never-called")
	for _, args := range [][]string{{"history"}, {"status"}, {"paths"}, {"history", "--json"}} {
		if _, out, errb := bb(t, args...); strings.Contains(out+errb, "y/N") {
			t.Fatalf("%v asked without a terminal", args)
		}
		interactive(t, "y\n")
		if _, out, errb := ttyRun(args...); strings.Contains(out+errb, "y/N") || strings.Contains(out+errb, "error reports") {
			t.Fatalf("%v asked at a terminal:\n%s%s", args, out, errb)
		}
		if p := supportSettings(); p.ErrorReports != nil {
			t.Fatalf("%v changed the choice: %+v", args, p)
		}
	}
	if telemetryActive(supportSettings()) {
		t.Fatal("reports would be sent without bb telemetry on")
	}
	if code, _, errb := bb(t, "telemetry", "on"); code != 0 {
		t.Fatalf("telemetry on: %d %s", code, errb)
	}
	if p := supportSettings(); p.ErrorReports == nil || !*p.ErrorReports {
		t.Fatalf("on not saved: %+v", p)
	}
}

func TestClassifyAndCommandName(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{config.Errors{{Key: "config.err.read"}}, "config"},
		{&fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}, "permission"},
		{fmt.Errorf("wrapped: %w", &fs.PathError{Op: "unlink", Path: "/x", Err: syscall.EPERM}), "permission"},
		{config.Errors{{Key: "config.err.read", Err: &fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}}}, "permission"},
		{&fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}, "disk_full"},
		{&fs.PathError{Op: "lstat", Path: "/x", Err: syscall.ENOENT}, "not_found"},
		{clean.ErrSettingsJSON, "bad_json"},
		{json.Unmarshal([]byte("{"), new(any)), "bad_json"},
		{fmt.Errorf("docker: %w", context.DeadlineExceeded), "timeout"},
		{&net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}, "network"},
		{&url.Error{Op: "Get", URL: "https://x", Err: errors.New("x")}, "network"},
		{clean.ErrLocked, "locked"},
		{errors.New("permission denied, connection refused, no such file"), "other"}, // text is never read
		{nil, ""},
	} {
		if got := errKind(c.err); got != c.want {
			t.Errorf("errKind(%v) = %s, want %s", c.err, got, c.want)
		}
	}
	for args, want := range map[string]string{"": "", "scan --json": "scan", "--no-ui version": "version", "/Users/x/secret": "unknown", "--json now": "now", "report --print": "report"} {
		if got := commandName(strings.Fields(args)); got != want {
			t.Errorf("commandName(%q) = %q, want %q", args, got, want)
		}
	}
}

var _ = scan.SchemaVersion

// waitUpdateCache waits (in the test only) until a background check wrote its answer.
func waitUpdateCache(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c := readUpdateCache(); !c.CheckedAt.IsZero() && c.ClaimedAt.IsZero() {
			// The answer is visible once renamed into place; the fetch still
			// holds the update lock until the write is synced.
			flushBackground(2 * time.Second)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("background update check never wrote its answer: %+v", readUpdateCache())
}
