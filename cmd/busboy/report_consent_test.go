package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// countingGH counts GitHub lookups.
type countingGH struct{ n int32 }

func (g *countingGH) PRsForBranch(context.Context, string, core.Repo, string) ([]core.PR, error) {
	atomic.AddInt32(&g.n, 1)
	return nil, nil
}
func (g *countingGH) PRsForCommit(context.Context, string, core.Repo, string) ([]core.PR, error) {
	atomic.AddInt32(&g.n, 1)
	return nil, nil
}
func (g *countingGH) OpenPRs(context.Context, string, core.Repo) ([]core.PR, error) {
	atomic.AddInt32(&g.n, 1)
	return nil, nil
}
func (g *countingGH) Hosts(context.Context) (core.Hosts, error) {
	atomic.AddInt32(&g.n, 1)
	return core.Hosts{}, nil
}
func (g *countingGH) Repo(context.Context, core.Repo) (core.RepoInfo, error) {
	atomic.AddInt32(&g.n, 1)
	return core.RepoInfo{}, nil
}

// report --scan never asks GitHub.
func TestReportScanOffline(t *testing.T) {
	optOutFixture(t)
	g := &countingGH{}
	old := ghFor
	ghFor = func(core.Runner) core.GH { return g }
	t.Cleanup(func() { ghFor = old })
	if _, err := reportScan(os.Stderr); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&g.n); n != 0 {
		t.Fatalf("report scan asked GitHub %d times", n)
	}
}

// JSON mode as the parser sees it, including "report -- --json".
func TestSupportJSON(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"report", "--", "--json"}, false}, // "--" ends the flags: --json is an argument
		{[]string{"history", "--json"}, true},
		{[]string{"history", "--json=1"}, true},
		{[]string{"report", "--print"}, false},
		{[]string{"history", "--json=false"}, false},
	} {
		if got := supportJSON(c.args); got != c.want {
			t.Errorf("supportJSON(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

// The question is never asked before cleanup commands, and only one
// of several concurrent first runs may ask.
func TestConsentGuards(t *testing.T) {
	f := optOutFixture(t)
	setEndpoint(t, "http://127.0.0.1:1/never-called")
	q := "Share anonymous error reports to help fix busboy? y/N"
	interactive(t, "\n")
	for _, cmd := range []string{"quick", "clean", "rm", "undo", "restore", "empty", "done"} {
		os.Remove(filepath.Join(f.Home, ".busboy", "error-reports-asked"))
		if _, out, errb := ttyRun(cmd, "--help"); strings.Contains(out+errb, q) {
			t.Errorf("asked before %s", cmd)
		}
		if supportSettings().ErrorReports != nil {
			t.Errorf("%s saved an answer", cmd)
		}
	}
	var yes int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if claimAsk() {
				atomic.AddInt32(&yes, 1)
			}
		}()
	}
	wg.Wait()
	if yes != 1 {
		t.Fatalf("%d concurrent runs claimed the question", yes)
	}
}

// A panic in a background goroutine is recorded, then raised again.
func TestGoroutinePanicRecorded(t *testing.T) {
	f := optOutFixture(t)
	withRecordErrors(t)
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		defer recordGoroutinePanic()
		panic("boom in worker")
	}()
	if p := <-done; p != "boom in worker" {
		t.Fatalf("panic not raised again: %v", p)
	}
	b, err := os.ReadFile(filepath.Join(f.Home, ".busboy", "last-error.json"))
	// recorded with its stack (function names, file base names), never the panic's text
	if err != nil || !strings.Contains(string(b), "\"kind\": \"panic\"") || strings.Contains(string(b), "boom in worker") ||
		!strings.Contains(string(b), "TestGoroutinePanicRecorded") || !strings.Contains(string(b), `"file": "report_consent_test.go"`) ||
		strings.Contains(string(b), "/cmd/busboy/report_consent_test.go") {
		t.Fatalf("panic not recorded as expected: %v %s", err, b)
	}
	// the core hook re-raises too
	func() {
		defer func() {
			if recover() == nil {
				t.Error("core.RecordPanic swallowed nothing but did not re-raise")
			}
		}()
		defer core.RecordPanic()
		panic("again")
	}()
}

var _ = time.Second
