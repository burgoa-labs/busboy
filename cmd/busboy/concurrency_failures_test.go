package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/render"
	"github.com/burgoa-labs/busboy/internal/stats"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// 0.7.5 tests: each one is a bug the stress harness (scripts/stress.sh) found.

// Protects running at once keep every pin. The read-modify-write of
// protected.json had no lock and a shared .tmp name, so concurrent protects dropped pins.
func TestProtectConcurrent(t *testing.T) {
	f := testfix.New(t)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		p := filepath.Join(f.Home, "code", fmt.Sprintf("pin%02d", i))
		os.MkdirAll(p, 0o755)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := guard.PinPath(p); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	pins, err := guard.LoadPins()
	if err != nil || len(pins) != 24 {
		t.Fatalf("kept %d of 24 pins (err %v)", len(pins), err)
	}
}

// A protected.json that doesn't parse protects everything instead of
// silently dropping every pin, and protect refuses to overwrite it.
func TestCorruptPinsFailClosed(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	pins := filepath.Join(f.Home, ".busboy", "protected.json")
	broken := "[{\"path\": \"/x\", \"added\""
	os.WriteFile(pins, []byte(broken), 0o600)
	bb(t, "quick", "--yes")
	if !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("quick moved an item while protected.json was unreadable")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatalf("holding has %d batches", len(bs))
	}
	if _, err := guard.PinPath(filepath.Join(f.Home, "code")); !errors.Is(err, guard.ErrPinsUnreadable) {
		t.Fatalf("PinPath err = %v", err)
	}
	if b, _ := os.ReadFile(pins); string(b) != broken {
		t.Fatal("protect overwrote the unreadable protected.json")
	}
}

// Settings.json writers running at once keep each other's keys.
func TestSettingsConcurrent(t *testing.T) {
	testfix.New(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := clean.UpdateSettings(func(m map[string]any) { m[fmt.Sprintf("k%02d", i)] = i }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); stats.SavePrice(0.25) }()
	wg.Wait()
	b, _ := os.ReadFile(filepath.Join(clean.Dir(), "settings.json"))
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || len(m) != 21 {
		t.Fatalf("settings.json has %d keys (err %v):\n%s", len(m), err, b)
	}
}

// The live page's Undo only puts back batches that page made. It used
// to run bb undo, so a second click, a replayed request, or an Undo after bb quick
// put back a batch the page never made.
func TestLiveUndoOnlyItsOwnBatches(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, items := liveFor(t)
	bun := firstRemovable(t, items, ".bun/install/cache")
	yarn := firstRemovable(t, items, ".cache/yarn")
	if code, out, errs := bb(t, "rm", bun, "--yes", "--json"); code != 0 {
		t.Fatalf("rm: %d %s %s", code, out, errs)
	}
	undo := liveReq{path: "api/undo", body: map[string]any{}}
	if code, out := ls.do(t, undo); out["ok"] != false || exists(bun) {
		t.Fatalf("undo before the page moved anything: %d %v (bun back: %v)", code, out, exists(bun))
	}
	// The same move sent 8 times at once: exactly one goes through.
	var wg sync.WaitGroup
	var mu sync.Mutex
	moved := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, out := ls.do(t, liveReq{body: rmBody([]string{yarn}, typedPhrase(1), false)})
			if m, _ := out["moved"].([]any); len(m) > 0 {
				mu.Lock()
				moved += len(m)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if moved != 1 || exists(yarn) {
		t.Fatalf("moved %d times (yarn still there: %v)", moved, exists(yarn))
	}
	if _, out := ls.do(t, undo); out["ok"] != true || !exists(yarn) {
		t.Fatalf("undo of the page's move: %v", out)
	}
	if _, out := ls.do(t, undo); out["ok"] != false || exists(bun) {
		t.Fatalf("replayed undo reached the terminal's batch: %v (bun back: %v)", out, exists(bun))
	}
	if bs, _ := clean.Batches(); len(bs) != 1 {
		t.Fatalf("want the terminal's batch still held, got %d batches", len(bs))
	}
}

// Closing the live server waits for a move that is running.
func TestLiveCloseWaitsForMove(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, _ := liveFor(t)
	ls.mover.mu.Lock() // a move in flight
	done := make(chan struct{})
	go func() { ls.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("Close returned while a move was running")
	case <-time.After(300 * time.Millisecond):
	}
	ls.mover.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close never returned")
	}
}

// A line that isn't JSON-RPC gets an error reply and the session goes on.
// The SDK's stdio transport ended the whole MCP session on the first such line.
func TestMCPSurvivesBadLines(t *testing.T) {
	var errs bytes.Buffer
	in := "not json\n{\"jsonrpc\":\"2.0\"\n[]\n\n42\n{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"
	got, _ := io.ReadAll(guardMCPLines(strings.NewReader(in), &lockedWriter{w: &errs}))
	if string(got) != "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n" {
		t.Fatalf("passed on: %q", got)
	}
	lines := strings.Split(strings.TrimSpace(errs.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], "-32700") || !strings.Contains(lines[2], "-32600") || !strings.Contains(lines[0], "\"id\":null") {
		t.Fatalf("error replies:\n%s", errs.String())
	}

	// End to end: initialize, junk, then a real call still answers.
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "cache"), 0o755)
	cr, cw := io.Pipe()
	sr, sw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go newMCPServer(fakeDeps(t, dir)).Run(ctx, mcpStdio(cr, sw))
	go func() {
		for _, l := range []string{
			"{\"jsonrpc\":\"2.0\",\"id\":0,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"clientInfo\":{\"name\":\"t\",\"version\":\"1\"}}}",
			"{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}",
			"not json", "[]", "{\"jsonrpc\":\"2.0\"",
			"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"scan\",\"arguments\":{}}}",
		} {
			io.WriteString(cw, l+"\n")
		}
	}()
	found := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(sr)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "\"id\":2,\"result\"") {
				found <- true
				return
			}
		}
		found <- false
	}()
	select {
	case ok := <-found:
		if !ok {
			t.Fatal("server stopped before answering the call after the junk lines")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no answer after the junk lines")
	}
	cw.Close()
}

// Tool calls at once (each draws a PNG) don't crash the server.
// Cached font faces aren't safe for concurrent use; drawing panicked in image/draw.
func TestMCPConcurrentCalls(t *testing.T) {
	testfix.New(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "cache"), 0o755)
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
	names := []string{"scan", "storage", "map", "clean_plan", "stats", "session_status"}
	var wg sync.WaitGroup
	for i := 0; i < 36; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := names[i%len(names)]
			args := map[string]any{}
			if n == "storage" {
				args["quick"] = true
			}
			if n == "map" {
				args["path"] = dir
			}
			if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: n, Arguments: args}); err != nil || res.IsError {
				t.Errorf("%s: %v %+v", n, err, res)
			}
		}()
	}
	wg.Wait()
	// And the renderer directly.
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := render.NewCanvas(200, 40)
			c.Text(4, 20, "busboy 0.7.5 stress", 14, i%2 == 0, layout.RGB{20, 22, 26})
			render.Measure("measure me", 12, true)
		}()
	}
	wg.Wait()
}

// The MCP map tool and busboy tree refuse another volume that isn't
// allowed, like busboy map does. Neither checked, so an agent could walk any drive.
// The path below doesn't exist; the refusal happens before anything is read.
func TestOtherVolumeRefused(t *testing.T) {
	testfix.New(t)
	const vol = "/Volumes/busboy-test-not-mounted"
	dir := t.TempDir()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, _ := newMCPServer(fakeDeps(t, dir)).Connect(ctx, st, nil)
	defer ss.Close()
	cs, _ := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "map", Arguments: map[string]any{"path": vol}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "another volume") {
		t.Fatalf("mcp map %s: %v %+v", vol, err, res)
	}
	code, _, errs := bb(t, "tree", vol)
	if code != 2 || !strings.Contains(errs, "another volume") {
		t.Fatalf("tree %s: %d %q", vol, code, errs)
	}
	if code, _, errs := bb(t, "map", vol, "--no-open"); code == 0 || !strings.Contains(errs, "another volume") {
		t.Fatalf("map %s: %d %q", vol, code, errs)
	}
}

// A hung git can't hold project detection (bb start, check, done):
// gitTop goes through the runner, which kills git and its children on timeout.
func TestGitTopHungGit(t *testing.T) {
	bin := t.TempDir()
	marker := fmt.Sprintf("%d.%d", 50+os.Getpid()%40, time.Now().Nanosecond()%1000)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nsleep "+marker+" &\nsleep "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Cleanup(func() { exec.Command("pkill", "-f", "sleep "+marker).Run() })
	old := gitTopTimeout
	gitTopTimeout = 300 * time.Millisecond
	defer func() { gitTopTimeout = old }()
	start := time.Now()
	if top := gitTop(t.TempDir()); top != "" {
		t.Fatalf("hung git gave a top %q", top)
	}
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("gitTop took %v with a hung git", d)
	}
	time.Sleep(200 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep "+marker).Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("git children left running: %s", out)
	}
}

// Without git on PATH, scan says that worktrees and build output weren't checked.
func TestScanWarnsWithoutGit(t *testing.T) {
	testfix.New(t)
	t.Setenv("PATH", t.TempDir())
	code, out, errs := bb(t, "scan", "--json")
	if !strings.Contains(out, "\"warnings\"") || !strings.Contains(errs, "git isn't on PATH") {
		t.Fatalf("scan without git: %d\n%s\n%s", code, out, errs)
	}
}

// empty deletes folders that are read-only inside (Go's module cache is
// all 0555), and a kill halfway through an empty is finished by
// the next one instead of leaving a manifest-less folder busboy can't list or empty.
func TestEmptyReadOnlyAndInterrupted(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	mk := func(rel string) {
		p := filepath.Join(f.Home, rel)
		os.MkdirAll(filepath.Join(p, "pkg@v1", "sub"), 0o755)
		os.WriteFile(filepath.Join(p, "pkg@v1", "sub", "a.go"), []byte("package a"), 0o444)
		os.Chmod(filepath.Join(p, "pkg@v1", "sub"), 0o555)
		os.Chmod(filepath.Join(p, "pkg@v1"), 0o555)
	}
	t.Cleanup(func() {
		filepath.WalkDir(f.Root, func(p string, d os.DirEntry, err error) error { os.Chmod(p, 0o755); return nil })
	})
	mk(".cache/yarn/ro")
	mk(".bun/install/cache/ro")
	yarn, bun := filepath.Join(f.Home, ".cache/yarn"), filepath.Join(f.Home, ".bun/install/cache")
	if code, out, errs := bb(t, "rm", yarn, "--yes", "--json"); code != 0 {
		t.Fatalf("rm: %s %s", out, errs)
	}
	if code, out, errs := bb(t, "empty", "--yes", "--json"); code != 0 {
		t.Fatalf("empty with read-only folders inside: %d %s %s", code, out, errs)
	}
	if ents, _ := os.ReadDir(clean.HoldingRoot()); len(ents) != 0 {
		t.Fatalf("holding not empty: %v", ents)
	}
	// Simulate a kill after the rename: the batch is now .emptying-<id>.
	if code, out, errs := bb(t, "rm", bun, "--yes", "--json"); code != 0 {
		t.Fatalf("rm: %s %s", out, errs)
	}
	bs, _ := clean.Batches()
	if len(bs) != 1 {
		t.Fatalf("batches: %d", len(bs))
	}
	os.Rename(bs[0].Dir, filepath.Join(clean.HoldingRoot(), ".emptying-"+bs[0].ID))
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("a batch being emptied is still listed")
	}
	_, out, _ := bb(t, "status", "--json")
	if !strings.Contains(out, "interrupted_empty") {
		t.Fatalf("status doesn't report the interrupted empty:\n%s", out)
	}
	if code, out, errs := bb(t, "empty", "--yes"); code != 0 || !strings.Contains(out, "Finished 1 interrupted delete") {
		t.Fatalf("empty: %d %s %s", code, out, errs)
	}
	if ents, _ := os.ReadDir(clean.HoldingRoot()); len(ents) != 0 {
		t.Fatalf("holding not empty after finishing: %v", ents)
	}
}

// empty --expired finishes a batch whose items an earlier, interrupted
// run already deleted, instead of keeping it forever as "changed while held".
func TestEmptyExpiredFinishesPartial(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	yarn, bun := filepath.Join(f.Home, ".cache/yarn"), filepath.Join(f.Home, ".bun/install/cache")
	if code, out, errs := bb(t, "rm", yarn, bun, "--yes", "--json"); code != 0 {
		t.Fatalf("rm: %s %s", out, errs)
	}
	bs, _ := clean.Batches()
	os.RemoveAll(bs[0].Items[0].Held) // deleted by the interrupted run
	mp := filepath.Join(bs[0].Dir, clean.ManifestName)
	b, _ := os.ReadFile(mp)
	var m map[string]any
	json.Unmarshal(b, &m)
	m["created"] = time.Now().Add(-20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	b, _ = json.Marshal(m)
	os.WriteFile(mp, b, 0o600)
	code, out, errs := bb(t, "empty", "--expired", "--yes", "--json")
	if code != 0 || strings.Contains(out, "changed while held") {
		t.Fatalf("empty --expired: %d %s %s", code, out, errs)
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatalf("%d batches left", len(bs))
	}
}
