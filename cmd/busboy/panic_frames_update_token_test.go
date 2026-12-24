package main

// Frames in a report come from this binary, never from the file;
// one strict version everywhere; report scans run no repository-configured
// helper; JSON config failures classify like text; one recording boundary
// per panic; error reports survive a slow network past exit; update-fetch
// tokens expire and own their result; report's flags echo nothing; the
// saved attachment never follows a link. No test reaches the network.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/redact"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// ---------- Saved frames ----------

//go:noinline
func panicBoom() { panic("r6 boom") }

// A real panic's frames are rebuilt by this binary from the saved
// program counters and match what was recorded.
func TestPanicFramesRebuiltFromBinary(t *testing.T) {
	optOutFixture(t)
	withRecordErrors(t)
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		defer recordGoroutinePanic()
		panicBoom()
	}()
	if p := <-done; p != "r6 boom" {
		t.Fatalf("raised %v", p)
	}
	b, _ := os.ReadFile(lastErrorPath())
	var raw lastError
	json.Unmarshal(b, &raw)
	if len(raw.StackPCs) == 0 || raw.StackBinary != binaryID() || binaryID() == "" {
		t.Fatalf("no counters saved: %s", b)
	}
	le := readLastError()
	if le == nil || len(le.Stack) == 0 || le.Stack[0].Func != "github.com/burgoa-labs/busboy/cmd/busboy.panicBoom" && le.Stack[0].Func != "main.panicBoom" {
		t.Fatalf("frames: %+v", le)
	}
	if fmt.Sprint(le.Stack) != fmt.Sprint(raw.Stack) || le.StackFrames != len(le.Stack) || le.StackPCs != nil || le.StackBinary != "" {
		t.Fatalf("rebuilt %+v, saved %+v", le.Stack, raw.Stack)
	}
}

// Hand-written frames never reach a report: names in the file are
// ignored; counters from another binary are dropped (count kept); counters
// that claim to be this binary's only ever name this binary's functions.
func TestHandWrittenFramesIgnored(t *testing.T) {
	f := optOutFixture(t)
	os.MkdirAll(filepath.Join(f.Home, ".busboy"), 0o700)
	frames := []map[string]any{{"func": "main.PrivateProject", "file": "ClientName.go", "line": 7}, {"func": "main.runReport", "file": "ClientName.go", "line": 1}}
	write := func(bin string, pcs []int64) {
		rec := map[string]any{"schema": lastErrorSchema, "time": time.Now(), "version": devVersion, "command": "report", "exit_code": 2, "kind": "panic",
			"stack": frames, "stack_frames": 2, "stack_pcs": pcs, "stack_binary": bin}
		b, _ := json.Marshal(rec)
		os.WriteFile(lastErrorPath(), b, 0o600)
	}
	check := func(what string) *lastError {
		t.Helper()
		_, out, _ := bb(t, "report", "--print")
		_, js, _ := bb(t, "report", "--json")
		cs := mcpClient(t, fakeDeps(t, t.TempDir()))
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatal(err)
		}
		sc, _ := json.Marshal(res.StructuredContent)
		all := unescapeAll(out + js + res.Content[0].(*mcp.TextContent).Text + string(sc))
		for _, bad := range []string{"PrivateProject", "ClientName", "stack_pcs", "stack_binary"} {
			if strings.Contains(all, bad) {
				t.Fatalf("%s: %q in the report:\n%s", what, bad, out)
			}
		}
		return readLastError()
	}
	// no counters (an older or hand-written record): a count only
	write("", nil)
	if le := check("names only"); len(le.Stack) != 0 || le.StackFrames != 2 {
		t.Fatalf("names only: %+v", le)
	}
	if _, out, _ := bb(t, "report", "--print"); !strings.Contains(out, "2 frame(s), saved by another busboy build") {
		t.Fatalf("count not shown:\n%s", out)
	}
	// counters from another binary
	write(strings.Repeat("ab", 16), []int64{0, 16, 64})
	if le := check("other binary"); len(le.Stack) != 0 || le.StackFrames != 2 {
		t.Fatalf("other binary: %+v", le)
	}
	// counters "from this binary", made up: only this binary's own symbols
	write(binaryID(), []int64{0, 1, 4096, -4096, 1 << 40, -(1 << 40), 123456})
	le := check("made-up counters")
	for _, fr := range le.Stack {
		if !frameFunc.MatchString(fr.Func) || strings.Contains(fr.Func, "PrivateProject") || strings.Contains(fr.File, "ClientName") {
			t.Fatalf("frame %+v", fr)
		}
	}
}

func testHasher() redact.Hasher { return redact.NewHasher(strings.Repeat("5a", 16)) }

// ---------- One strict version ----------

// A version with any suffix (build metadata, a revision, text) shows
// as unknown in the report, MCP, last-error.json and error reports; the
// report never carries versionString's checkout revision.
func TestCanonicalVersion(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	srvURL, bodies, mu := telemetryServer(t)
	setEndpoint(t, srvURL)
	bb(t, "telemetry", "on")
	for _, c := range []struct{ v, want string }{
		{"0.8.0-dev", "0.8.0-dev"}, {"0.8.1", "0.8.1"}, {"0.8.1-rc.2", "0.8.1-rc.2"}, {"0.8.1-next", "0.8.1-next"},
		{"0.8.0-ClientName", "unknown"}, {"0.8.0+dirty", "unknown"}, {"0.8.0-dev (abc1234, modified)", "unknown"},
		{"0.8.0-rc1-ClientName", "unknown"}, {"v0.8.0", "unknown"},
	} {
		old := version
		version = c.v
		os.Remove(lastErrorPath())
		mu.Lock()
		*bodies = nil
		mu.Unlock()
		bb(t, "scan", "--config", filepath.Join(f.Home, "nope.yaml"))
		flushBackground(3 * time.Second)
		_, js, _ := bb(t, "report", "--json")
		cs := mcpClient(t, fakeDeps(t, t.TempDir()))
		res, _ := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{}})
		sc, _ := json.Marshal(res.StructuredContent)
		version = old
		var rep struct {
			Version   string `json:"version"`
			LastError struct {
				Version string `json:"version"`
			} `json:"last_error"`
		}
		json.Unmarshal([]byte(js), &rep)
		var mrep struct {
			Report struct {
				Version string `json:"version"`
			} `json:"report"`
		}
		json.Unmarshal(sc, &mrep)
		raw, _ := os.ReadFile(lastErrorPath())
		mu.Lock()
		sent := strings.Join(*bodies, "\n")
		mu.Unlock()
		if rep.Version != c.want || rep.LastError.Version != c.want || mrep.Report.Version != c.want ||
			!strings.Contains(string(raw), `"version": "`+c.want+`"`) || !strings.Contains(sent, `"version":"`+c.want+`"`) {
			t.Errorf("%q: report %q last_error %q mcp %q\nfile %s\nsent %s", c.v, rep.Version, rep.LastError.Version, mrep.Report.Version, raw, sent)
		}
		if strings.Contains(js+string(sc), "modified") || strings.Contains(js, "ClientName") {
			t.Errorf("%q: suffix leaked: %s", c.v, js)
		}
	}
}

// ---------- Report scans run no repository-configured helper ----------
func TestJSONConfigFailureKind(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	srvURL, bodies, mu := telemetryServer(t)
	setEndpoint(t, srvURL)
	bb(t, "telemetry", "on")
	bad := filepath.Join(f.Home, "broken.yaml")
	os.WriteFile(bad, []byte("categories: [\n"), 0o600)
	for _, lang := range []string{"en", "es"} {
		t.Setenv("BUSBOY_LANG", lang)
		for _, cmd := range [][]string{{"now"}, {"review"}, {"rm", "1", "--review", "abc123"}} {
			for _, js := range []bool{false, true} {
				args := append(append([]string{}, cmd...), "--config", bad)
				if js {
					args = append(args, "--json")
				}
				os.Remove(lastErrorPath())
				mu.Lock()
				*bodies = nil
				mu.Unlock()
				code, out, _ := bb(t, args...)
				flushBackground(3 * time.Second)
				le := readLastError()
				if code != 2 || le == nil || le.Kind != kindConfig {
					t.Errorf("%s %v: code %d record %+v", lang, args, code, le)
					continue
				}
				if js && !strings.Contains(out, `"ok": false`) {
					t.Errorf("%s %v: not JSON: %s", lang, args, out)
				}
				mu.Lock()
				sent := strings.Join(*bodies, "\n")
				mu.Unlock()
				if !strings.Contains(sent, `"kind":"config"`) || !strings.Contains(sent, `"command":"`+cmd[0]+`"`) {
					t.Errorf("%s %v: not sent: %q", lang, args, sent)
				}
			}
		}
	}
}

// ---------- One recording boundary per panic ----------

// A NaN panic through two boundaries is recorded once and raised as
// NaN; two separate equal panics are both recorded.
func TestPanicRecordingBoundary(t *testing.T) {
	optOutFixture(t)
	withRecordErrors(t)
	interactive(t, "")
	old := openURL
	t.Cleanup(func() { openURL = old })
	runInApp := func(v any) any {
		openURL = func(string) error { panic(v) }
		done := make(chan any, 1)
		go func() {
			defer func() { done <- recover() }()
			defer recordGoroutinePanic() // the app's command goroutine
			var out, errb ttyBuf
			run([]string{"report", "--yes"}, &out, &errb) // run's own boundary
		}()
		return <-done
	}
	before := failureRecords.Load()
	p := runInApp(math.NaN())
	if f, ok := p.(float64); !ok || !math.IsNaN(f) {
		t.Fatalf("raised %#v, want NaN", p)
	}
	if n := failureRecords.Load() - before; n != 1 {
		t.Fatalf("NaN recorded %d times", n)
	}
	before = failureRecords.Load()
	runInApp("same")
	runInApp("same")
	if n := failureRecords.Load() - before; n != 2 {
		t.Fatalf("two equal panics recorded %d times", n)
	}
	// the marked value prints as the original
	if (&recordedPanic{v: "boom"}).Error() != "boom" || unwrapPanic(&recordedPanic{v: 3}) != 3 || unwrapPanic("x") != "x" {
		t.Fatal("wrapper")
	}
}

// ---------- Error reports past the exit grace ----------

// The detached sender checks everything again and sends only a valid
// payload of this build.
func TestDetachedSenderRechecks(t *testing.T) {
	f := optOutFixture(t)
	srvURL, bodies, mu := telemetryServer(t)
	setEndpoint(t, srvURL)
	bb(t, "telemetry", "on")
	id := supportSettings().InstallID
	good := errorReport{Schema: errorReportSchema, InstallID: id, Version: canonicalVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Command: "scan", Kind: kindConfig, ExitCode: 2}
	send := func(v any) int {
		mu.Lock()
		*bodies = nil
		mu.Unlock()
		var b []byte
		if s, ok := v.(string); ok {
			b = []byte(s)
		} else {
			b, _ = json.Marshal(v)
		}
		runSendReport(bytes.NewReader(b))
		mu.Lock()
		defer mu.Unlock()
		return len(*bodies)
	}
	if send(good) != 1 {
		t.Fatal("a valid payload wasn't sent")
	}
	for name, bad := range map[string]any{
		"other id":    func() errorReport { r := good; r.InstallID = strings.Repeat("0", 32); return r }(),
		"version":     func() errorReport { r := good; r.Version = "0.8.0-ClientName"; return r }(),
		"usage kind":  func() errorReport { r := good; r.Kind = kindUsage; return r }(),
		"odd kind":    func() errorReport { r := good; r.Kind = "ClientName"; return r }(),
		"command":     func() errorReport { r := good; r.Command = "ClientName"; return r }(),
		"extra field": `{"schema":"busboy.error.v1","install_id":"` + id + `","version":"` + canonicalVersion() + `","os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `","command":"scan","kind":"config","exit_code":2,"path":"/Users/x"}`,
		"garbage":     "not json",
	} {
		if send(bad) != 0 {
			t.Errorf("%s: sent", name)
		}
	}
	t.Setenv("DO_NOT_TRACK", "1")
	if send(good) != 0 {
		t.Error("sent with DO_NOT_TRACK")
	}
	t.Setenv("DO_NOT_TRACK", "")
	bb(t, "telemetry", "off")
	if send(good) != 0 {
		t.Error("sent after telemetry off")
	}
	_ = f
}

func TestErrorReportSurvivesExit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds busboy")
	}
	f := optOutFixture(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(1500 * time.Millisecond) // answers after busboy exited
	}))
	defer srv.Close()
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"error_reports":true,"install_id":"0123456789abcdef0123456789abcdef"}`), 0o600)
	bad := filepath.Join(f.Home, "broken.yaml")
	os.WriteFile(bad, []byte("categories: [\n"), 0o600)
	for _, c := range []struct {
		name string
		x    []string
	}{
		{"slow answer (detached sender)", []string{"-X main.telemetryEndpoint=" + srv.URL}},
	} {
		atomic.StoreInt32(&hits, 0)
		bin := buildBusboyWith(t, c.x...)
		start := time.Now()
		cmd := exec.Command(bin, "scan", "--config", bad)
		cmd.Env = append(updateCheckEnv(f.Home), "BUSBOY_NO_UPDATE_CHECK=1")
		out, _ := cmd.CombinedOutput()
		d := time.Since(start)
		if d > 650*time.Millisecond {
			t.Errorf("%s: exit took %v: %s", c.name, d, out)
		}
		deadline := time.Now().Add(5 * time.Second)
		for atomic.LoadInt32(&hits) == 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(2500 * time.Millisecond) // a duplicate would arrive by now
		if n := atomic.LoadInt32(&hits); n != 1 {
			t.Errorf("%s: %d reports received, want 1", c.name, n)
		}
	}
}

// ---------- Update-fetch tokens expire and own their result ----------

// An expired token is refused; a late answer never overwrites a newer
// claim; in the other order the newer claim's fetch writes normally.
func TestUpdateTokenExpiryAndOwnership(t *testing.T) {
	optOutFixture(t)
	hits := slowRelease(t, 0)
	now := time.Now()
	// expired
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour), ClaimedAt: now.Add(-updateClaimFor - time.Minute), ClaimToken: "old-token"})
	if _, ok := takeFetchClaim("old-token", now); ok {
		t.Fatal("an expired token was accepted")
	}
	updateFetchMain([]string{updateFetchArg, "old-token"})
	if atomic.LoadInt32(hits) != 0 {
		t.Fatal("an expired token asked GitHub")
	}
	// order 1: A takes its claim, A's claim expires, B claims, A answers late
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour), ClaimedAt: now.Add(-time.Minute), ClaimToken: "token-a"})
	a, ok := takeFetchClaim("token-a", now)
	if !ok || a != "token-a" {
		t.Fatal("A's fresh token refused")
	}
	c := readUpdateCache()
	c.ClaimedAt, c.ClaimToken, c.ClaimUsed = now, "token-b", false // B's claim, after A's expired
	writeUpdateCache(c)
	saveFetchResult(a, "7.7.7", nil, now)
	if c := readUpdateCache(); c.ClaimToken != "token-b" || c.Latest == "7.7.7" || !c.ClaimedAt.Equal(now) {
		t.Fatalf("A's late answer overwrote B's claim: %+v", c)
	}
	b, ok := takeFetchClaim("token-b", now)
	if !ok {
		t.Fatal("B's token refused")
	}
	saveFetchResult(b, "8.8.8", nil, now)
	if c := readUpdateCache(); c.ClaimToken != "" || c.Latest != "8.8.8" || !c.CheckedAt.Equal(now) {
		t.Fatalf("B's answer: %+v", c)
	}
	// order 2: A answers first, then B finds a fresh cache and claims nothing
	writeUpdateCache(updateCache{CheckedAt: now.Add(-48 * time.Hour), ClaimedAt: now, ClaimToken: "token-a2"})
	a, _ = takeFetchClaim("token-a2", now)
	saveFetchResult(a, "9.9.1", nil, now)
	if c := readUpdateCache(); c.Latest != "9.9.1" || c.ClaimToken != "" {
		t.Fatalf("A's answer: %+v", c)
	}
	if u := startUpdateCheck(now); u == nil || readUpdateCache().ClaimToken != "" {
		t.Fatalf("B claimed over a fresh answer: %+v", readUpdateCache())
	}
}

// ---------- Report flags ----------

// A bad report flag value is never echoed, while the bad flag
// or word is named; flag names stop at "--"; report keeps only each
// code's own numeric arguments.
func TestReportFlagsAndArgs(t *testing.T) {
	optOutFixture(t)
	for _, args := range [][]string{{"report", "--json=ClientName"}, {"report", "--print=" + privateURL}} {
		code, out, errb := bb(t, args...)
		if code != 2 || strings.Contains(out+errb, "ClientName") || strings.Contains(out+errb, "gitlab") || !strings.Contains(errb, "usage: busboy report") || !strings.Contains(errb, "invalid value for -") {
			t.Errorf("%v: code %d\nstdout %s\nstderr %s", args, code, out, errb)
		}
	}
	for _, args := range [][]string{{"report", "--ClientName"}, {"report", "ClientName"}} {
		code, out, errb := bb(t, args...)
		if code != 2 || out != "" || !strings.Contains(errb, "ClientName") || !strings.Contains(errb, "usage: busboy report") {
			t.Errorf("%v: code %d\nstdout %s\nstderr %s", args, code, out, errb)
		}
	}
	flags, unknown, pos := flagNames([]string{"rm", "--json", "x", "--", "--yes", "--ClientName", "y"})
	if strings.Join(flags, " ") != "--json" || unknown != 0 || pos != 4 {
		t.Fatalf("flagNames: %v %d %d", flags, unknown, pos)
	}
	rep := &scan.Report{StartedAt: time.Now(), Items: []core.Item{{Path: "/x", Kind: "worktree", Verdict: core.Keep, Reasons: []core.Reason{
		{Code: core.DirtyTracked, Severity: core.Block, Args: map[string]string{"count": "3", "days": "9", "branch": "7"}},
		{Code: core.RecentActivity, Severity: core.Block, Args: map[string]string{"days": "2", "count": "5"}},
		{Code: core.NoUpstream, Severity: core.Block, Args: map[string]string{"branch": "12"}},
		{Code: core.CategoryMatch, Severity: core.Info, Args: map[string]string{"category": "42"}},
	}}}}
	s := summarizeScan(rep, testHasher(), false)
	got := fmt.Sprint(s.Items[0].Reasons[0].Args, s.Items[0].Reasons[1].Args, s.Items[0].Reasons[2].Args, s.Items[0].Reasons[3].Args)
	if got != "map[count:3] map[days:2] map[] map[]" {
		t.Fatalf("args: %s", got)
	}
}

// ---------- The saved attachment ----------

// A symlinked reports folder is refused (nothing written through
// it); a link planted at the file name is never followed; files are 0600.
func TestReportAttachmentNoFollow(t *testing.T) {
	f := optOutFixture(t)
	elsewhere := filepath.Join(f.Root, "elsewhere")
	os.MkdirAll(elsewhere, 0o755)
	reports := filepath.Join(f.Home, ".busboy", "reports")
	os.MkdirAll(filepath.Dir(reports), 0o700)
	os.Symlink(elsewhere, reports)
	now := time.Now()
	if _, err := saveReportFile(reports, now, []byte("x")); err == nil {
		t.Fatal("wrote through a symlinked reports folder")
	}
	if m, _ := filepath.Glob(filepath.Join(elsewhere, "*")); len(m) != 0 {
		t.Fatalf("files written through the link: %v", m)
	}
	// through bb report: refused with a fixed kind
	useFakeScan(t, f, 120)
	interactive(t, "")
	old := openURL
	var opened []string
	openURL = func(u string) error { opened = append(opened, u); return nil }
	t.Cleanup(func() { openURL = old })
	_, _, errb := ttyRun("report", "--yes", "--scan")
	if !strings.Contains(errb, "unsafe_folder") {
		t.Fatalf("no refusal: %s", errb)
	}
	os.Remove(reports)
	// a link at the file name: the next name is used, the target untouched
	target := filepath.Join(elsewhere, "target")
	os.WriteFile(target, []byte("keep"), 0o644)
	os.MkdirAll(reports, 0o700)
	os.Symlink(target, filepath.Join(reports, "report-"+now.Format("20060102-150405")+".txt"))
	p, err := saveReportFile(reports, now, []byte("report"))
	if err != nil || !strings.HasSuffix(p, "-2.txt") {
		t.Fatalf("saved %q %v", p, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatal("wrote through a planted link")
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// a group/world-readable folder is tightened
	os.Chmod(reports, 0o755)
	saveReportFile(reports, now, []byte("x"))
	if fi, _ := os.Stat(reports); fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", fi.Mode())
	}
}

// ---------- Linux opener ----------

// The detached opener returns at once; when the opener isn't waited
// for, the link is printed too.
func TestOpenerDoesNotWait(t *testing.T) {
	optOutFixture(t)
	start := time.Now()
	if err := startDetached("sleep", "3"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("waited %v", d)
	}
	interactive(t, "")
	oldOpen, oldPrint := openURL, openPrintsLink
	openURL, openPrintsLink = func(string) error { return nil }, true
	t.Cleanup(func() { openURL, openPrintsLink = oldOpen, oldPrint })
	_, out, _ := ttyRun("report", "--yes")
	if !strings.Contains(out, issueNewURL+"?title=") {
		t.Fatalf("link not printed:\n%s", out)
	}
}

// ---------- Update notice ----------

// The update notice prints only once it is saved as shown.
func TestNoticeOnlyWhenSaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := optOutFixture(t)
	releaseServer(t, "v9.9.9")
	now := time.Now()
	writeUpdateCache(updateCache{CheckedAt: now, Latest: "9.9.9"})
	withUpdateLock(func() {}) // the lock file exists
	dir := filepath.Join(f.Home, ".busboy")
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	var e bytes.Buffer
	(&updateRun{}).notify(&e, now)
	if e.Len() != 0 {
		t.Fatalf("printed without saving: %q", e.String())
	}
	os.Chmod(dir, 0o700)
	(&updateRun{}).notify(&e, now)
	if !strings.Contains(e.String(), "9.9.9") {
		t.Fatal("no notice once it can be saved")
	}
}

// A bad worktree_recent_days shows in the report as a fixed code,
// never the value.
func TestRecentDaysWarningCode(t *testing.T) {
	f := optOutFixture(t)
	os.MkdirAll(filepath.Join(f.Home, ".busboy"), 0o700)
	os.WriteFile(filepath.Join(f.Home, ".busboy", "settings.json"), []byte(`{"worktree_recent_days":"ClientName"}`), 0o600)
	_, js, _ := bb(t, "report", "--json")
	_, out, _ := bb(t, "report", "--print")
	if !strings.Contains(js, `"settings_warnings": [
    "worktree_recent_days_invalid"
  ]`) || !strings.Contains(out, "worktree_recent_days_invalid") || strings.Contains(js+out, "ClientName") {
		t.Fatalf("json:\n%s\ntext:\n%s", js, out)
	}
}
