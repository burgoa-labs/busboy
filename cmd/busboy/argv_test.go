package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/session"
)

// asProg makes prog() answer name for the rest of the test.
func asProg(t *testing.T, name string) {
	t.Helper()
	old := os.Args[0]
	os.Args[0] = filepath.Join(t.TempDir(), name)
	t.Cleanup(func() { os.Args[0] = old })
}

// checkUsageErr checks one text usage mistake: exit 2, nothing on stdout, and
// on stderr "<prog> <cmd>: ..." then busboy's usage line, named as prog().
func checkUsageErr(t *testing.T, args []string, cmd string) string {
	t.Helper()
	code, out, errOut := bb(t, args...)
	p := prog()
	if code != 2 || out != "" {
		t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		return errOut
	}
	prefix := p + ": " // cmd "" is an unknown command
	if cmd != "" {
		prefix = p + " " + cmd + ": "
	}
	if !strings.HasPrefix(errOut, prefix) {
		t.Errorf("%q: stderr should start with %q: %q", args, prefix, errOut)
	}
	if !strings.Contains(errOut, "\nusage: "+p+" ") {
		t.Errorf("%q: no usage line for %s: %q", args, p, errOut)
	}
	if strings.Contains(errOut, "Usage of") || strings.Contains(errOut, "  -") {
		t.Errorf("%q: Go's flag usage leaked: %q", args, errOut)
	}
	other := map[string]string{"bb": "busboy", "busboy": "bb"}[p]
	for _, l := range strings.Split(strings.TrimSpace(errOut), "\n") {
		if strings.HasPrefix(l, other+" ") || strings.HasPrefix(l, "usage: "+other) || strings.Contains(l, "'"+other+" help") {
			t.Errorf("%q: mixed program names (%s and %s): %q", args, p, other, errOut)
		}
	}
	return errOut
}

// strayArgs is every command and sub-command with a word it doesn't take,
// and the command name its usage error names.
var strayArgs = []struct {
	args []string
	cmd  string
}{
	{[]string{"scan", "x"}, "scan"},
	{[]string{"scan", "--all", "x"}, "scan"},
	{[]string{"map", "a", "b"}, "map"},
	{[]string{"map", "a", "--no-scan", "b"}, "map"},
	{[]string{"tree", "a", "b"}, "tree"},
	{[]string{"storage", "x"}, "storage"},
	{[]string{"volumes", "x"}, "volumes"},
	{[]string{"volumes", "allow"}, "volumes allow"},
	{[]string{"volumes", "allow", "/Volumes/A", "/Volumes/B"}, "volumes allow"},
	{[]string{"volumes", "deny", "a", "b"}, "volumes deny"},
	{[]string{"stats", "x"}, "stats"},
	{[]string{"docker", "x"}, "docker"},
	{[]string{"paths", "x"}, "paths"},
	{[]string{"now", "x"}, "now"},
	{[]string{"review", "x"}, "review"},
	{[]string{"quick", "x"}, "quick"},
	{[]string{"quick", "dry-run"}, "quick"},
	{[]string{"quick", "--dry-run", "--yes"}, "quick"},
	{[]string{"clean", "--dry-run", "--yes"}, "clean"},
	{[]string{"status", "x"}, "status"},
	{[]string{"history", "x"}, "history"},
	{[]string{"undo", "a", "b"}, "undo"},
	{[]string{"undo", "a", "--batch", "b"}, "undo"},
	{[]string{"restore", "a", "b"}, "restore"},
	{[]string{"empty", "nosuchbatch"}, "empty"},
	{[]string{"empty", "--older", "soon"}, "empty"},
	{[]string{"check", "x"}, "check"},
	{[]string{"done", "x"}, "done"},
	{[]string{"protect"}, "protect"},
	{[]string{"protect", "--list", "x"}, "protect"},
	{[]string{"unprotect"}, "unprotect"},
	{[]string{"access", "x"}, "access"},
	{[]string{"access", "--check", "x"}, "access"},
	{[]string{"mcp", "x"}, "mcp"},
	{[]string{"report", "x"}, "report"},
	{[]string{"telemetry", "on", "off"}, "telemetry"},
	{[]string{"telemetry", "maybe"}, "telemetry"},
	{[]string{"auto", "bogus"}, "auto"},
	{[]string{"auto", "status", "x"}, "auto status"},
	{[]string{"auto", "on", "x"}, "auto on"},
	{[]string{"auto", "off", "x"}, "auto off"},
	{[]string{"auto", "run", "dry-run"}, "auto run"},
	{[]string{"auto", "run", "x", "--dry-run"}, "auto run"},
	{[]string{"hooks"}, "hooks"},
	{[]string{"hooks", "x"}, "hooks"},
	{[]string{"hooks", "install", "x"}, "hooks install"},
	{[]string{"hooks", "install", "--apply", "x"}, "hooks install"},
	{[]string{"standby"}, "standby"},
	{[]string{"standby", "install", "x"}, "standby install"},
	{[]string{"standby", "install", "--apply", "x"}, "standby install"},
	{[]string{"help", "clean", "x"}, "help"},
	{[]string{"help", "tips", "x"}, "help"},
	{[]string{"version", "x"}, "version"},
	{[]string{"--version", "x"}, "version"},
	{[]string{"--app-frame"}, "--app-frame"},
	{[]string{"--app-frame", "big"}, "--app-frame"},
	{[]string{"--app-frame", "80x24", "x"}, "--app-frame"},
}

// Every command rejects words it doesn't take, with a usage error on stderr
// and exit 2, under either program name.
func TestArgvStrayPositionalsEveryCommand(t *testing.T) {
	for _, name := range []string{"bb", "busboy"} {
		t.Run(name, func(t *testing.T) {
			optOutFixture(t)
			stubAuto(t)
			asProg(t, name)
			for _, c := range strayArgs {
				checkUsageErr(t, c.args, c.cmd)
			}
		})
	}
}

// Unknown flags print busboy's usage, never Go's "Usage of X:", and exit 2.
func TestArgvUnknownFlagEveryCommand(t *testing.T) {
	for _, name := range []string{"bb", "busboy"} {
		t.Run(name, func(t *testing.T) {
			optOutFixture(t)
			stubAuto(t)
			asProg(t, name)
			for _, cmd := range []string{"scan", "map", "tree", "storage", "volumes", "volumes allow", "volumes deny", "stats", "docker", "paths",
				"now", "review", "quick", "clean", "rm", "status", "history", "undo", "restore", "empty", "check", "start", "done",
				"protect", "unprotect", "access", "mcp", "telemetry", "auto status", "auto on", "auto off", "auto run",
				"hooks install", "standby install", "--app-frame"} {
				args := append(strings.Fields(cmd), "--bogus")
				errOut := checkUsageErr(t, args, cmd)
				if !strings.Contains(errOut, prog()+" "+cmd+": flag provided but not defined: -bogus\n") {
					t.Errorf("%q: %q", args, errOut)
				}
			}
			// A bad value is a usage mistake the same way.
			checkUsageErr(t, []string{"history", "--limit", "many"}, "history")
			// report names the bad flag like every command.
			if errOut := checkUsageErr(t, []string{"report", "--bogus"}, "report"); !strings.Contains(errOut, prog()+" report: flag provided but not defined: -bogus\n") {
				t.Errorf("report did not name the flag: %q", errOut)
			}
		})
	}
}

// With --json, the same mistakes are the command's JSON error on stdout.
func TestArgvJSONUsageErrors(t *testing.T) {
	optOutFixture(t)
	stubAuto(t)
	for _, c := range []struct {
		args   []string
		schema string
	}{
		{[]string{"now", "x", "--json"}, "busboy.now.v1"},
		{[]string{"now", "--json", "--bogus"}, "busboy.now.v1"},
		{[]string{"review", "--bogus", "--json"}, "busboy.review.v1"},
		{[]string{"rm", "--bogus", "--json"}, "busboy.rm.v1"},
		{[]string{"history", "--json", "--bogus"}, "busboy.history.v1"},
		{[]string{"undo", "a", "b", "--json"}, "busboy.undo.v1"},
		{[]string{"undo", "--json", "--bogus"}, "busboy.undo.v1"},
		{[]string{"restore", "a", "b", "--json"}, "busboy.restore.v1"},
		{[]string{"empty", "nosuchbatch", "--json"}, "busboy.empty.v1"},
		{[]string{"empty", "--json", "--bogus"}, "busboy.empty.v1"},
		{[]string{"done", "x", "--json"}, "busboy.done.v1"},
		{[]string{"done", "--json", "--bogus"}, "busboy.done.v1"},
		{[]string{"start", "--json", "--bogus"}, "busboy.start.v1"},
		{[]string{"check", "--json", "x"}, "busboy.check.v1"},
		{[]string{"access", "x", "--json"}, "busboy.access.v1"},
		{[]string{"access", "--bogus", "--json"}, "busboy.access.v1"},
		{[]string{"auto", "run", "dry-run", "--json"}, "busboy.auto.run.v1"},
		{[]string{"auto", "run", "--json", "--bogus"}, "busboy.auto.run.v1"},
		{[]string{"protect", "--list", "x", "--json"}, "busboy.protect.v1"},
		{[]string{"volumes", "x", "--json"}, "busboy.volumes.v1"},
	} {
		checkJSONErr(t, c.args, c.schema, "")
	}
}

// --help still works everywhere, and every spelling of it.
func TestArgvHelpStillWorks(t *testing.T) {
	optOutFixture(t)
	stubAuto(t)
	for _, args := range [][]string{
		{"volumes", "--help"}, {"volumes", "-h"}, {"auto", "run", "--help"}, {"rm", "3", "--review", "abc123", "-h"}, {"rm", "-h"}, {"scan", "--help=true"},
		{"report", "--h"}, {"help", "clean"}, {"help", "tips"}, {"help"}, {"version"}, {"--version"},
		{"hooks", "--help"}, {"hooks", "install", "-h"}, {"standby", "install", "--help"}, {"--app-frame", "--help"},
	} {
		code, out, errOut := bb(t, args...)
		if code != 0 || out == "" || errOut != "" || strings.Contains(out, "Usage of") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	// "--" ends the flags: a -h after it is a word, not a request for help.
	checkUsageErr(t, []string{"status", "--", "-h"}, "status")
}

// A usage mistake changes nothing: no move, restore, delete, launchd job,
// notification, summary, settings or hook file, and no crash recovery.
func TestArgvRejectedBeforeAnyAction(t *testing.T) {
	f := optOutFixture(t)
	calls, notes := stubAuto(t)
	opened := 0
	oldOpen := openSettings
	openSettings = func() error { opened++; return nil }
	t.Cleanup(func() { openSettings = oldOpen })

	if c, out, e := bb(t, "quick", "--yes"); c != 0 {
		t.Fatalf("quick: %d %s %s", c, out, e)
	}
	bs, _ := clean.Batches()
	if len(bs) != 1 {
		t.Fatalf("want one batch, got %d", len(bs))
	}
	batch := bs[0].ID
	if c, out, e := bb(t, "start", "--project", f.Home, "--json"); c != 0 {
		t.Fatalf("start: %d %s %s", c, out, e)
	}
	plist := autoPlistPath()
	settings := filepath.Join(f.Home, ".busboy", "settings.json")
	settingsBefore, _ := os.ReadFile(settings)
	// An empty batch folder with no manifest is what crash recovery removes.
	stray := filepath.Join(clean.HoldingRoot(), "20000101-000000-crashed")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"undo", "bogus", "extra"}, {"undo", batch, "extra"}, {"undo", batch, "--batch", "other"},
		{"restore", batch, "extra"}, {"empty", "nosuchbatch", "--yes"}, {"empty", batch, "nosuchbatch", "--yes"},
		{"empty", "--yes", "--expired", "x"}, {"quick", "--yes", "x"}, {"clean", "--yes", "--bogus"},
		{"rm", "1", "--yes", "--bogus"}, {"done", "x"}, {"done", "--project", f.Home, "x"},
		{"auto", "run", "dry-run"}, {"auto", "on", "now"}, {"auto", "on", "--time", "09:30", "x"},
		{"telemetry", "on", "off"}, {"telemetry", "off", "--bogus"}, {"hooks", "install", "--apply", "x"},
		{"hooks", "install", "--aply"}, {"standby", "install", "--apply", "x"}, {"access", "x"},
		{"status", "x"}, {"now", "x"}, {"history", "x"}, {"stats", "x"}, {"mcp", "x"},
		{"protect", "--list", f.Home}, {"unprotect", "--list", f.Home},
	} {
		if code, _, _ := bb(t, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	after, _ := clean.Batches()
	if len(after) != 1 || after[0].ID != batch || !reflect.DeepEqual(after[0].Items, bs[0].Items) {
		t.Errorf("holding changed: %+v", after)
	}
	if _, ok := session.Find(f.Home); !ok {
		t.Error("done with a stray word closed the session")
	}
	if _, err := os.Stat(plist); err == nil {
		t.Error("auto on with a stray word wrote the LaunchAgent")
	}
	if len(*calls) != 0 || len(*notes) != 0 || opened != 0 {
		t.Errorf("launchctl %q, notifications %q, settings opened %d", *calls, *notes, opened)
	}
	if _, err := os.Stat(filepath.Join(autoDir(), "last.json")); err == nil {
		t.Error("auto run dry-run did a real run")
	}
	if b, _ := os.ReadFile(settings); string(b) != string(settingsBefore) {
		t.Errorf("settings changed: %s", b)
	}
	for _, p := range []string{filepath.Join(f.Home, ".claude", "settings.json"), filepath.Join(f.Home, "Library", "LaunchAgents", "com.busboy.check.plist")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s written", p)
		}
	}
	if _, err := os.Stat(stray); err != nil {
		t.Error("crash recovery ran for a usage mistake")
	}
	if pins := guard.Pins(); len(pins) != 0 {
		t.Errorf("protect --list with a path pinned it: %+v", pins)
	}

	// The same commands with good arguments do act.
	if c, _, e := bb(t, "status"); c != 0 {
		t.Fatalf("status: %d %s", c, e)
	}
	if _, err := os.Stat(stray); err == nil {
		t.Error("crash recovery didn't run for a good status")
	}
	if c, out, e := bb(t, "undo", batch, "--json"); c != 0 || !strings.Contains(out, batch) {
		t.Fatalf("undo <batch>: %d %s %s", c, out, e)
	}
	if left, _ := clean.Batches(); len(left) != 0 {
		t.Errorf("undo <batch> left %d batches", len(left))
	}
}

// Positional arguments a command does take keep working, flags may follow
// them, and "--" ends the flags.
func TestArgvValidPositionalsStillWork(t *testing.T) {
	f := optOutFixture(t)
	stubAuto(t)
	// restore <batch>, flags after it
	bb(t, "quick", "--yes")
	bs, _ := clean.Batches()
	if len(bs) != 1 {
		t.Fatalf("batches: %d", len(bs))
	}
	if c, out, e := bb(t, "restore", bs[0].ID, "--json"); c != 0 || !strings.Contains(out, `"busboy.restore.v1"`) {
		t.Fatalf("restore <batch> --json: %d %s %s", c, out, e)
	}
	// empty <batch> --yes deletes exactly that batch
	bb(t, "quick", "--yes")
	bs, _ = clean.Batches()
	if c, out, e := bb(t, "empty", bs[0].ID, "--yes", "--json"); c != 0 || !strings.Contains(out, bs[0].ID) {
		t.Fatalf("empty <batch>: %d %s %s", c, out, e)
	}
	if left, _ := clean.Batches(); len(left) != 0 {
		t.Errorf("empty left %d batches", len(left))
	}
	// start's label is its words; done and check take none
	if c, out, e := bb(t, "start", "adding", "payments", "--project", f.Home, "--json"); c != 0 || !strings.Contains(out, "adding payments") {
		t.Fatalf("start label: %d %s %s", c, out, e)
	}
	if c, _, e := bb(t, "check", "--project", f.Home); c != 0 {
		t.Fatalf("check: %d %s", c, e)
	}
	if c, _, e := bb(t, "done", "--project", f.Home, "--json"); c != 0 {
		t.Fatalf("done: %d %s", c, e)
	}
	// protect / unprotect paths, flags after them
	dir := filepath.Join(f.Home, "code", "app")
	os.MkdirAll(dir, 0o755)
	if c, out, e := bb(t, "protect", dir, "--json"); c != 0 || !strings.Contains(out, `"protect"`) {
		t.Fatalf("protect: %d %s %s", c, out, e)
	}
	if c, out, e := bb(t, "unprotect", dir, "--json"); c != 0 || !strings.Contains(out, `"unprotect"`) {
		t.Fatalf("unprotect: %d %s %s", c, out, e)
	}
	// telemetry choices, flag before or after
	for _, args := range [][]string{{"telemetry"}, {"telemetry", "status", "--json"}, {"telemetry", "--json", "off"}} {
		if c, _, e := bb(t, args...); c != 0 {
			t.Errorf("%q: %d %s", args, c, e)
		}
	}
	// hooks and standby print without --apply
	for _, args := range [][]string{{"hooks", "install"}, {"standby", "install"}} {
		if c, out, e := bb(t, args...); c != 0 || out == "" || e != "" {
			t.Errorf("%q: %d %q %q", args, c, out, e)
		}
	}
	// auto on/off --dry-run and auto run --dry-run still work
	for _, args := range [][]string{{"auto", "on", "--dry-run"}, {"auto", "off", "--dry-run"}, {"auto", "status", "--json"}} {
		if c, _, e := bb(t, args...); c != 0 {
			t.Errorf("%q: %d %s", args, c, e)
		}
	}
	// "--" ends the flags: what follows is an argument even if it starts with "-"
	if c, out, _ := bb(t, "rm", "--json", "--", "--yes"); c == 0 || strings.Contains(out, `"moved": [`+"\n") {
		t.Errorf("rm -- --yes moved something: %d %s", c, out)
	}
}

func TestArgvInterspersed(t *testing.T) {
	fs := newFlags("x", os.Stderr)
	fs.Bool("yes", false, "")
	fs.String("roots", "", "")
	for _, c := range []struct{ in, want []string }{
		{nil, nil},
		{[]string{"3", "--yes"}, []string{"--yes", "--", "3"}},
		{[]string{"--roots", "a", "3"}, []string{"-roots=a", "--", "3"}},
		{[]string{"-roots", "-", "3"}, []string{"-roots=-", "--", "3"}},
		{[]string{"--roots", "-1", "3"}, []string{"-roots=-1", "--", "3"}},
		{[]string{"--roots", ""}, []string{"-roots="}},
		// A value flag with no value is left last and bare: the flag package
		// then reports "flag needs an argument", after any earlier mistake.
		{[]string{"3", "--roots"}, []string{"--roots"}},
		{[]string{"--roots", "--", "--yes"}, []string{"--roots"}},
		{[]string{"3", "--roots", "--yes"}, []string{"--roots"}},
		{[]string{"--yes", "--roots", "-x"}, []string{"--yes", "--roots"}},
		{[]string{"--bogus", "--roots"}, []string{"--bogus", "--roots"}},
		{[]string{"--roots=--", "3"}, []string{"--roots=--", "--", "3"}},
		{[]string{"3", "--", "--yes", "-x"}, []string{"--", "3", "--yes", "-x"}},
		{[]string{"-", "--yes=false"}, []string{"--yes=false", "--", "-"}},
		{[]string{"--bogus", "3"}, []string{"--bogus", "--", "3"}},
	} {
		if got := interspersed(fs, c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("interspersed(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
