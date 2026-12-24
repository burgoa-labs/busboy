package main

// Reports and telemetry are an allowlist of fields busboy defines.
// Every test feeds sensitive strings in (paths under the fixture home, the
// user and host names, a URL with ?token=, branch names, "Launch On Hold",
// "<draft>ClientName", a digits name, Spanish error text) and checks that
// none comes out anywhere. Also: one record per panic,
// typed error kinds, the update fetch's claim token, explicit telemetry off
// winning over the question, pinned GoReleaser. No test reaches the network.

import (
	"context"
	"encoding/json"
	"io"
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
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

const (
	privateURL     = "https://gitlab.example.com/acme/secret-repo?token=s3cr3t-tok&q=private-query"
	privateSpanish = "no se pudo abrir el archivo del cliente"
	privateDigits  = "8675309314"
)

// sensitive is every string a report must never show, whatever the flags.
func sensitive(f *testfix.Fix) []string {
	s := []string{"gitlab.example", "token=", "s3cr3t-tok", "private-query", privateSpanish, "archivo del cliente", "Launch On Hold",
		"<draft>ClientName", "ClientName", privateDigits, "launch-on-hold-branch", "secret-evidence", "deadbeefcafe", "ClientApp",
		"clientname-cat", "acme"}
	if u, err := user.Current(); err == nil && len(u.Username) >= 2 {
		s = append(s, "/Users/"+u.Username)
	}
	return append(s, f.Home)
}

// alwaysHidden is what must never appear even with --include-names: message
// bodies, tokens and queries, evidence, commit ids, reason arguments.
var alwaysHidden = []string{"gitlab.example", "token=", "s3cr3t-tok", "private-query", privateSpanish, "archivo del cliente", "secret-evidence",
	"deadbeefcafe", "ClientApp"}

// fakeSensitiveScan is a scan whose every free-text field is private.
func fakeSensitiveScan(f *testfix.Fix, n int) *scan.Report {
	h, _ := os.Hostname()
	rep := &scan.Report{Schema: scan.SchemaVersion, Host: h, StartedAt: time.Now(), DurationMs: 1234,
		ConfigSource: filepath.Join(f.Home, ".busboy", "config.yaml"), Roots: []string{filepath.Join(f.Home, "code", "Launch On Hold")},
		Warnings: []string{privateSpanish + ": " + filepath.Join(f.Home, "code", "Launch On Hold") + " " + privateURL}}
	for i := 0; i < n; i++ {
		repo := filepath.Join(f.Home, "code", "<draft>ClientName")
		it := core.Item{ID: "wt_000000", Rule: "category.clientname-cat", Kind: "category", Category: "clientname-cat", Label: "<draft>ClientName label",
			SafetyClass: core.S2, Path: filepath.Join(f.Home, "code", "Launch On Hold", privateDigits, strings.Repeat("x", i%3)), OwnerRepo: repo,
			Branch: "feat/launch-on-hold-branch", SizeBytes: 4096, SizeComplete: true, NewestMTime: time.Now().Add(-72 * time.Hour).Unix(),
			NestedIn: repo, Verdict: core.Review, UniqueCommits: []string{"deadbeefcafe1234"},
			Fingerprint: core.Fingerprint{Head: "deadbeefcafe5678", StashRefs: "stash@{0}: WIP on launch-on-hold-branch"},
			Reasons: []core.Reason{
				{Code: core.UniqueCommits, Severity: core.Warn, Message: privateSpanish + " " + privateURL, Args: map[string]string{"count": "3", "branch": "feat/launch-on-hold-branch"},
					Evidence: []string{"secret-evidence.txt", "deadbeefcafe1234 Launch On Hold"}},
				{Code: "CLIENTNAME_CODE", Severity: core.Block, Message: "<draft>ClientName", Args: map[string]string{"apps": "ClientApp", "days": "12"}},
			}}
		rep.Items = append(rep.Items, it)
	}
	rep.Totals = scan.Totals{Items: n, Bytes: int64(n) * 4096, ByVerdict: map[string]int{"review": n, "<draft>ClientName": 1},
		BytesByVerdict: map[string]int64{"review": int64(n) * 4096}}
	return rep
}

func useFakeScan(t *testing.T, f *testfix.Fix, n int) {
	t.Helper()
	old := reportScanner
	reportScanner = func(io.Writer) (*scan.Report, error) { return fakeSensitiveScan(f, n), nil }
	t.Cleanup(func() { reportScanner = old })
}

// seedSensitiveError records a failure whose command line is all private.
func seedSensitiveError(t *testing.T, f *testfix.Fix) {
	t.Helper()
	withRecordErrors(t)
	recordFailure("rm", []string{"rm", filepath.Join(f.Home, "code", "Launch On Hold"), "--project=" + privateURL, "--older", "<draft>ClientName",
		"--no-such-" + privateDigits, privateSpanish, "--json"}, 1, kindNotFound)
}

var nameLine = regexp.MustCompile(`(?m)^\s*"(path|branch|repo|label)": .*$`)

// withoutNameFields drops the --include-names fields (JSON lines and keys).
func withoutNameFields(s string) string { return nameLine.ReplaceAllString(s, "") }

func dropNameKeys(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range []string{"path", "branch", "repo", "label"} {
			delete(x, k)
		}
		for k, e := range x {
			x[k] = dropNameKeys(e)
		}
	case []any:
		for i := range x {
			x[i] = dropNameKeys(x[i])
		}
	}
	return v
}

// unescapeAll is s as written, URL-decoded, and with JSON's escapes of < > &
// undone, so an escaped name can't slip past a check.
func unescapeAll(s string) string {
	bs := string(rune(92)) // a backslash
	j := strings.NewReplacer(bs+"u003c", "<", bs+"u003e", ">", bs+"u0026", "&").Replace(s)
	d, _ := url.QueryUnescape(s)
	dj, _ := url.QueryUnescape(j)
	return s + "\n" + j + "\n" + d + "\n" + dj + "\n" + decoded(s)
}

// decoded is s fully decoded: JSON escapes of < > &, URL encoding, and a
// report inside a JSON string (issue_url) back as lines.
func decoded(s string) string {
	bs := string(rune(92))
	j := strings.NewReplacer(bs+"u003c", "<", bs+"u003e", ">", bs+"u0026", "&").Replace(s)
	dj, err := url.QueryUnescape(j)
	if err != nil {
		dj = j
	}
	return strings.NewReplacer(bs+"n", "\n", bs+`"`, `"`).Replace(dj)
}

// No sensitive string in the text report, JSON report, decoded issue
// link, saved attachment or MCP report_issue (text and structured), with or
// without --include-names; with it, names only in the item name fields.
func TestAllowlistEverywhere(t *testing.T) {
	f := optOutFixture(t)
	seedSensitiveError(t, f)
	useFakeScan(t, f, 120)
	var opened []string
	old := openURL
	openURL = func(u string) error { opened = append(opened, u); return nil }
	t.Cleanup(func() { openURL = old })

	for _, names := range []bool{false, true} {
		extra := []string{}
		if names {
			extra = []string{"--include-names"}
		}
		check := func(what, s string) {
			t.Helper()
			all := unescapeAll(s)
			if bad := leaks(t, f, all, alwaysHidden...); len(bad) > 0 {
				t.Fatalf("names=%v %s leaks %v:\n%.3000s", names, what, bad, all)
			}
			if rest := withoutNameFields(decoded(s)); len(leaks(t, f, rest, sensitive(f)...)) > 0 {
				bad := leaks(t, f, rest, sensitive(f)...)
				i := max(strings.Index(rest, strings.TrimPrefix(bad[0], "username ")), 0)
				t.Fatalf("names=%v %s leaks %v outside the name fields, at:\n%s", names, what, bad, rest[max(i-300, 0):min(i+300, len(rest))])
			}
		}
		_, out, _ := bb(t, append([]string{"report", "--print", "--scan"}, extra...)...)
		check("text", out)
		if !strings.Contains(out, "rm · exit 1 · not_found") || !strings.Contains(out, "--project --older --json · 1 other flag(s) · 2 argument(s)") {
			t.Fatalf("text lost the structured fields:\n%.1500s", out)
		}
		_, js, _ := bb(t, append([]string{"report", "--json", "--scan"}, extra...)...)
		check("json", js)
		var rep struct {
			NamesIncluded bool `json:"names_included"`
			Scan          struct {
				Items []struct {
					ID, Category, Rule, Path, Branch, Repo, Label string
					Reasons                                       []struct {
						Code     string
						Args     map[string]int64
						Evidence int
					}
				}
				Warnings int
			}
		}
		if err := json.Unmarshal([]byte(js), &rep); err != nil || rep.NamesIncluded != names || len(rep.Scan.Items) != 120 || rep.Scan.Warnings != 1 {
			t.Fatalf("json: %v\n%.1500s", err, js)
		}
		it := rep.Scan.Items[0]
		if !strings.HasPrefix(it.ID, "h-") || !strings.HasPrefix(it.Category, "h-") || !strings.HasPrefix(it.Rule, "category.h-") ||
			it.Reasons[0].Code != core.UniqueCommits || it.Reasons[0].Args["count"] != 3 || len(it.Reasons[0].Args) != 1 ||
			it.Reasons[0].Evidence != 2 || !strings.HasPrefix(it.Reasons[1].Code, "h-") || len(it.Reasons[1].Args) != 0 { // a code busboy doesn't define keeps no argument
			t.Fatalf("item fields: %+v", it)
		}
		if names != (it.Path != "") || names && (!strings.HasPrefix(it.Path, "~/code/Launch On Hold/") || it.Branch != "feat/launch-on-hold-branch" || it.Label == "") {
			t.Fatalf("names=%v name fields: %+v", names, it)
		}

		// the cut link and the saved attachment
		interactive(t, "")
		n := len(opened)
		if _, out, _ := ttyRun(append([]string{"report", "--yes", "--scan"}, extra...)...); len(opened) != n+1 || !strings.Contains(out, "too long for a link") {
			t.Fatalf("long report: opened %d\n%.500s", len(opened)-n, out)
		}
		check("issue link", opened[n])
		files, _ := filepath.Glob(filepath.Join(f.Home, ".busboy", "reports", "report-*.txt"))
		if len(files) == 0 {
			t.Fatal("full report not saved")
		}
		for _, p := range files {
			b, _ := os.ReadFile(p)
			check("attachment", string(b))
		}

		// MCP report_issue
		d := fakeDeps(t, filepath.Join(f.Home, "code", "Launch On Hold"))
		d.reportScan = func(context.Context) (*scan.Report, error) { return fakeSensitiveScan(f, 3), nil }
		cs := mcpClient(t, d)
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{"include_scan": true}})
		if err != nil || res.IsError {
			t.Fatalf("report_issue: %v", err)
		}
		check("mcp text", res.Content[0].(*mcp.TextContent).Text)
		sc, _ := json.Marshal(res.StructuredContent)
		if bad := leaks(t, f, unescapeAll(string(sc)), sensitive(f)...); len(bad) > 0 {
			t.Fatalf("mcp structured leaks %v:\n%s", bad, sc) // MCP never includes names
		}
		var v any
		json.Unmarshal(sc, &v)
		b2, _ := json.Marshal(dropNameKeys(v))
		check("mcp structured", string(b2))
	}
}

// An old-format or edited last-error.json (args, message, odd kind,
// command, version, flags and frames) brings no free text into a report.
func TestOldAndEditedLastError(t *testing.T) {
	f := optOutFixture(t)
	os.MkdirAll(filepath.Join(f.Home, ".busboy"), 0o700)
	old := map[string]any{"time": time.Now(), "version": "0.8.0-<draft>ClientName", "os": "darwin " + privateDigits, "arch": "arm64",
		"command": "Launch On Hold", "args": []string{"rm", filepath.Join(f.Home, "Launch On Hold"), "--project=" + privateURL},
		"exit_code": 1, "kind": privateSpanish, "message": "open " + filepath.Join(f.Home, "Launch On Hold") + ": " + privateSpanish + " " + privateURL,
		"flags": []string{"--json", "--<draft>ClientName", "--" + privateDigits}, "unknown_flags": -4, "positional_args": 2,
		"stack": []map[string]any{{"func": "main.runReport", "file": "report.go", "line": 10}, {"func": "acme.com/ClientName.Steal", "file": "x.go", "line": 1},
			{"func": "main.ok", "file": filepath.Join(f.Home, "Launch On Hold", "x.go"), "line": 2}, {"func": "ClientName.Do", "file": "a.go"},
			{"func": "main.f(" + privateURL + ")", "file": "a.go"}}}
	b, _ := json.Marshal(old)
	os.WriteFile(lastErrorPath(), b, 0o600)
	le := readLastError()
	if le == nil || le.Command != "unknown" || le.Kind != kindOther || le.Version != "unknown" || le.OS != "" || len(le.Flags) != 1 ||
		le.Flags[0] != "--json" || le.UnknownFlags != 2 || le.Positional != 2 || len(le.Stack) != 0 || le.StackFrames != 5 { // Saved names are never used, only counted
		t.Fatalf("sanitized: %+v", le)
	}
	_, out, _ := bb(t, "report", "--print")
	_, js, _ := bb(t, "report", "--json")
	if bad := leaks(t, f, unescapeAll(out+js), sensitive(f)...); len(bad) > 0 {
		t.Fatalf("an old record leaks %v:\n%s\n%s", bad, out, js)
	}
}

// The telemetry body is the fixed small struct, whatever the failure:
// a config error from a private path and a panic with private text.
func TestTelemetryBody(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	resetPanicClaim(t)
	srvURL, bodies, mu := telemetryServer(t)
	setEndpoint(t, srvURL)
	bb(t, "telemetry", "on")
	bb(t, "scan", "--config", filepath.Join(f.Home, "Launch On Hold", privateDigits+".yaml"), "--roots", privateURL)
	recordPanic("report", []string{"report", "--include-names", privateURL}, "panic: "+privateSpanish+" "+privateURL)
	flushBackground(3 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(*bodies) != 2 {
		t.Fatalf("%d reports sent", len(*bodies))
	}
	for _, body := range *bodies {
		var m map[string]any
		json.Unmarshal([]byte(body), &m)
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		if got := strings.Join(sortedStrings(keys), ","); got != "arch,command,exit_code,install_id,kind,os,schema,version" {
			t.Fatalf("payload keys %s", got)
		}
		if bad := leaks(t, f, unescapeAll(body), append(sensitive(f), "--", "runReport", ".go")...); len(bad) > 0 {
			t.Fatalf("telemetry body leaks %v: %s", bad, body)
		}
	}
}

// resetPanicClaim is a no-op: there is no process-wide panic claim (each
// panic carries its own recorded mark); kept so the tests that call it read the same.
func resetPanicClaim(t *testing.T) {}

// A panic in a command the app runs passes run()'s recover and the
// app goroutine's: it is recorded once, sent once, and the exit waits one
// grace (<= ~0.5 s) even when the endpoint stalls.
func TestPanicRecordedOnce(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	resetPanicClaim(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(3 * time.Second)
	}))
	t.Cleanup(srv.Close)
	setEndpoint(t, srv.URL)
	bb(t, "telemetry", "on")
	interactive(t, "")
	old := openURL
	openURL = func(string) error { panic("boom " + privateURL) }
	t.Cleanup(func() { openURL = old })
	before := failureRecords.Load()
	start := time.Now()
	done := make(chan any, 1)
	go func() { // the app's command goroutine: recordGoroutinePanic around run
		defer func() { done <- recover() }()
		defer recordGoroutinePanic()
		var out, errb ttyBuf
		run([]string{"report", "--yes"}, &out, &errb)
	}()
	p := <-done
	d := time.Since(start)
	if p != "boom "+privateURL {
		t.Fatalf("panic not raised again unchanged: %v", p)
	}
	if d > 600*time.Millisecond {
		t.Fatalf("waited %v: more than one grace", d)
	}
	time.Sleep(100 * time.Millisecond)
	if n := failureRecords.Load() - before; n != 1 {
		t.Fatalf("recorded %d times", n)
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("sent %d times", n)
	}
	if le := readLastError(); le == nil || le.Command != "report" || le.Kind != kindPanic || len(le.Stack) == 0 {
		t.Fatalf("record: %+v", le)
	}
	b, _ := os.ReadFile(lastErrorPath())
	if bad := leaks(t, f, string(b), sensitive(f)...); len(bad) > 0 {
		t.Fatalf("record leaks %v: %s", bad, b)
	}
}

// Kinds come from error types, so Spanish output classifies exactly
// like English: a config error and a permission error in both.
func TestKindsSameInEnglishAndSpanish(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads unreadable files")
	}
	f := optOutFixture(t)
	withRecordErrors(t)
	bad := filepath.Join(f.Home, "broken.yaml")
	os.WriteFile(bad, []byte("categories: [\n"), 0o600)
	locked := filepath.Join(f.Home, "locked.yaml")
	os.WriteFile(locked, []byte("categories: []\n"), 0o000)
	kinds := map[string][]string{}
	for _, lang := range []string{"en", "es"} {
		t.Setenv("BUSBOY_LANG", lang)
		for _, c := range []struct{ name, cfg string }{{"config", bad}, {"permission", locked}, {"missing", filepath.Join(f.Home, "nope.yaml")}} {
			os.Remove(lastErrorPath())
			_, _, errb := bb(t, "scan", "--config", c.cfg)
			le := readLastError()
			if le == nil {
				t.Fatalf("%s %s: nothing recorded (%s)", lang, c.name, errb)
			}
			kinds[c.name] = append(kinds[c.name], le.Kind)
		}
		os.Remove(lastErrorPath())
		bb(t, "scan", "--no-such-flag")
		kinds["usage"] = append(kinds["usage"], readLastError().Kind)
	}
	want := map[string]string{"config": kindConfig, "permission": kindPermission, "missing": kindConfig, "usage": kindUsage}
	for name, got := range kinds {
		if len(got) != 2 || got[0] != want[name] || got[1] != want[name] {
			t.Errorf("%s: en/es kinds %v, want %s", name, got, want[name])
		}
	}
}

// busboy --update-fetch only asks GitHub with the claim's token or a
// claim of its own: direct with a fresh cache sends nothing, a replayed
// token sends nothing, the normal path sends one request.
func TestUpdateFetchClaim(t *testing.T) {
	optOutFixture(t)
	hits := slowRelease(t, 0)
	var token string
	old := spawnUpdateFetch
	spawnUpdateFetch = func(tok string) error { token = tok; return nil } // started, not run yet
	t.Cleanup(func() { spawnUpdateFetch = old })
	now := time.Now()

	// direct, fresh cache: nothing
	writeUpdateCache(updateCache{CheckedAt: now.Add(-time.Hour)})
	if !updateFetchMain([]string{updateFetchArg}) || atomic.LoadInt32(hits) != 0 {
		t.Fatalf("direct with a fresh cache asked GitHub: %d", *hits)
	}
	// a fresh claim that belongs to another run: nothing, with no or a wrong token
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour), ClaimedAt: now.Add(-time.Minute), ClaimToken: "someone-elses"})
	updateFetchMain([]string{updateFetchArg})
	updateFetchMain([]string{updateFetchArg, "forged"})
	if atomic.LoadInt32(hits) != 0 {
		t.Fatalf("took over another run's claim: %d", *hits)
	}
	// normal path: the claim's token, one request
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour)})
	startUpdateCheck(now)
	if token == "" || readUpdateCache().ClaimToken != token {
		t.Fatalf("claim token not saved: %q %+v", token, readUpdateCache())
	}
	updateFetchMain([]string{updateFetchArg, token})
	if atomic.LoadInt32(hits) != 1 || readUpdateCache().Latest != "9.9.9" || readUpdateCache().ClaimToken != "" {
		t.Fatalf("normal path: hits %d cache %+v", *hits, readUpdateCache())
	}
	// replayed token: nothing
	updateFetchMain([]string{updateFetchArg, token})
	if atomic.LoadInt32(hits) != 1 {
		t.Fatalf("replayed token asked again: %d", *hits)
	}
	// replay while the first fetch is still running (token consumed, claim fresh)
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour)})
	startUpdateCheck(now)
	if _, ok := takeFetchClaim(token, time.Now()); !ok {
		t.Fatal("a fresh token must be accepted once")
	}
	if _, ok := takeFetchClaim(token, time.Now()); ok {
		t.Fatal("a token must be consumed exactly once")
	}
	// direct with a stale cache and no claim: it takes its own claim and asks once
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour)})
	updateFetchMain([]string{updateFetchArg})
	if atomic.LoadInt32(hits) != 2 {
		t.Fatalf("direct with a stale cache: %d", *hits)
	}
	if updateFetchMain([]string{updateFetchArg, "a", "b"}) || updateFetchMain([]string{"scan"}) {
		t.Fatal("only --update-fetch [token] is the fetch")
	}
}

// bb telemetry off while the question is open wins: the answer is
// saved only if error_reports is still unset in the same locked transaction.
func TestExplicitOffWinsOverConsent(t *testing.T) {
	f := optOutFixture(t)
	setEndpoint(t, "http://127.0.0.1:1/never-called")
	interactive(t, "y\n")
	old := afterConsentAsk
	t.Cleanup(func() { afterConsentAsk = old })
	afterConsentAsk = func() {
		if code, _, _ := bb(t, "telemetry", "off"); code != 0 {
			t.Error("telemetry off failed")
		}
	}
	var w strings.Builder
	maybeAskErrorReports(&w)
	if !strings.Contains(w.String(), "y/N") {
		t.Fatalf("not asked: %s", w.String())
	}
	if p := supportSettings(); p.ErrorReports == nil || *p.ErrorReports || p.InstallID != "" {
		t.Fatalf("the yes overwrote an explicit off: %+v", p)
	}
	// an off after the answer overwrites it
	os.Remove(filepath.Join(f.Home, ".busboy", "settings.json"))
	os.Remove(filepath.Join(f.Home, ".busboy", "error-reports-asked"))
	afterConsentAsk = func() {}
	interactive(t, "y\n")
	maybeAskErrorReports(&w)
	if p := supportSettings(); p.ErrorReports == nil || !*p.ErrorReports {
		t.Fatalf("yes not saved: %+v", p)
	}
	bb(t, "telemetry", "off")
	if p := supportSettings(); *p.ErrorReports || p.InstallID != "" {
		t.Fatalf("off after the answer: %+v", p)
	}
	// concurrent explicit writes never lose to the question
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); setErrorReports(false) }()
	}
	wg.Wait()
	if ok, _ := saveConsentAnswer(true); ok {
		t.Fatal("the answer was saved over an explicit choice")
	}
}

// GoReleaser and its action are pinned to the same exact versions in
// CI and release, and the snapshot job checks what it built.
func TestGoReleaserPinned(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	ci, rel := read("ci.yml"), read("release.yml")
	action := regexp.MustCompile(`goreleaser/goreleaser-action@(\S+)`)
	ver := regexp.MustCompile(`(?m)^\s*version:\s*"?([^"\s]+)"?\s*$`)
	var actions, versions []string
	for _, s := range []string{ci, rel} {
		for _, m := range action.FindAllStringSubmatch(s, -1) {
			actions = append(actions, m[1])
		}
		for _, m := range ver.FindAllStringSubmatch(s, -1) {
			versions = append(versions, m[1])
		}
	}
	if len(actions) < 3 || len(versions) < 3 {
		t.Fatalf("actions %v versions %v", actions, versions)
	}
	exact := regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	for _, l := range [][]string{actions, versions} {
		for _, v := range l {
			if v != l[0] || !exact.MatchString(v) {
				t.Fatalf("not one exact pinned version: %v", l)
			}
		}
	}
	for _, want := range []string{"darwin_amd64.tar.gz", "darwin_arm64.tar.gz", "linux_amd64.tar.gz", "linux_arm64.tar.gz", "checksums.txt",
		"sha256sum -c checksums.txt", "scripts/formula.sh", "scripts/downloads.sh"} { // Checksums verified, formula and downloads checked
		if !strings.Contains(ci, want) {
			t.Errorf("ci snapshot job doesn't check %s", want)
		}
	}
}

var _ = testfix.Snapshot
