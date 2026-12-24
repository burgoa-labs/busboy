package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Trap every Runner command, including absolute paths, and keep
// the PATH trap to catch direct git calls. A normal scan trips both.
func TestReportScanNeverRunsGit(t *testing.T) {
	f := optOutFixture(t)
	repo := f.Repo("acme-secret-project")
	f.Worktree(repo, "acme-wt", "deadbeef")
	f.Write(f.Home, ".busboy/config.yaml", "version: 1\nworktree_roots: ['~/code/*-worktrees']\n")
	t.Setenv("BUSBOY_LANG", "en")
	bin := t.TempDir()
	marker := filepath.Join(bin, "called")
	script := "#!/bin/sh\necho called >> '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	called := func() int {
		b, _ := os.ReadFile(marker)
		return strings.Count(string(b), "called")
	}
	var attempts atomic.Int64
	command := core.CommandContext
	core.CommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		attempts.Add(1)
		// An absolute git path trips the seam and still runs only the fake git.
		return command(ctx, filepath.Join(bin, "git"), args...)
	}
	t.Cleanup(func() { core.CommandContext = command })

	rep, err := reportScan(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if called() != 0 {
		t.Fatalf("report scan started git %d times", called())
	}
	if len(rep.Items) == 0 {
		t.Fatal("report scan found nothing")
	}
	for _, it := range rep.Items {
		if string(it.Verdict) != verdictUnknown {
			t.Errorf("item verdict %q, want unknown", it.Verdict)
		}
	}
	for _, args := range [][]string{{"report", "--scan", "--print"}, {"report", "--scan", "--json"}} {
		if code, _, stderr := bb(t, args...); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, stderr)
		}
	}
	cs := mcpClient(t, realDeps())
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "report_issue", Arguments: map[string]any{"include_scan": true}})
	if err != nil || res.IsError {
		t.Fatalf("report_issue: %v %+v", err, res)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var draft struct{ Report bugReport }
	if err := json.Unmarshal(b, &draft); err != nil || draft.Report.Scan == nil || len(draft.Report.Scan.Items) == 0 {
		t.Fatalf("MCP skipped the real report scan: %v %s", err, b)
	}
	if attempts.Load() != 0 || called() != 0 {
		t.Fatalf("report scan attempted %d Runner commands and called fake git %d times", attempts.Load(), called())
	}

	if _, err := (core.RealRunner{}).Run(context.Background(), "", filepath.Join(bin, "git")); err == nil || attempts.Load() != 1 || called() != 1 {
		t.Fatal("the trap did not catch an absolute-path git command")
	}
	bb(t, "scan", "--json")
	if attempts.Load() <= 1 || called() <= 1 {
		t.Fatal("a normal scan didn't trip both command traps")
	}
}

// settings.json that exists but can't be read or parsed is never replaced.
func TestSettingsNeverLoseData(t *testing.T) {
	f := optOutFixture(t)
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "settings.json")
	bad := []byte("{not json, protect_days: 7")
	os.WriteFile(p, bad, 0o600)
	for _, args := range [][]string{{"telemetry", "off"}, {"telemetry", "on"}} {
		if code, _, errb := bb(t, args...); code == 0 || !strings.Contains(errb, "settings.json") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errb)
		}
		if b, _ := os.ReadFile(p); string(b) != string(bad) {
			t.Fatalf("%v changed an unparsable settings file: %q", args, b)
		}
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		good := []byte("{\"protect_days\": 7}\n")
		os.WriteFile(p, good, 0o600)
		os.Chmod(p, 0o000)
		defer os.Chmod(p, 0o600)
		if code, _, _ := bb(t, "telemetry", "off"); code == 0 {
			t.Error("telemetry off succeeded on an unreadable settings file")
		}
		os.Chmod(p, 0o600)
		if b, _ := os.ReadFile(p); string(b) != string(good) {
			t.Fatalf("unreadable settings changed: %q", b)
		}
	}
}

// The Go version in reports is major.minor.patch only.
func TestGoVersionOnly(t *testing.T) {
	for in, want := range map[string]string{
		"go1.26.0": "go1.26.0", "go1.26": "go1.26.0", "go1.26.3": "go1.26.3",
		"devel go1.27-abc1234 Mon Jan 2 15:04:05 2026 +0000": "unknown",
		"go1.26.0 X:nocoverageredesign":                      "go1.26.0",
		"PrivateName":                                        "unknown",
		// Release candidates and betas keep their suffix.
		"go1.26rc1": "go1.26rc1", "go1.26beta2": "go1.26beta2", "go1.26rc2 X:foo": "go1.26rc2", "go1.26rcx": "unknown",
	} {
		if got := goVersionOnly(in); got != want {
			t.Errorf("goVersionOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
