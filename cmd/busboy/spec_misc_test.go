package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/scan"
)

// --markdown --json and --default --config exit 2;
// --markdown names the real config source; plain output lists the worktree
// roots, including /private/tmp; config mistakes exit 2.
func TestPaths(t *testing.T) {
	f := cacheFixture(t)
	wantExit(t, 2, "paths", "--markdown", "--json")
	cfg := filepath.Join(f.Home, "mine.yaml")
	os.WriteFile(cfg, []byte("version: 1\nworktree_roots: ['~/wt', '/private/tmp']\ncategories: []\n"), 0o644)
	wantExit(t, 2, "paths", "--default", "--config", cfg)
	wantExit(t, 2, "paths", "--config", filepath.Join(f.Home, "missing.yaml"))
	wantExit(t, 2, "paths", "stray")
	md, _ := wantExit(t, 0, "paths", "--markdown", "--config", cfg)
	if !strings.Contains(md, "Generated from `"+cfg+"`") || strings.Contains(md, "internal/config/default.yaml") {
		t.Fatalf("--markdown source:\n%.400s", md)
	}
	def, _ := wantExit(t, 0, "paths", "--markdown", "--default")
	if !strings.Contains(def, "Generated from `internal/config/default.yaml`") {
		t.Fatalf("--markdown --default:\n%.300s", def)
	}
	plain, _ := wantExit(t, 0, "paths", "--default")
	if !strings.Contains(plain, "Worktree roots: ") || !strings.Contains(plain, "/private/tmp") {
		t.Fatalf("plain paths:\n%.600s", plain)
	}
	out, _ := wantExit(t, 0, "paths", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != true {
		t.Fatalf("paths --json: %.200s", out)
	}
}

// report usage errors name the bad flag or word, exit 2,
// one JSON object with --json.
func TestReportUsage(t *testing.T) {
	optOutFixture(t)
	_, errOut := wantExit(t, 2, "report", "--bogus")
	if !strings.Contains(errOut, "-bogus") {
		t.Fatalf("report --bogus: %s", errOut)
	}
	_, errOut = wantExit(t, 2, "report", "extra")
	if !strings.Contains(errOut, `"extra"`) {
		t.Fatalf("report extra: %s", errOut)
	}
	out, _ := wantExit(t, 2, "report", "--json", "--bogus")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || !strings.Contains(m["error"].(string), "-bogus") {
		t.Fatalf("report --json --bogus: %s", out)
	}
	out, _ = wantExit(t, 0, "report", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != true {
		t.Fatalf("report --json: %.300s", out)
	}
}

// A report whose optional scan failed is still a success
// (exit 0) with scan_error; a declined prompt says so and prints the link.
func TestReportScanErrorAndDeclinedLink(t *testing.T) {
	optOutFixture(t)
	old := reportScanner
	reportScanner = func(io.Writer) (*scan.Report, error) { return nil, errors.New("boom") }
	t.Cleanup(func() { reportScanner = old })
	out, _ := wantExit(t, 0, "report", "--scan", "--json")
	if m, _ := oneJSONObject(out); m["scan_error"] == nil || m["scan_error"] == "" {
		t.Fatalf("scan_error missing: %.400s", out)
	}
	interactive(t, "n\n")
	oldOpen := openURL
	openURL = func(string) error { t.Fatal("opened after a no"); return nil }
	t.Cleanup(func() { openURL = oldOpen })
	code, text, _ := ttyRun("report")
	if code != 0 || !strings.Contains(text, "https://github.com/") {
		t.Fatalf("declined report: exit %d, no link:\n%s", code, text)
	}
	// --print knows the link too, and prints it after the draft
	out, _ = wantExit(t, 0, "report", "--print")
	if !strings.Contains(out, "\n"+issueNewURL+"?title=") {
		t.Fatalf("report --print should print the link:\n%s", out)
	}
}

// telemetry with an unreadable settings file is an error
// (exit 1), never "not asked"; a failed save with --json is one object with
// ok false; usage mistakes exit 2.
func TestTelemetryErrors(t *testing.T) {
	f := optOutFixture(t)
	out, _ := wantExit(t, 0, "telemetry", "--json")
	if m, _ := oneJSONObject(out); m["ok"] != true || m["choice"] != "not_asked" {
		t.Fatalf("status: %s", out)
	}
	wantExit(t, 2, "telemetry", "maybe")
	f.Write(f.Home, ".busboy/settings.json", "{bad")
	out, _ = wantExit(t, 1, "telemetry", "status", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil {
		t.Fatalf("unreadable settings status: %s", out)
	}
	out, _ = wantExit(t, 1, "telemetry")
	if strings.Contains(out, "never asks") {
		t.Fatalf("unreadable settings shown as not asked: %s", out)
	}
	out, _ = wantExit(t, 1, "telemetry", "on", "--json")
	if m, one := oneJSONObject(out); !one || m["ok"] != false || m["error"] == nil {
		t.Fatalf("failed save --json: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(f.Home, ".busboy/settings.json")); string(b) != "{bad" {
		t.Fatalf("settings rewritten: %s", b)
	}
}

// The MCP server exits 0 when the client closes, 1 on a server error
// (here: its output can't be written), 2 on usage.
func TestMCPServerExitCodes(t *testing.T) {
	v80 := optOutFixture(t)
	_ = v80
	wantExit(t, 2, "mcp", "extra")
	wantExit(t, 2, "mcp", "--bogus")
	r, w, _ := os.Pipe()
	oldIn := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = oldIn; r.Close() })
	w.Close() // the client closed
	if code := runMCP(nil, io.Discard, io.Discard); code != 0 {
		t.Fatalf("client closed: exit %d", code)
	}
	r2, w2, _ := os.Pipe()
	os.Stdin = r2
	t.Cleanup(func() { r2.Close() })
	go func() {
		w2.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n"))
	}()
	if code := runMCP(nil, failWriter{}, io.Discard); code != 1 {
		t.Fatalf("server error: exit %d", code)
	}
	w2.Close()
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// Ui and update are not commands: both exit 2 as unknown; README and
// help describe the app as bare bb and the update check as a notice, and
// never list ui or update as commands.
func TestNoUIOrUpdateCommands(t *testing.T) {
	cacheFixture(t)
	for _, c := range []string{"ui", "update"} {
		_, errOut := wantExit(t, 2, c)
		if !strings.Contains(errOut, "unknown command") {
			t.Errorf("%s: %s", c, errOut)
		}
		if _, ok := cmdHelp[c]; ok {
			t.Errorf("help has a %s page", c)
		}
		for _, x := range commands {
			if x == c {
				t.Errorf("%s is listed as a command", c)
			}
		}
	}
	readme, _ := os.ReadFile("../../README.md")
	r := string(readme)
	if !strings.Contains(r, "Bare `bb`") || !strings.Contains(r, "Update notice") {
		t.Error("README does not describe bare bb and the update notice")
	}
	for _, bad := range []string{"| `bb ui", "| `bb update", "`bb ui`", "run `bb update`"} {
		if strings.Contains(r, bad) {
			t.Errorf("README lists %q", bad)
		}
	}
	site, _ := os.ReadFile("../../site/docs/index.html")
	for _, bad := range []string{">bb ui<", ">bb update<"} {
		if strings.Contains(string(site), bad) {
			t.Errorf("site lists %q", bad)
		}
	}
}
