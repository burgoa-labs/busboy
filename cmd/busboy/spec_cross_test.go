package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
)

// homeState is every file and folder under the test HOME with its content
// hash (folders: their names). Paths in skip (relative to HOME) are left out.
func homeState(t *testing.T, home string, skip ...string) map[string]string {
	t.Helper()
	st := map[string]string{}
	filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(home, p)
		for _, s := range skip {
			if rel == s || strings.HasPrefix(rel, s+string(filepath.Separator)) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		switch {
		case d.IsDir():
			st[rel] = "dir"
		case d.Type()&fs.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			st[rel] = "link:" + l
		default:
			b, _ := os.ReadFile(p)
			st[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		return nil
	})
	return st
}

func diffState(a, b map[string]string) []string {
	var d []string
	for k, v := range a {
		if b[k] != v {
			d = append(d, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			d = append(d, k+" (new)")
		}
	}
	sort.Strings(d)
	return d
}

// The read-only check allows the update-check cache; tests turn the update check off.
var sideRecords = []string{".busboy/update-check.json", ".busboy/update.json"}

// crossFixture is a HOME with a batch in holding, a pin, an open session,
// settings and an auto job, so "nothing changes" has something to change.
func crossFixture(t *testing.T) (home, batch string) {
	t.Helper()
	f := optOutFixture(t)
	stubLaunchd(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	if c, o, e := bb(t, "rm", "~/.bun/install/cache", "--yes", "--json"); c != 0 {
		t.Fatalf("rm: %d %s %s", c, o, e)
	}
	bs, _ := clean.Batches()
	if len(bs) != 1 {
		t.Fatalf("want one batch, got %d", len(bs))
	}
	if c, o, e := bb(t, "protect", "~/.npm/_cacache"); c != 0 {
		t.Fatalf("protect: %d %s %s", c, o, e)
	}
	if c, o, e := bb(t, "start", "--project", f.Home, "--json"); c != 0 {
		t.Fatalf("start: %d %s %s", c, o, e)
	}
	if c, _, e := bb(t, "auto", "on"); c != 0 {
		t.Fatalf("auto on: %d %s", c, e)
	}
	return f.Home, bs[0].ID
}

// A missing flag value, "--" or a flag given as a flag value,
// an unknown word or flag, and a malformed value are usage errors (exit 2)
// naming the program as called, never Go's "Usage of"; they run before --help
// and before crash recovery, and change nothing.
func TestSharedParserRejectsBeforeAnything(t *testing.T) {
	home, _ := crossFixture(t)
	// An empty batch folder with no manifest is what crash recovery removes.
	stray := filepath.Join(clean.HoldingRoot(), "20000101T000000Z")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	before := homeState(t, home, sideRecords...)
	cases := [][]string{
		{"clean", "--roots"},                     // missing value
		{"clean", "--roots", "--", "--yes"},      // "--" as a value
		{"map", "--out", "--no-open"},            // a flag as a value
		{"rm", "--review", "--yes", "1"},         // a flag as a value
		{"scan", "--budget", "soon"},             // malformed value
		{"empty", "--older", "-3d", "--yes"},     // malformed value
		{"undo", "--frobnicate"},                 // unknown flag
		{"restore", "a", "b"},                    // extra word
		{"quick", "--yes", "now"},                // unknown word
		{"auto", "on", "--time", "25:00"},        // malformed value
		{"protect", "--help", "--bogus"},         // help never hides a mistake
		{"empty", "--help", "--older", "banana"}, // the same, with a value
		{"hooks", "install", "--apply", "--nope"},
		{"standby", "install", "--apply", "x"},
	}
	for _, name := range []string{"bb", "busboy"} {
		asProg(t, name)
		for _, args := range cases {
			code, out, errOut := bb(t, args...)
			if code != 2 {
				t.Errorf("%s %v: exit %d, want 2", name, args, code)
			}
			if strings.Contains(out+errOut, "Usage of") || !strings.HasPrefix(errOut, name+" ") {
				t.Errorf("%s %v: stderr %q", name, args, errOut)
			}
			if strings.Contains(out, "Usage:") || strings.Contains(out, "Examples:") {
				t.Errorf("%s %v printed help over a usage error: %q", name, args, out)
			}
		}
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("a usage error ran crash recovery")
	}
	if d := diffState(before, homeState(t, home, sideRecords...)); len(d) > 0 {
		t.Fatalf("usage errors changed HOME: %v", d)
	}
}

// Read-only commands and dry runs leave holding, settings, pins,
// sessions and the schedule as they were.
func TestReadOnlyAndDryRunsChangeNothing(t *testing.T) {
	home, batch := crossFixture(t)
	// review saves the snapshot its numbers refer to: not holding,
	// settings, pins, sessions or the schedule.
	skip := append([]string{".busboy/review.json"}, sideRecords...)
	before := homeState(t, home, skip...)
	runs := [][]string{
		{"status", "--json"}, {"status"}, {"scan", "--json"}, {"review", "--json"}, {"check", "--json"},
		{"now", "--json"}, {"map", "--json", "--no-scan"}, {"history", "--json"}, {"stats", "--json"},
		{"paths", "--json"}, {"storage", "--json", "--quick"}, {"volumes", "--json"}, {"docker", "--json"},
		{"auto", "status", "--json"}, {"protect", "--list", "--json"}, {"access", "--json"},
		{"telemetry", "--json"}, {"help"}, {"version"},
		{"clean", "--dry-run", "--json"}, {"quick", "--dry-run", "--json"},
		{"rm", "~/.cache/yarn", "--dry-run", "--json"}, {"empty", "--dry-run", "--json"},
		{"empty", batch, "--dry-run"}, {"auto", "run", "--dry-run", "--json"},
		{"auto", "on", "--dry-run"}, {"auto", "off", "--dry-run"},
		{"hooks", "install"}, {"standby", "install"},
	}
	for _, args := range runs {
		code, out, errOut := bb(t, args...)
		if code == 2 {
			t.Errorf("%v: usage error: %s %s", args, out, errOut)
		}
		if d := diffState(before, homeState(t, home, skip...)); len(d) > 0 {
			t.Fatalf("%v changed HOME: %v", args, d)
		}
	}
}

// --budget 0 means no time limit on every command that takes it.
func TestBudgetZeroEveryCommand(t *testing.T) {
	optOutFixture(t)
	for _, args := range [][]string{
		{"clean", "--dry-run", "--json"}, {"rm", "~/.cache/yarn", "--dry-run", "--json"},
		{"review", "--json"}, {"scan", "--json"}, {"now", "--json"}, {"map", "--json"},
	} {
		code, out, errOut := bb(t, append(args, "--budget", "0")...)
		var m map[string]any
		if code != 0 || json.Unmarshal([]byte(out), &m) != nil || m["incomplete"] == true || m["partial"] == true {
			t.Errorf("%v --budget 0: %d %.300s %s", args, code, out, errOut)
		}
	}
	if code, _, errOut := bb(t, "tree", "--budget", "0"); code != 0 {
		t.Errorf("tree --budget 0: %d %s", code, errOut)
	}
}

// oneJSONObject says whether s is exactly one JSON object and nothing else.
func oneJSONObject(s string) (map[string]any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	var m map[string]any
	if dec.Decode(&m) != nil || m == nil {
		return nil, false
	}
	var extra any
	return m, dec.Decode(&extra) == io.EOF
}

// Every command with --json prints exactly one JSON object, also
// on errors (ok false, a non-empty error, the plain-text exit code); commands
// without --json reject it as a usage error printed as text.
func TestJSONContract(t *testing.T) {
	home, batch := crossFixture(t)
	_ = home
	ok := [][]string{
		{"empty", "--dry-run"}, {"clean", "--dry-run"}, {"rm", "~/.cache/yarn", "--dry-run"},
		{"quick", "--dry-run"}, {"auto", "status"}, {"auto", "run", "--dry-run"}, {"status"},
		{"review"}, {"now"}, {"check"}, {"scan"}, {"map", "--no-scan"}, {"volumes"}, {"history"},
		{"protect", "~/.cache/yarn"}, {"unprotect", "~/.cache/yarn"}, {"access"}, {"storage", "--quick"},
		{"docker"}, {"stats"}, {"paths"}, {"telemetry"}, {"done"}, {"start", "--project", home},
		{"undo", batch}, {"restore", "~/.bun/install/cache"}, {"report", "--no-open"},
	}
	for _, args := range ok {
		code, out, errOut := bb(t, append(args, "--json")...)
		m, one := oneJSONObject(out)
		if !one {
			t.Errorf("%v --json: not one JSON object (exit %d): %.300q %s", args, code, out, errOut)
			continue
		}
		if code != 0 && (m["ok"] != false || m["error"] == nil || m["error"] == "") {
			t.Errorf("%v --json: exit %d without ok false and an error: %.300s", args, code, out)
		}
		if code == 0 {
			if v, has := m["ok"]; has && v != true {
				t.Errorf("%v --json: exit 0 with ok %v", args, v)
			}
		}
	}
	// Errors: one object, ok false, the same exit code as text.
	errs := [][]string{
		{"undo", "20000101T000000Z"}, {"restore", "~/nothing-here"}, {"empty", "20000101T000000Z", "--yes"},
		{"rm", "~/nothing-here", "--yes"}, {"clean", "--yes", "--frob"}, {"history", "--limit", "x"},
	}
	for _, args := range errs {
		textCode, _, _ := bb(t, args...)
		code, out, _ := bb(t, append(args, "--json")...)
		m, one := oneJSONObject(out)
		if !one || code != textCode || code == 0 || m["ok"] != false || m["error"] == "" || m["error"] == nil {
			t.Errorf("%v --json: exit %d (text %d) %.300q", args, code, textCode, out)
		}
	}
	// Commands without --json: a usage error printed as text.
	for _, args := range [][]string{
		{"tree"}, {"hooks"}, {"standby"}, {"auto", "on"}, {"auto", "off"},
		{"volumes", "allow", "/Volumes/X"}, {"volumes", "deny", "/Volumes/X"}, {"help"}, {"version"}, {"mcp"},
	} {
		code, out, errOut := bb(t, append(args, "--json")...)
		if code != 2 || strings.HasPrefix(strings.TrimSpace(out), "{") || errOut == "" {
			t.Errorf("%v --json: %d out %.200q err %.200q", args, code, out, errOut)
		}
	}
}

// With no terminal and no --yes, clean, quick, rm and
// empty print the plan and refuse with exit 2; --dry-run exits 0; undo and
// restore never ask.
func TestNoTerminalRules(t *testing.T) {
	f := optOutFixture(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	if c, o, e := bb(t, "rm", "~/.bun/install/cache", "--yes", "--json"); c != 0 {
		t.Fatalf("rm: %d %s %s", c, o, e)
	}
	bs, _ := clean.Batches()
	batch := bs[0].ID
	for _, args := range [][]string{
		{"clean"}, {"quick"}, {"rm", "~/.cache/yarn"}, {"empty"}, {"empty", batch},
	} {
		code, out, errOut := bb(t, args...)
		if code != 2 || !strings.Contains(out+errOut, notConfirmedMsg) {
			t.Errorf("%v without --yes: %d %s %s", args, code, out, errOut)
		}
		if code, _, errOut := bb(t, append(args, "--dry-run")...); code != 0 {
			t.Errorf("%v --dry-run: %d %s", args, code, errOut)
		}
	}
	if !exists(filepath.Join(clean.HoldingRoot(), batch)) {
		t.Fatal("a refused run changed holding")
	}
	var in bytes.Buffer
	stdin = &in // nothing to read: a prompt would fail
	t.Cleanup(func() { stdin = os.Stdin })
	if code, out, errOut := bb(t, "undo"); code != 0 || strings.Contains(out, "[y/N]") {
		t.Fatalf("undo asked or failed: %d %s %s", code, out, errOut)
	}
}

// A usage mistake that only the command's own checks find (a
// malformed id, an out-of-range choice, incompatible flags) is reported
// before --help: exit 2, no help, nothing run or changed. A line with no
// mistake, or with only a required operand left out, prints help.
func TestSemanticMistakesBeatHelp(t *testing.T) {
	home, _ := crossFixture(t)
	stray := filepath.Join(clean.HoldingRoot(), "20000101T000000Z")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	before := homeState(t, home, sideRecords...)
	for _, args := range [][]string{
		{"undo", "invalid", "--help"},
		{"undo", "--batch", "nope", "-h"},
		{"review", "--tier", "bogus", "--help"},
		{"clean", "--dry-run", "--yes", "--help"},
		{"quick", "--dry-run", "--yes", "--help"},
		{"rm", "--dry-run", "--yes", "x", "--help"},
		{"rm", "3", "--help"},
		{"empty", "notabatch", "--help"},
		{"empty", "--dry-run", "--yes", "--help"},
		{"paths", "--markdown", "--json", "--help"},
		{"paths", "--default", "--config", "x.yaml", "--help"},
		{"stats", "--price-per-gb", "lots", "--help"},
		{"auto", "on", "--time", "25:00", "--help"},
		{"start", "--project", "/no/such/folder", "--help"},
		{"done", "--project", "/no/such/folder", "--help"},
		{"map", "/no/such/folder", "--help"},
	} {
		code, out, _ := bb(t, args...)
		if code != 2 || strings.Contains(out, "Examples:") || strings.Contains(out, "Usage:") {
			t.Errorf("%v: exit %d, stdout %.200q", args, code, out)
		}
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("a usage mistake ran crash recovery")
	}
	if d := diffState(before, homeState(t, home, sideRecords...)); len(d) > 0 {
		t.Fatalf("a usage mistake changed: %v", d)
	}
	for _, args := range [][]string{{"undo", "--help"}, {"rm", "--help"}, {"protect", "--help"}, {"unprotect", "-h"},
		{"clean", "--yes", "--help"}, {"empty", "--older", "7d", "--help"}, {"review", "--tier", "removable", "--help"}} {
		if code, out, errOut := bb(t, args...); code != 0 || out == "" || errOut != "" {
			t.Errorf("%v: exit %d %q %q", args, code, out, errOut)
		}
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("asking for help ran crash recovery")
	}
}

// An unknown auto choice with --json in any spelling the shared
// parser reads is one JSON object (exit 2); --json=false, a later
// --json=false, or --json after "--" is text.
func TestAutoUnknownChoiceJSONSpellings(t *testing.T) {
	optOutFixture(t)
	for _, c := range []struct {
		args []string
		json bool
	}{
		{[]string{"auto", "bogus", "--json"}, true},
		{[]string{"auto", "bogus", "--json=true"}, true},
		{[]string{"auto", "bogus", "-json=1"}, true},
		{[]string{"auto", "bogus", "--json=false"}, false},
		{[]string{"auto", "bogus", "--json", "--json=false"}, false},
		{[]string{"auto", "bogus", "--", "--json"}, false},
	} {
		code, out, errOut := bb(t, c.args...)
		var m map[string]any
		isJSON := json.Unmarshal([]byte(out), &m) == nil && m["ok"] == false
		if code != 2 || isJSON != c.json || (!c.json && !strings.Contains(errOut, "unknown choice")) {
			t.Errorf("%v: exit %d json=%v %q %q", c.args, code, isJSON, out, errOut)
		}
	}
}

// With no terminal and no --yes, clean, quick and empty refuse
// (exit 2) even when there is nothing to do; --dry-run still exits 0.
func TestEmptyPlanStillNeedsConsent(t *testing.T) {
	f := optOutFixture(t)
	for _, p := range []string{".bun", ".cache", ".npm", "Library/Caches"} {
		os.RemoveAll(filepath.Join(f.Home, p))
	}
	for _, args := range [][]string{{"clean"}, {"clean", "--json"}, {"quick"}, {"quick", "--json"}, {"empty"}, {"empty", "--json"}} {
		code, out, errOut := bb(t, args...)
		if code != 2 || !strings.Contains(out+errOut, notConfirmedMsg) {
			t.Errorf("%v: exit %d %q %q", args, code, out, errOut)
		}
		if code, out, errOut := bb(t, append(args, "--dry-run")...); code != 0 {
			t.Errorf("%v --dry-run: exit %d %q %q", args, code, out, errOut)
		}
	}
}

// rm names a dependency folder without --reinstall-ok: refused as a
// usage mistake (exit 2) before crash recovery runs.
func TestRmDependencyRefusedBeforeRecovery(t *testing.T) {
	f := optOutFixture(t)
	nm := filepath.Join(f.Home, "code", "app", "node_modules")
	os.MkdirAll(filepath.Join(nm, "x"), 0o755)
	os.WriteFile(filepath.Join(nm, "x", "i.js"), []byte("x"), 0o644)
	stray := filepath.Join(clean.HoldingRoot(), "20000101T000000Z")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, _ := bb(t, "rm", nm, "--yes", "--json")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || code != 2 || m["ok"] != false || !strings.Contains(m["error"].(string), "reinstall-ok") {
		t.Fatalf("rm node_modules: %d %s", code, out)
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("the refusal ran crash recovery")
	}
	if _, err := os.Stat(nm); err != nil {
		t.Fatal("node_modules moved")
	}
}

// A blank value given to a switch or to the help flag is a blank
// value (exit 2, "blank value"), never a boolean parse error or help.
func TestBlankSwitchAndHelpValues(t *testing.T) {
	optOutFixture(t)
	for _, args := range [][]string{
		{"clean", "--yes=", "--dry-run"}, {"clean", "--dry-run= "}, {"status", "--json="},
		{"status", "--help="}, {"scan", "-h= "}, {"rm", "x", "--help="},
	} {
		code, out, errOut := bb(t, args...)
		if code != 2 || !strings.Contains(out+errOut, "blank value") || strings.Contains(out, "Examples:") {
			t.Errorf("%v: exit %d %q %q", args, code, out, errOut)
		}
	}
}
