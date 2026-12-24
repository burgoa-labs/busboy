package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/docker"
	"github.com/burgoa-labs/busboy/internal/guard"
)

// protect and unprotect need a non-blank path (exit 2).
func TestProtectNeedsAPath(t *testing.T) {
	cacheFixture(t)
	for _, bad := range [][]string{{"protect"}, {"protect", ""}, {"protect", " "}, {"unprotect"}, {"unprotect", ""}, {"protect", "--list", "x"}, {"protect", "--bogus"}} {
		wantExit(t, 2, bad...)
	}
	if len(guard.Pins()) != 0 {
		t.Fatal("a usage mistake pinned something")
	}
}

// unprotect checks every path first; if any is not pinned,
// nothing changes and it exits 1, in text and JSON.
func TestUnprotectAllOrNothing(t *testing.T) {
	f := cacheFixture(t)
	a, b := filepath.Join(f.Home, "a"), filepath.Join(f.Home, "b")
	os.MkdirAll(a, 0o755)
	os.MkdirAll(b, 0o755)
	wantExit(t, 0, "protect", a)
	_, errOut := wantExit(t, 1, "unprotect", a, b)
	if !strings.Contains(errOut, "not pinned") || len(guard.Pins()) != 1 {
		t.Fatalf("unprotect a b: %s, pins %v", errOut, guard.Pins())
	}
	out, _ := wantExit(t, 1, "unprotect", b, a, "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || len(guard.Pins()) != 1 {
		t.Fatalf("unprotect --json: %s pins %v", out, guard.Pins())
	}
	wantExit(t, 0, "protect", b)
	out, _ = wantExit(t, 0, "unprotect", a, b, "--json")
	if m, _ := oneJSONObject(out); m["ok"] != true || len(guard.Pins()) != 0 {
		t.Fatalf("unprotect both: %s pins %v", out, guard.Pins())
	}
}

// --list --json gives empty lists, not null, in its own
// documented shape; an unreadable pin file is an error, never "none pinned".
func TestProtectListShapeAndErrors(t *testing.T) {
	f := cacheFixture(t)
	out, _ := wantExit(t, 0, "protect", "--list", "--json")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil {
		t.Fatal(out)
	}
	for _, k := range []string{"schema", "ok", "pinned", "open_sessions", "protect_days", "worktree_recent_days"} {
		if _, ok := m[k]; !ok {
			t.Errorf("list JSON lacks %q", k)
		}
	}
	if p, ok := m["pinned"].([]any); !ok || len(p) != 0 {
		t.Errorf("pinned: %v", m["pinned"])
	}
	if s, ok := m["open_sessions"].([]any); !ok || len(s) != 0 {
		t.Errorf("open_sessions: %v", m["open_sessions"])
	}
	_, help, _ := bb(t, "help", "protect")
	if !strings.Contains(help, "protect --list --json prints its own shape") || !strings.Contains(help, "--override-protection at a terminal") {
		t.Fatalf("protect help:\n%s", help)
	}
	f.Write(f.Home, ".busboy/protected.json", "{not json")
	out, _ = wantExit(t, 1, "protect", "--list", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil {
		t.Fatalf("unreadable pins JSON: %s", out)
	}
	out, _ = wantExit(t, 1, "protect", "--list")
	if strings.Contains(out, "none pinned") {
		t.Fatal("unreadable pins listed as none pinned")
	}
	wantExit(t, 1, "protect", f.Home)
	wantExit(t, 1, "unprotect", f.Home)
}

// hooks and standby are listed in help with their own
// pages; other input exits 2; bb help version and version --help work.
func TestHelpListsHooksAndStandby(t *testing.T) {
	cacheFixture(t)
	_, help, _ := bb(t, "help")
	for _, c := range []string{"hooks", "standby"} {
		if !strings.Contains(help, "\n  "+c+" ") {
			t.Errorf("main help does not list %s", c)
		}
		page, _ := wantExit(t, 0, "help", c)
		if !strings.Contains(page, c+" install [--apply]") {
			t.Errorf("help %s:\n%s", c, page)
		}
		if got, _ := wantExit(t, 0, c, "--help"); got != page {
			t.Errorf("%s --help differs from help %s", c, c)
		}
		wantExit(t, 0, c, "install", "--help")
		wantExit(t, 2, c)
		wantExit(t, 2, c, "bogus")
		wantExit(t, 2, c, "bogus", "--help")
		wantExit(t, 2, c, "install", "extra")
		wantExit(t, 2, c, "install", "--json")
	}
	page, _ := wantExit(t, 0, "help", "version")
	if !strings.Contains(page, "Usage: bb version") && !strings.Contains(page, "Usage: busboy version") {
		t.Errorf("help version:\n%s", page)
	}
	if got, _ := wantExit(t, 0, "version", "--help"); got != page {
		t.Errorf("version --help:\n%s", got)
	}
	wantExit(t, 2, "version", "x")
	wantExit(t, 2, "version", "x", "--help")
	wantExit(t, 2, "help", "nosuch")
	wantExit(t, 0, "version")
}

// standby's help says how it differs from auto on: a low-space
// warning only that never scans for leftovers, moves or deletes.
func TestStandbyVersusAuto(t *testing.T) {
	cacheFixture(t)
	page, _ := wantExit(t, 0, "help", "standby")
	for _, want := range []string{"never scans for leftovers, never moves and never deletes", "auto on is a daily scan", "auto_quick", "Both can be installed together"} {
		if !strings.Contains(page, want) {
			t.Errorf("standby help lacks %q", want)
		}
	}
	out, _ := wantExit(t, 0, "standby", "install")
	if !strings.Contains(out, "never scans for leftovers") || !strings.Contains(out, "<string>check</string>") {
		t.Fatalf("standby install: %s", out)
	}
}

// --apply publishes the plist atomically and never replaces
// one (exit 1); a failed write leaves no partial file and a retry works;
// paths are XML-escaped.
func TestStandbyApply(t *testing.T) {
	cacheFixture(t)
	home := filepath.Join(t.TempDir(), "a&b<c>")
	os.MkdirAll(home, 0o755)
	t.Setenv("HOME", home)
	agents := filepath.Join(home, "Library", "LaunchAgents")
	os.MkdirAll(agents, 0o755)
	if os.Getuid() != 0 {
		os.Chmod(agents, 0o500)
		wantExit(t, 1, "standby", "install", "--apply")
		os.Chmod(agents, 0o755)
		if ents, _ := os.ReadDir(agents); len(ents) != 0 {
			t.Fatalf("a failed write left %v", ents)
		}
	}
	wantExit(t, 0, "standby", "install", "--apply")
	plist := filepath.Join(agents, "com.busboy.check.plist")
	b, err := os.ReadFile(plist)
	if err != nil || !strings.Contains(string(b), "a&amp;b&lt;c&gt;") || strings.Contains(string(b), "a&b<c>") {
		t.Fatalf("plist: %v\n%s", err, b)
	}
	os.WriteFile(plist, []byte("mine"), 0o644)
	_, errOut := wantExit(t, 1, "standby", "install", "--apply")
	if got, _ := os.ReadFile(plist); string(got) != "mine" || !strings.Contains(errOut, "exists") {
		t.Fatalf("existing plist replaced or not named: %q %s", got, errOut)
	}
}

// With every probe folder missing, Full Disk Access is "unknown",
// not "granted"; usage mistakes exit 2; Settings that can't open exit 1.
func TestAccessUnknown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := openSettings
	openSettings = func() error { return os.ErrPermission }
	t.Cleanup(func() { openSettings = old })
	out, _ := wantExit(t, 0, "access", "--check", "--json")
	if m, _ := oneJSONObject(out); m["full_disk_access"] != "unknown" || m["granted"] != false {
		t.Fatalf("all missing: %s", out)
	}
	out, _ = wantExit(t, 0, "access", "--check")
	if !strings.Contains(out, ": unknown") {
		t.Fatalf("text: %s", out)
	}
	wantExit(t, 2, "access", "stray")
	wantExit(t, 1, "access")
}

// help never promises that auto-empty deletes, and describes freed
// space as moved to holding until bb empty.
func TestHelpWording(t *testing.T) {
	cacheFixture(t)
	var all strings.Builder
	_, h, _ := bb(t, "help")
	all.WriteString(h)
	_, h, _ = bb(t, "help", "tips")
	all.WriteString(h)
	for name := range cmdHelp {
		_, h, _ := bb(t, "help", name)
		all.WriteString(h)
	}
	text := strings.ToLower(all.String())
	for _, bad := range []string{"auto-empty deletes", "deleted automatically after", "empties expired batches automatically", "auto_empty_expired deletes", "after 14 days if you opted in"} {
		if strings.Contains(text, bad) {
			t.Errorf("help promises %q", bad)
		}
	}
	_, quick, _ := bb(t, "help", "quick")
	if !strings.Contains(quick, "reminder") {
		t.Errorf("quick help does not call auto-empty a reminder:\n%s", quick)
	}
	_, empty, _ := bb(t, "help", "empty")
	if !strings.Contains(empty, "df can differ") && !strings.Contains(empty, "space freed after") {
		t.Errorf("empty help does not explain freed space:\n%s", empty)
	}
}

// The update notice is a stderr notice, never with --json; help exits
// 0 and an unknown topic 2; version 0 and an extra word 2.
func TestUpdateNoticeAndExitCodes(t *testing.T) {
	cacheFixture(t)
	wantExit(t, 0, "help")
	wantExit(t, 2, "help", "bogus")
	wantExit(t, 2, "help", "scan", "extra")
	wantExit(t, 0, "version")
	wantExit(t, 2, "version", "extra")
	// The notice itself: TestUpdateCheckOptOutsAndJSON (stderr on a
	// terminal only; never with --json, to a pipe, or in mcp).
}

// docker is read-only; --timeout is per Docker call and help
// says so; an incomplete report is still printed and exits 1 (JSON ok
// false and error); not installed is exit 0; usage mistakes exit 2.
func TestDockerExitCodes(t *testing.T) {
	cacheFixture(t)
	_, help, _ := bb(t, "help", "docker")
	if !strings.Contains(help, "each Docker call") || !strings.Contains(help, "Never prunes") {
		t.Fatalf("docker help:\n%s", help)
	}
	old := dockerProbe
	t.Cleanup(func() { dockerProbe = old })
	dockerProbe = func(context.Context, bool, time.Duration) docker.Report {
		return fakeDocker(docker.StateNotInstalled)
	}
	wantExit(t, 0, "docker")
	wantExit(t, 0, "docker", "--json")
	dockerProbe = func(context.Context, bool, time.Duration) docker.Report {
		r := fakeDocker(docker.StateOK)
		r.OK, r.Incomplete, r.Error, r.Warnings = false, true, "the Docker report is incomplete: Compose details: docker ps -a failed: boom", []string{"Compose details: docker ps -a failed: boom"}
		return r
	}
	out, errOut := wantExit(t, 1, "docker")
	if !strings.Contains(errOut, "Compose details") || out == "" {
		t.Fatalf("incomplete text: %s / %s", out, errOut)
	}
	out, _ = wantExit(t, 1, "docker", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["incomplete"] != true || m["error"] == nil {
		t.Fatalf("incomplete JSON: %s", out)
	}
	wantExit(t, 2, "docker", "--timeout", "0s")
	wantExit(t, 2, "docker", "prune")
}
