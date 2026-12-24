package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/docker"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func fakeDocker(state string) docker.Report {
	r := docker.Report{Schema: docker.Schema, State: state, Types: []docker.Type{}, Images: []docker.Image{}, Containers: []docker.Container{},
		Volumes: []docker.Volume{}, Suggestions: []docker.Suggestion{}, ReadOnly: docker.ReadOnlyNote, OK: true}
	switch state {
	case docker.StateNotInstalled:
		r.Note = "Docker isn't installed (no docker command found), so there's nothing to report."
	case docker.StateNotRunning:
		r.Note = "Docker is installed but not running, so there's nothing to report."
	case docker.StateOK:
		r.ServerVersion, r.OS, r.DataRoot = "27.3.1", "Docker Desktop", "/var/lib/docker"
		r.Types = []docker.Type{{Type: "Images", Total: 5, Active: 2, Size: 2_500_000_000, Reclaimable: 1_500_000_000},
			{Type: "Build Cache", Total: 12, Size: 800_000_000, Reclaimable: 800_000_000}}
		r.TotalBytes, r.ReclaimableBytes = 3_300_000_000, 2_300_000_000
		r.Images = []docker.Image{{Repository: "node", Tag: "20", ID: "def", Size: 1_100_000_000}}
		r.Suggestions = docker.Suggest(r)
	}
	return r
}

// Every cmd test uses a fixed, empty process table and a fake Docker, so no
// result depends on what happens to be running on the machine (the root cause
// of the TestIDsStable flake) and no test waits on a real daemon.
func TestMain(m *testing.M) {
	procLister = func(core.Runner) core.ProcLister { return core.FakeProcs{} }
	dockerProbe = func(context.Context, bool, time.Duration) docker.Report { return fakeDocker(docker.StateNotInstalled) }
	// 0.8.0 support hooks: no test reaches the network or writes to the real
	// HOME. Tests that cover them turn them back on against a fixture HOME
	// and an httptest server.
	os.Setenv("R4_REAL_HOME", os.Getenv("HOME"))
	updateURL, telemetryEndpoint, recordErrors = "", "", false
	spawnUpdateFetch = func(token string) error {
		background.Add(1)
		go func() { defer background.Done(); runUpdateFetch(token) }()
		return nil
	} // in-process: never re-run the test binary
	spawnErrorSender = func(body []byte) error {
		background.Add(1)
		go func() { defer background.Done(); runSendReport(bytes.NewReader(body)) }()
		return nil
	}
	openURL = func(string) error { panic("a test tried to open a browser") }
	// No test lists the real /private/tmp or /private/var/folders: an empty
	// stand-in, replaced per test by fixtures (testfix.New).
	sys, err := os.MkdirTemp("", "bb-sys-")
	if err != nil {
		panic(err)
	}
	core.SystemRoot = sys
	// launchd is never asked for real: nothing is loaded, nothing changes.
	launchctl = func(...string) error { return nil }
	launchctlPrint = func(string) (string, error) { return "Could not find service", fmt.Errorf("exit status 113") }
	code := m.Run()
	os.RemoveAll(sys)
	cleanupProcBin()
	os.Exit(code)
}

// background counts the in-process senders tests use instead of a detached
// copy of busboy, so a test can wait for them (busboy itself never waits).
// Not a sync.WaitGroup: a flush that gave up must not leave a Wait behind.
var background bgWork

type bgWork struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n drops to 0
}

func (b *bgWork) Add(d int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 && d > 0 {
		b.idle = make(chan struct{})
	}
	b.n += d
	if b.n <= 0 {
		b.n = 0
		if b.idle != nil {
			close(b.idle)
			b.idle = nil
		}
	}
}

func (b *bgWork) Done() { b.Add(-1) }

// flushBackground waits up to d for the in-process senders.
func flushBackground(d time.Duration) {
	background.mu.Lock()
	idle := background.idle
	background.mu.Unlock()
	if idle == nil {
		return
	}
	select {
	case <-idle:
	case <-time.After(d):
	}
}

type countingProcs struct {
	n     *int32
	procs func(n int32) []core.Proc
}

func (c countingProcs) List(context.Context) ([]core.Proc, error) {
	n := atomic.AddInt32(c.n, 1)
	return c.procs(n), nil
}

// Review goes through procLister, so pinning it makes ids stable;
// with the real table, a node process starting or stopping between two
// reviews flips the npm cache between removable and keep, which reorders
// the list and changed ids by position. That was the flake.
func TestReviewDependsOnlyOnPinnedProcesses(t *testing.T) {
	cacheFixture(t)
	var calls int32
	old := procLister
	t.Cleanup(func() { procLister = old })
	procLister = func(core.Runner) core.ProcLister {
		return countingProcs{&calls, func(int32) []core.Proc { return nil }}
	}
	a, b := review(t), review(t)
	if calls < 2 {
		t.Fatalf("review didn't use procLister (%d calls)", calls)
	}
	for i := range a.Items {
		if a.Items[i].ID != b.Items[i].ID {
			t.Fatal("ids changed with a pinned process table")
		}
	}
	// The mechanism: node running in one scan and not the next flips the npm tier.
	procLister = func(core.Runner) core.ProcLister {
		return countingProcs{&calls, func(n int32) []core.Proc {
			if n%2 == 0 {
				return []core.Proc{{PID: 4242, Cmd: "node", Cwd: "/"}}
			}
			return nil
		}}
	}
	calls = 0
	_, _, t1 := review(t).bySuffix(t, ".npm/_cacache")
	_, _, t2 := review(t).bySuffix(t, ".npm/_cacache")
	if t1 == t2 {
		t.Fatalf("expected the npm tier to follow the process table, got %s and %s", t1, t2)
	}
}

func TestTypedConfirmation(t *testing.T) {
	old := stdin
	t.Cleanup(func() { stdin = old })
	var out strings.Builder
	for in, want := range map[string]bool{"remove 2 items\n": true, "  Remove  2  ITEMS \n": true, "y\n": false, "yes\n": false, "remove 3 items\n": false, "": false} {
		stdin = strings.NewReader(in)
		if got := typedConfirm(&out, 2, "1 MB"); got != want {
			t.Fatalf("%q: got %v", in, got)
		}
	}
	stdin = strings.NewReader("remove 1 item\n")
	if !typedConfirm(&out, 1, "1 MB") {
		t.Fatal("remove 1 item should work")
	}
	if !strings.Contains(out.String(), "Type \"remove 2 items\" to confirm") {
		t.Fatalf("prompt: %s", out.String())
	}
}

// holdingFixture makes an expired batch (20 days old) and a fresh one.
func holdingFixture(t *testing.T) (*testfix.Fix, string, string) {
	f := cacheFixture(t)
	same := func(_ context.Context, it core.Item) (core.Item, error) { return it, nil }
	mk := func(rel string, n int, now time.Time) string {
		p := filepath.Join(f.Home, rel)
		f.Write(p, "blob", strings.Repeat("z", n))
		it := core.Item{ID: p, Path: p, Kind: "category", Verdict: core.Removable, SizeBytes: int64(n), Fingerprint: core.Fingerprint{SizeBytes: int64(n)}}
		res, err := clean.Execute(context.Background(), clean.Plan{Items: []core.Item{it}}, clean.Options{Reevaluate: same, Now: now})
		if err != nil || res.Batch == nil {
			t.Fatalf("setup move: %v", err)
		}
		return res.Batch.ID
	}
	oldID := mk("old-stuff", 5000, time.Now().Add(-20*24*time.Hour))
	newID := mk("new-stuff", 3000, time.Now())
	return f, oldID, newID
}

func TestHoldingExpiryStatusNowEmpty(t *testing.T) {
	_, oldID, newID := holdingFixture(t)
	code, out, _ := bb(t, "status", "--json")
	var st struct {
		HoldingDays int `json:"holding_days"`
		Expired     struct {
			Batches int      `json:"batches"`
			Bytes   int64    `json:"bytes"`
			IDs     []string `json:"ids"`
		} `json:"expired"`
		Auto bool `json:"auto_empty_expired"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.HoldingDays != 14 || st.Expired.Batches != 1 || st.Expired.Bytes != 5000 || st.Expired.IDs[0] != oldID || st.Auto {
		t.Fatalf("status json: %d %s", code, out)
	}
	_, out, _ = bb(t, "status")
	if !strings.Contains(out, "Expired: 5.0 KB in 1 batch (older than 14 days)") || !strings.Contains(out, "empty --expired") || !strings.Contains(out, "expires in 14d") || !strings.Contains(out, "Nothing is deleted automatically") {
		t.Fatalf("status:\n%s", out)
	}
	_, out, _ = bb(t, "now", "--json")
	var now struct {
		Holding map[string]any `json:"holding"`
		Next    string         `json:"next"`
	}
	json.Unmarshal([]byte(out), &now)
	if now.Holding["expired_bytes"] != float64(5000) || now.Holding["empty_expired_frees_bytes"] != float64(5000) {
		t.Fatalf("now json holding: %v", now.Holding)
	}
	// No terminal and no --yes: refuses, deletes nothing.
	if code, _, errb := bb(t, "empty", "--expired"); code != 2 || !strings.Contains(errb, "pass --yes") {
		t.Fatalf("empty --expired without --yes: %d %s", code, errb)
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatal("nothing should be deleted")
	}
	code, out, _ = bb(t, "empty", "--expired", "--yes", "--json")
	var em struct {
		Deleted []string `json:"deleted"`
		Bytes   int64    `json:"bytes"`
		Expired bool     `json:"expired_only"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &em) != nil || len(em.Deleted) != 1 || em.Deleted[0] != oldID || em.Bytes <= 0 || !em.Expired {
		t.Fatalf("empty --expired: %d %s", code, out)
	}
	bs, _ := clean.Batches()
	if len(bs) != 1 || bs[0].ID != newID {
		t.Fatalf("fresh batch must stay: %+v", bs)
	}
	log, _ := os.ReadFile(clean.LogPath())
	if !strings.Contains(string(log), `"action":"empty_item"`) {
		t.Fatal("stats event log not updated")
	}
	if code, out, _ := bb(t, "empty", "--expired", "--yes"); code != 0 || !strings.Contains(out, "Nothing has expired") {
		t.Fatalf("second run: %d %s", code, out)
	}
}

// auto_empty_expired is a reminder only: quick never deletes,
// it says what expired and how to delete it.
func TestAutoEmptyIsOptIn(t *testing.T) {
	f, _, _ := holdingFixture(t)
	_, out, _ := bb(t, "quick")
	if bs, _ := clean.Batches(); len(bs) != 2 || strings.Contains(out, "expired (") {
		t.Fatal("the reminder is off by default and nothing is deleted")
	}
	os.WriteFile(filepath.Join(f.Home, ".busboy", "settings.json"), []byte(`{"auto_empty_expired": true}`), 0o600)
	_, out, _ = bb(t, "quick")
	if !strings.Contains(out, "1 batch expired (5.0 KB). Run busboy empty --expired to delete them.") {
		t.Fatalf("quick:\n%s", out)
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatalf("auto-empty deleted: %+v", bs)
	}
	code, out, _ := bb(t, "quick", "--json", "--dry-run")
	var q struct {
		Reminder *struct {
			Count int   `json:"count"`
			Bytes int64 `json:"bytes"`
		} `json:"expired_reminder"`
	}
	if json.Unmarshal([]byte(out), &q) != nil || q.Reminder == nil || q.Reminder.Count != 1 || q.Reminder.Bytes != 5000 || strings.Contains(out, "auto_emptied") {
		t.Fatalf("quick --json: %d %s", code, out)
	}
}

func TestHistory(t *testing.T) {
	holdingFixture(t)
	code, out, _ := bb(t, "history", "--json")
	var h struct {
		Count  int `json:"count"`
		Events []struct {
			Verb string `json:"verb"`
			Path string `json:"path"`
		} `json:"events"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &h) != nil || h.Count != 2 || h.Events[0].Verb != "moved" || !strings.HasSuffix(h.Events[0].Path, "new-stuff") {
		t.Fatalf("history: %d %s", code, out)
	}
	bb(t, "undo")
	_, out, _ = bb(t, "history")
	if !strings.Contains(out, "restored") || !strings.Contains(out, "newest first") {
		t.Fatalf("history:\n%s", out)
	}
}

func TestDocker(t *testing.T) {
	testfix.New(t)
	t.Setenv("NO_COLOR", "1")
	old := dockerProbe
	t.Cleanup(func() { dockerProbe = old })
	dockerProbe = func(context.Context, bool, time.Duration) docker.Report { return fakeDocker(docker.StateOK) }
	code, out, _ := bb(t, "docker")
	for _, want := range []string{"Docker 27.3.1", "Reclaimable", "2.3 GB", "docker builder prune", "docker image prune -a", "busboy never runs these", "never runs prune or rm"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("docker lacks %q:\n%s", want, out)
		}
	}
	code, out, _ = bb(t, "docker", "--json")
	if code != 0 || !strings.Contains(out, `"schema": "busboy.docker.v1"`) || !strings.Contains(out, `"reclaimable_bytes": 2300000000`) {
		t.Fatalf("docker json: %s", out)
	}
	dockerProbe = func(context.Context, bool, time.Duration) docker.Report { return fakeDocker(docker.StateNotRunning) }
	if code, out, _ := bb(t, "docker"); code != 0 || !strings.Contains(out, "not running") {
		t.Fatalf("not running: %d %s", code, out)
	}
	_, out, _ = bb(t, "now")
	if !strings.Contains(out, "Docker") || !strings.Contains(out, "not running") {
		t.Fatalf("now docker row:\n%s", out)
	}
}

func aged(t *testing.T, f *testfix.Fix, rel string, days int) string {
	p := filepath.Join(f.Home, rel)
	f.Write(filepath.Dir(p), filepath.Base(p), strings.Repeat("a", 20000))
	when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	for d := p; d != f.Home; d = filepath.Dir(d) {
		os.Chtimes(d, when, when)
	}
	return p
}

func TestAILeftovers(t *testing.T) {
	f := cacheFixture(t)
	aged(t, f, ".claude/cache/old-cache/blob", 10)
	aged(t, f, ".claude/projects/-Users-x-app/session.jsonl", 40)
	aged(t, f, ".codex/cache/blob", 10)
	aged(t, f, ".codex/cache/auth.json", 10)
	aged(t, f, ".claude/cache/fresh/blob", 1)
	code, out, _ := bb(t, "now", "--json")
	var now struct {
		AI []aiRow `json:"ai_leftovers"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &now) != nil {
		t.Fatalf("now: %s", out)
	}
	got := map[string]aiRow{}
	for _, r := range now.AI {
		got[r.Category] = r
	}
	if r := got["ai.claude_code_cache"]; r.Items != 1 || r.Tier != "safe to clear" {
		t.Fatalf("claude cache: %+v (fresh entries must not count)", now.AI)
	}
	if r := got["ai.claude_code_transcripts"]; r.Items != 1 || r.Tier != "review" {
		t.Fatalf("transcripts: %+v", now.AI)
	}
	if r := got["ai.codex_cache"]; r.Items != 1 {
		t.Fatalf("codex cache must list blob but never auth.json: %+v", now.AI)
	}
	rv := review(t)
	for _, it := range rv.Items {
		if strings.HasSuffix(it.Path, "auth.json") {
			t.Fatal("auth.json must never be listed")
		}
	}
	_, out, _ = bb(t, "quick", "--dry-run")
	if !strings.Contains(out, ".claude/cache/old-cache") || strings.Contains(out, ".claude/projects") {
		t.Fatalf("quick plan must take the cache and never transcripts:\n%s", out)
	}
	_, out, _ = bb(t, "now")
	if !strings.Contains(out, "AI tool leftovers") || !strings.Contains(out, "Claude Code transcripts") {
		t.Fatalf("now:\n%s", out)
	}
}

func TestPathsCommand(t *testing.T) {
	testfix.New(t)
	code, out, _ := bb(t, "paths", "--markdown")
	if code != 0 || out != config.PathsMarkdown(config.Default()) {
		t.Fatal("paths --markdown must match docs generation")
	}
	code, out, _ = bb(t, "paths", "--json")
	if code != 0 || !strings.Contains(out, `"id": "ai.openclaw_leftovers"`) || !strings.Contains(out, `"enabled": false`) {
		t.Fatalf("paths json: %s", out[:min(400, len(out))])
	}
}

func TestHelpVersionPicker(t *testing.T) {
	_, out, _ := bb(t, "help")
	for _, c := range []string{"docker", "history", "paths"} {
		if strings.Count(out, "  "+c+" ") != 1 {
			t.Fatalf("help must list %s once:\n%s", c, out)
		}
	}
	if n := strings.Count(out, "\n"); n > 60 {
		t.Fatalf("help is %d lines; keep it short", n)
	}
}
