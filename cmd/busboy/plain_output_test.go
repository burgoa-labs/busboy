package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func scanFixture(t *testing.T, extra ...string) (string, string) {
	f := testfix.New(t)
	repo := f.Repo("app")
	f.Worktree(repo, "a", "feat/a")
	wt := f.Worktree(repo, "b", "feat/b")
	f.Commit(wt, "b.txt", "b")
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	t.Setenv("PATH", f.Root+":"+os.Getenv("PATH"))
	var out, errb bytes.Buffer
	args := append([]string{"scan", "--config", cfg, "--roots", filepath.Join(f.Home, "code", "app-worktrees")}, extra...)
	if code := run(args, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	return out.String(), errb.String()
}

// When stdout is not a terminal the scan prints plain text: no ANSI
// codes, no emoji, no spinner, grouped under verdict headers with a summary.
func TestCLIPlainWhenNotATerminal(t *testing.T) {
	out, errOut := scanFixture(t)
	if strings.Contains(out, "\x1b[") || strings.Contains(errOut, "\x1b[") || strings.ContainsAny(out, "🧹👀🔒📄⠋") {
		t.Fatalf("plain output has colour, emoji or spinner:\n%q\n%q", out, errOut)
	}
	for _, want := range []string{"busboy scan ·", "Summary", "Read-only scan"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if !strings.Contains(out, "Keep · ") && !strings.Contains(out, "Removable · ") {
		t.Errorf("no verdict group header in\n%s", out)
	}
}

// NO_COLOR also forces plain text.
func TestCLINoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if fancy(os.Stdout) {
		t.Fatal("NO_COLOR must turn colour and the spinner off")
	}
}

// --json keeps the busboy.scan.v1 keys (plus ok), nothing
// but JSON on stdout, and no spinner on stderr.
func TestCLIJSONUnchanged(t *testing.T) {
	out, errOut := scanFixture(t, "--json")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("stdout is not pure JSON: %v", err)
	}
	var keys []string
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := "config_source,duration_ms,host,incomplete,items,ok,roots,schema,started_at,totals"
	if strings.Join(keys, ",") != want {
		t.Fatalf("keys %v", keys)
	}
	if !strings.HasPrefix(out, "{\n  \"schema\": \"busboy.scan.v1\",") || errOut != "" {
		t.Fatalf("json format changed or stderr not empty: %q", errOut)
	}
}

// Long paths are cut in the middle so rows fit the width.
func TestCLITruncMiddle(t *testing.T) {
	s := output.TruncMiddle("~/Documents/code/clients/shop-web-app/node_modules/.cache/next", 30)
	if len([]rune(s)) != 30 || !strings.HasPrefix(s, "~/Documents") || !strings.HasSuffix(s, "cache/next") || !strings.Contains(s, "…") {
		t.Fatalf("%q", s)
	}
}
