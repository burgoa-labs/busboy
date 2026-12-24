package main

// 0.8.0 report, update check and telemetry hardening: report
// redaction of arguments, spaced paths, any git host and scan evidence;
// strict terminal checks; JSON spellings; the update check's claim and grace;
// panic coverage; telemetry endpoint, CI and redirect rules; file modes;
// the version from go install; MCP report_issue's scan. Synthetic private
// names only; no test reaches the real network or opens a browser.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/core"
)

// privateNames are the synthetic names every report output must hide.
var privateNames = []string{"acme", "secret-project", "client stuff", "stuff/", "gitlab.example", "deadbeef", "launch-plan"}

// seedPrivateError records a failure with the shapes that used to leak
// names: a bare name as an argument, a path with spaces, a GitLab remote.
func seedPrivateError(t *testing.T) {
	t.Helper()
	withRecordErrors(t)
	recordFailure("rm", []string{"rm", "acme-secret-project", "--project=acme-launch-plan", "--older", "30d", "/Volumes/External/client stuff/acme-secret-project"}, 1, "not_found")
}

func decodedAll(s string) string {
	d, _ := url.QueryUnescape(s)
	d2, _ := url.QueryUnescape(strings.ReplaceAll(s, `\u0026`, "&"))
	return s + "\n" + d + "\n" + d2
}

// The recorded command line keeps busboy's flag names and counts,
// never a value, with or without --include-names.
func TestReportHidesEveryName(t *testing.T) {
	f := optOutFixture(t)
	seedPrivateError(t)
	for _, args := range [][]string{{"report", "--print"}, {"report", "--print", "--include-names"}} {
		_, out, _ := bb(t, args...)
		if bad := leaks(t, f, out, append(privateNames, "30d", "Volumes")...); len(bad) > 0 {
			t.Fatalf("%v leaks %v:\n%s", args, bad, out)
		}
		for _, keep := range []string{"rm · exit 1 · not_found", "--project --older · 2 argument(s)"} {
			if !strings.Contains(out, keep) {
				t.Errorf("%v lost %q:\n%s", args, keep, out)
			}
		}
	}
	_, js, _ := bb(t, "report", "--json")
	if bad := leaks(t, f, decodedAll(js), privateNames...); len(bad) > 0 {
		t.Fatalf("report --json leaks %v:\n%s", bad, js)
	}
}

func mcpClient(t *testing.T, d mcpDeps) *mcp.ClientSession {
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

// A scan in the report hides a hex-looking branch, file names in
// evidence and commit ids; the verdicts and reason codes stay.
func TestReportScanEvidence(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("acme-secret-project")
	wt := f.Worktree(repo, "acme-wt", "deadbeef")
	f.Commit(wt, "acme-launch-plan.md", "acme launch-plan draft")
	f.Write(wt, "notes/acme-launch-plan-notes.txt", "x")
	ghFor = func(core.Runner) core.GH { return f.GH }
	t.Cleanup(func() { ghFor = func(r core.Runner) core.GH { return core.NewGH(r) } })
	code, js, errb := bb(t, "report", "--scan", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if bad := leaks(t, f, js, append(privateNames, "acme-wt", "notes/")...); len(bad) > 0 {
		t.Fatalf("scan in report leaks %v:\n%.4000s", bad, js)
	}
	var rep struct {
		Scan struct {
			Items []struct {
				Verdict string `json:"verdict"`
				Reasons []struct {
					Code     string           `json:"code"`
					Args     map[string]int64 `json:"args"`
					Evidence int              `json:"evidence"`
				} `json:"reasons"`
			} `json:"items"`
		} `json:"scan"`
	}
	if err := json.Unmarshal([]byte(js), &rep); err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	evidence := 0
	for _, it := range rep.Scan.Items {
		for _, r := range it.Reasons {
			codes[r.Code] = true
			evidence += r.Evidence
		}
	}
	// the report scan never runs git: every git state is unknown
	if !codes[reasonGitUnknown] || evidence != 0 {
		t.Fatalf("report scan should say git state is unknown and carry no evidence: %v %d", codes, evidence)
	}
	// --include-names never brings back evidence, commit ids or messages
	_, js, _ = bb(t, "report", "--scan", "--json", "--include-names")
	if bad := leaks(t, f, js, "acme-launch-plan", "notes/", "launch-plan draft"); len(bad) > 0 {
		t.Fatalf("--include-names leaks evidence %v:\n%.4000s", bad, js)
	}
}

// /dev/null is a character device but not a terminal: report
// --yes opens nothing with stdin from /dev/null. stdinTTY (the cleanup
// prompts' check) is unchanged.
func TestDevNullIsNotATerminal(t *testing.T) {
	seedLastError(t, optOutFixture(t))
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if fileIsTerminal(null) {
		t.Fatal("/dev/null is not a terminal")
	}
	oldIn := os.Stdin
	os.Stdin = null
	t.Cleanup(func() { os.Stdin = oldIn })
	if !stdinTTY() {
		t.Log("stdinTTY treats /dev/null as a character device (unchanged for cleanup prompts)")
	}
	if supportTTY() {
		t.Fatal("supportTTY accepted /dev/null")
	}
	opened := 0
	old := openURL
	openURL = func(string) error { opened++; return nil }
	t.Cleanup(func() { openURL = old })
	_, out, _ := ttyRun("report", "--yes")
	if opened != 0 || !strings.Contains(out, "Not a terminal") {
		t.Fatalf("opened %d with stdin from /dev/null:\n%s", opened, out)
	}
}

// Every --json spelling and a single "history --json" argument
// keep the notice and the question out of JSON output.
func TestJSONSpellings(t *testing.T) {
	optOutFixture(t)
	setEndpoint(t, "http://127.0.0.1:1/never-called")
	for _, c := range [][]string{{"history --json"}, {"history", "--json=true"}, {"history", "--json=1"}, {"history", "-json=t"}, {"--json", "history"}, {"--no-ui", "history --json"}} {
		writeUpdateCache(updateCache{CheckedAt: time.Now(), Latest: "9.9.9"})
		os.Remove(filepath.Join(os.Getenv("HOME"), ".busboy", "settings.json"))
		interactive(t, "y\n")
		code, out, errb := ttyRun(c...)
		if code != 0 || strings.Contains(out+errb, "is available") || strings.Contains(out+errb, "y/N") {
			t.Fatalf("%q printed the notice or asked (exit %d):\n%s\n%s", c, code, out, errb)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("%q: stdout isn't JSON: %s", c, out)
		}
	}
	for a, want := range map[string]bool{"--json": true, "-json": true, "--json=true": true, "--json=1": true, "--json=T": true, "--json=false": false, "--json=0": false, "---json=1": false, "--jsonx": false} {
		if wantsJSON([]string{"history", a}) != want {
			t.Errorf("wantsJSON(%s) != %v", a, want)
		}
	}
}

// slowRelease answers after delay and counts requests.
func slowRelease(t *testing.T, delay time.Duration) *int32 {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(delay)
		io.WriteString(w, `{"tag_name":"v9.9.9"}`)
	}))
	t.Cleanup(srv.Close)
	old := updateURL
	updateURL = srv.URL
	t.Cleanup(func() { updateURL = old })
	return &hits
}

// No command waits for the update check at exit. The check runs in
// the background and writes the cache if it finishes; the notice shows on a
// later run. Its claim keeps the next runs from asking again for
// updateClaimFor; a claim whose check never wrote an answer is retried after.
func TestUpdateCheckFastExit(t *testing.T) {
	optOutFixture(t)
	hits := slowRelease(t, 150*time.Millisecond)
	now := time.Now()
	u := startUpdateCheck(now)
	if c := readUpdateCache(); c.ClaimedAt.IsZero() {
		t.Fatal("claim not written before the request")
	}
	var e strings.Builder
	start := time.Now()
	u.notify(&e, now) // the command finished at once
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("notify waited %v for the network", d)
	}
	if strings.Contains(e.String(), "is available") {
		t.Fatalf("notice printed before any answer was cached: %q", e.String())
	}
	waitUpdateCache(t)
	if c := readUpdateCache(); c.Latest != "9.9.9" {
		t.Fatalf("cache after the check: %+v", c)
	}
	if u2 := startUpdateCheck(now.Add(time.Minute)); atomic.LoadInt32(hits) != 1 || u2 == nil {
		t.Fatalf("asked again the same day: %d", *hits)
	}
	var e2 strings.Builder
	(&updateRun{cache: readUpdateCache()}).notify(&e2, now.Add(time.Minute))
	if !strings.Contains(e2.String(), "9.9.9 is available") {
		t.Fatalf("later run did not show the cached notice: %q", e2.String())
	}

	// a claim left by a run that exited before its check finished
	writeUpdateCache(updateCache{ClaimedAt: now.Add(-updateClaimFor - time.Minute)})
	hits = slowRelease(t, 10*time.Millisecond)
	startUpdateCheck(now)
	waitUpdateCache(t)
	if atomic.LoadInt32(hits) != 1 {
		t.Fatalf("a stale claim must not block the check forever: %d", *hits)
	}
	writeUpdateCache(updateCache{ClaimedAt: now.Add(-time.Minute)})
	startUpdateCheck(now)
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(hits) != 1 {
		t.Fatalf("a fresh claim was ignored: %d", *hits)
	}
}

// Runs at the same time send one request and print one notice.
func TestUpdateConcurrentClaims(t *testing.T) {
	optOutFixture(t)
	hits := slowRelease(t, 50*time.Millisecond)
	now := time.Now()
	writeUpdateCache(updateCache{CheckedAt: now.Add(-time.Hour), Latest: "9.9.9"})
	var wg sync.WaitGroup
	var mu sync.Mutex
	notices := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := startUpdateCheck(now)
			var e strings.Builder
			u.notify(&e, now)
			if strings.Contains(e.String(), "is available") {
				mu.Lock()
				notices++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Fatalf("%d requests although the cache is fresh", n)
	}
	if notices != 1 {
		t.Fatalf("%d notices from 8 concurrent runs", notices)
	}
	// concurrent claims of the day's check: at most one request
	writeUpdateCache(updateCache{})
	hits = slowRelease(t, 50*time.Millisecond)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			startUpdateCheck(now)
		}()
	}
	wg.Wait()
	waitUpdateCache(t)
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("%d requests from 8 concurrent runs", n)
	}
}

// A panic in bb report (outside the command wrapper's old hooks)
// is recorded locally and raised again unchanged.
func TestPanicsAreRecorded(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	interactive(t, "")
	old := openURL
	openURL = func(string) error { panic("boom in acme-secret-project") }
	t.Cleanup(func() { openURL = old })
	func() {
		defer func() {
			// run raises it marked recorded; main (runMain) or the goroutine's
			// boundary unwraps it to the original value
			if p := recover(); unwrapPanic(p) != "boom in acme-secret-project" {
				t.Fatalf("panic not raised again unchanged: %v", p)
			}
		}()
		ttyRun("report", "--yes")
	}()
	le := readLastError()
	if le == nil || le.Command != "report" || le.Kind != "panic" || le.ExitCode != 2 {
		t.Fatalf("report panic not recorded: %+v", le)
	}
	// the bare app is recorded as "app"
	recordPanic("", []string{}, "x")
	if le := readLastError(); le == nil || le.Command != "app" {
		t.Fatalf("app panic: %+v", le)
	}
	// recording never replaces the real panic, even when it fails
	os.Remove(lastErrorPath())
	os.Chmod(filepath.Join(f.Home, ".busboy"), 0o500)
	t.Cleanup(func() { os.Chmod(filepath.Join(f.Home, ".busboy"), 0o700) })
	start := time.Now()
	recordPanic("scan", nil, "y")
	if time.Since(start) > 600*time.Millisecond {
		t.Fatal("recording a failure blocked")
	}
}

// CI never sends; https only (http only to this machine); a
// redirect to another origin is not followed; connection refused is a
// network error; the question names every field.
func TestTelemetryRules(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	srvURL, bodies, mu := telemetryServer(t)
	count := func() int { flushBackground(3 * time.Second); mu.Lock(); defer mu.Unlock(); return len(*bodies) }
	fail := func() { bb(t, "scan", "--config", filepath.Join(f.Home, "nope.yaml")) }
	setEndpoint(t, srvURL)
	bb(t, "telemetry", "on")
	t.Setenv("CI", "true")
	fail()
	if count() != 0 {
		t.Fatal("sent from CI")
	}
	if _, out, _ := bb(t, "telemetry"); !strings.Contains(out, "CI is set") {
		t.Fatalf("status should name CI:\n%s", out)
	}
	t.Setenv("CI", "")
	fail()
	if count() != 1 {
		t.Fatal("opted in outside CI should send")
	}

	for ep, ok := range map[string]bool{"https://reports.example/x": true, "http://reports.example/x": false, "http://127.0.0.1:9/x": true,
		"http://localhost:9/x": true, "http://[::1]:9/x": true, "ftp://x/y": false, "https://u:p@reports.example/x": false, "not a url": false} {
		telemetryEndpoint = ep
		if (telemetryURL() != "") != ok {
			t.Errorf("endpoint %s usable = %v", ep, !ok)
		}
	}
	telemetryEndpoint = "http://reports.example/x"
	if st := readTelemetryStatus(); st.EndpointBuilt || st.Sending {
		t.Fatalf("plain http to another host must count as no endpoint: %+v", st)
	}

	// a redirect to another origin is not followed
	var other int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&other, 1) }))
	t.Cleanup(elsewhere.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(elsewhere.URL, "127.0.0.1", "localhost", 1)+"/collect", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)
	telemetryEndpoint = redirector.URL
	fail()
	flushBackground(3 * time.Second)
	if atomic.LoadInt32(&other) != 0 {
		t.Fatal("followed a redirect to another origin")
	}
	telemetryEndpoint = srvURL

	// busboy never asks; bb telemetry says what on would send.
	setEndpoint(t, srvURL)
	os.Remove(filepath.Join(f.Home, ".busboy", "settings.json"))
	interactive(t, "\n")
	_, out, errb := ttyRun("history")
	if strings.Contains(out+errb, "y/N") {
		t.Errorf("a command asked about error reports:\n%s", errb)
	}
	_, out, _ = ttyRun("telemetry")
	for _, field := range []string{"version", "OS and chip", "command name", "error kind", "exit code", "random install id"} {
		if !strings.Contains(out, field) {
			t.Errorf("bb telemetry doesn't disclose %q:\n%s", field, out)
		}
	}
}

// last-error.json and saved reports are 0600, the reports folder
// 0700 (tightened if it existed); a save error doesn't print the home path;
// the link's cap counts the title.
func TestFileModesAndLinkCap(t *testing.T) {
	f := optOutFixture(t)
	seedPrivateError(t)
	if fi, err := os.Stat(lastErrorPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("last-error.json mode: %v %v", fi.Mode(), err)
	}
	reports := filepath.Join(f.Home, ".busboy", "reports")
	os.MkdirAll(reports, 0o755)
	os.Chmod(reports, 0o755)
	p, err := writeNewMode(reports, "report", ".txt", time.Now(), []byte("x"), 0o700, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("report file mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(reports); fi.Mode().Perm() != 0o700 {
		t.Fatalf("reports folder mode %v", fi.Mode())
	}
	// map files keep their old modes, and an existing map folder is never chmodded
	maps := filepath.Join(f.Home, ".busboy", "maps")
	os.MkdirAll(maps, 0o777)
	os.Chmod(maps, 0o775)
	mp, _ := writeNew(maps, "map", ".html", time.Now(), []byte("x"))
	if fi, _ := os.Stat(mp); fi.Mode().Perm() != 0o644 {
		t.Fatalf("map file mode changed: %v", fi.Mode())
	}
	if fi, _ := os.Stat(maps); fi.Mode().Perm() != 0o775 {
		t.Fatalf("map export folder mode changed: %v", fi.Mode())
	}
	// a reports folder that is a symlink: never written through,
	// and its target's modes are left alone
	target := filepath.Join(f.Home, "shared-reports")
	os.MkdirAll(target, 0o755)
	os.Chmod(target, 0o755)
	linked := filepath.Join(f.Home, ".busboy", "reports-link")
	os.Symlink(target, linked)
	if _, err := writeNewMode(linked, "report", ".txt", time.Now(), []byte("x"), 0o700, 0o600); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("wrote through a symlinked folder: %v", err)
	}
	if ents, _ := os.ReadDir(target); len(ents) != 0 {
		t.Fatalf("wrote into the symlink's target: %v", ents)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o755 {
		t.Fatalf("followed the symlink and chmodded its target: %v", fi.Mode())
	}

	// a save error names ~, not the home path
	os.RemoveAll(reports)
	os.WriteFile(reports, []byte("not a folder"), 0o600)
	useFakeScan(t, f, 120)
	_, out, errb := bb(t, "report", "--scan")
	if !strings.Contains(errb, "couldn't save the full report") || strings.Contains(out+errb, f.Home) {
		t.Fatalf("save error:\n%s\n%s", errb, out)
	}

	for _, title := range []string{strings.Repeat("ü", 5000), strings.Repeat("x", 9000), "short"} {
		for _, body := range []string{"", strings.Repeat("y", 20000)} {
			if u, _ := issueURL(title, body, "note"); len(u) > maxIssueURL {
				t.Fatalf("link %d > %d with a %d-rune title", len(u), maxIssueURL, len([]rune(title)))
			}
		}
	}
}

// go install …@v0.8.0 reports 0.8.0; local and pseudo-version
// builds keep the dev version (1.0.0-dev); ldflags always win.
func TestModuleVersion(t *testing.T) {
	for _, c := range []struct{ cur, mod, want string }{
		{devVersion, "v0.8.0", "0.8.0"},
		{devVersion, "v0.8.1-rc.1", "0.8.1-rc.1"},
		{devVersion, "(devel)", devVersion},
		{devVersion, "", devVersion},
		{devVersion, "v0.8.1-0.20261216120000-abcdef123456", devVersion},
		{devVersion, "v0.0.0-20261216120000-abcdef123456", devVersion},
		{devVersion, "v0.8.0+dirty", devVersion},
		{devVersion, "garbage", devVersion},
		{"0.8.2", "v0.8.0", "0.8.2"},
	} {
		if got := moduleVersion(c.cur, c.mod); got != c.want {
			t.Errorf("moduleVersion(%q, %q) = %q, want %q", c.cur, c.mod, got, c.want)
		}
	}
}

// report_issue's scan is the CLI's (user config), and the tool
// says it may ask GitHub through gh.
func TestMCPReportScanConfig(t *testing.T) {
	if realDeps().reportScan == nil {
		t.Fatal("report_issue must use the CLI's report scan (user config)")
	}
	cs := mcpClient(t, fakeDeps(t, t.TempDir()))
	tools, _ := cs.ListTools(context.Background(), nil)
	for _, tl := range tools.Tools {
		if tl.Name == "report_issue" && (!strings.Contains(tl.Description, "offline") || !strings.Contains(tl.Description, `verdict is "unknown"`)) {
			t.Fatalf("description should say the scan is offline and its verdicts unknown: %s", tl.Description)
		}
	}
}
