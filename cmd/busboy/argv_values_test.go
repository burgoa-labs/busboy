package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// fakeBatch puts a one-item batch with this id in holding. With moving, the
// item is journaled as mid-move but never left its original path, so crash
// recovery rolls it back and removes the batch.
func fakeBatch(t *testing.T, home, id string, moving bool) {
	t.Helper()
	dir := filepath.Join(clean.HoldingRoot(), id)
	held := filepath.Join(dir, "item")
	orig := filepath.Join(home, "was-"+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	e := clean.Entry{Orig: orig, Held: held, Size: 10, Kind: "cache", Verdict: core.Removable, MovedAt: time.Now()}
	if moving {
		e.State = clean.StateMoving
		if err := os.MkdirAll(orig, 0o755); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(held, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err := time.Parse("20060102T150405Z", strings.SplitN(id, "-", 2)[0])
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.MarshalIndent(clean.Batch{ID: id, Dir: dir, Created: created, Items: []clean.Entry{e}}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, clean.ManifestName), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func batchIDs(t *testing.T) []string {
	t.Helper()
	bs, err := clean.Batches()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, b := range bs {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	return ids
}

// strayRecovery leaves what crash recovery removes (an empty batch folder
// with no manifest) and returns a check that it is still there.
func strayRecovery(t *testing.T) func() bool {
	t.Helper()
	stray := filepath.Join(clean.HoldingRoot(), "20000101-000000-crashed")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() bool { _, err := os.Stat(stray); return err == nil }
}

// checkJSONErr checks a usage mistake made with --json: exit 2, the
// command's JSON error on stdout, nothing on stderr.
func checkJSONErr(t *testing.T, args []string, schema, want string) {
	t.Helper()
	code, out, errOut := bb(t, args...)
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 2 || m["schema"] != schema || m["ok"] != false || errOut != "" {
		t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		return
	}
	if msg, _ := m["error"].(string); msg == "" || !strings.Contains(msg, want) {
		t.Errorf("%q: error %q, want it to mention %q", args, m["error"], want)
	}
}

// valueFlags is every flag that takes a value, per command, with the
// positional arguments the command can take before it.
var valueFlagsByCmd = []struct {
	cmd   []string
	pos   []string
	flags []string
}{
	{[]string{"scan"}, nil, []string{"roots", "config", "lang", "budget"}},
	{[]string{"map"}, []string{"."}, []string{"depth", "out", "png", "html", "frame", "keys", "budget", "config", "roots", "lang"}},
	{[]string{"tree"}, []string{"."}, []string{"rows", "frame", "keys", "budget"}},
	{[]string{"storage"}, nil, []string{"config", "lang"}},
	{[]string{"stats"}, nil, []string{"html", "png", "price-per-gb"}},
	{[]string{"history"}, nil, []string{"limit"}},
	{[]string{"docker"}, nil, []string{"timeout"}},
	{[]string{"paths"}, nil, []string{"config"}},
	{[]string{"now"}, nil, []string{"roots", "config", "budget"}},
	{[]string{"review"}, nil, []string{"category", "tier", "roots", "config", "budget"}},
	{[]string{"rm"}, []string{"1"}, []string{"roots", "config", "budget"}},
	{[]string{"quick"}, nil, []string{"roots", "config"}},
	{[]string{"clean"}, []string{"~/code"}, []string{"roots", "config", "lang", "budget"}},
	{[]string{"undo"}, nil, []string{"batch"}},
	{[]string{"empty"}, nil, []string{"older"}},
	{[]string{"start"}, []string{"label"}, []string{"project", "config"}},
	{[]string{"check"}, nil, []string{"project"}},
	{[]string{"done"}, nil, []string{"project"}},
	{[]string{"auto", "on"}, nil, []string{"time"}},
	{[]string{"--app-frame"}, []string{"80x24"}, []string{"keys"}},
}

// A flag that takes a value and has none is a usage mistake, exit 2, before
// anything runs: never the "--" that ends the flags, never the next flag.
// "map . --out" used to write an HTML file named "--".
func TestArgvMissingFlagValue(t *testing.T) {
	f := optOutFixture(t)
	calls, notes := stubAuto(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	fakeBatch(t, f.Home, "20000102T000000Z", false)
	strayLeft := strayRecovery(t)
	for _, c := range valueFlagsByCmd {
		for _, fl := range c.flags {
			name := strings.Join(c.cmd, " ")
			for _, args := range [][]string{
				append(append(append([]string{}, c.cmd...), c.pos...), "--"+fl),             // trailing: bb map . --out
				append(append(append([]string{}, c.cmd...), c.pos...), "--"+fl, "--yes"),    // next is a flag: bb map . --out --no-open
				append(append(append([]string{}, c.cmd...), "--"+fl, "--"), c.pos...),       // next is "--"
				append(append(append([]string{}, c.cmd...), "-"+fl, "--dry-run"), c.pos...), // one dash
			} {
				errOut := checkUsageErr(t, args, name)
				if !strings.Contains(errOut, "flag needs an argument: -"+fl+"\n") {
					t.Errorf("%q: %q", args, errOut)
				}
			}
		}
	}
	if ents, _ := os.ReadDir(cwd); len(ents) != 0 {
		t.Errorf("files written in the current folder: %v", ents)
	}
	if ids := batchIDs(t); len(ids) != 1 {
		t.Errorf("holding changed: %v", ids)
	}
	if !strayLeft() {
		t.Error("crash recovery ran for a missing flag value")
	}
	if len(*calls) != 0 || len(*notes) != 0 {
		t.Errorf("launchctl %q, notifications %q", *calls, *notes)
	}
	// The exact cases from the report.
	for _, args := range [][]string{{"map", f.Home, "--out"}, {"map", ".", "--out", "--no-open"}} {
		if errOut := checkUsageErr(t, args, "map"); !strings.Contains(errOut, "flag needs an argument: -out") {
			t.Errorf("%q: %q", args, errOut)
		}
	}
	for _, p := range []string{"--", "--no-open"} {
		if _, err := os.Stat(filepath.Join(cwd, p)); err == nil {
			t.Errorf("map wrote a file named %q", p)
		}
	}
	// With --json the same mistake is the command's JSON error.
	checkJSONErr(t, []string{"scan", "--roots", "--json"}, "busboy.scan.v1", "flag needs an argument: -roots")
	checkJSONErr(t, []string{"scan", "--json", "--roots"}, "busboy.scan.v1", "flag needs an argument: -roots")
	checkJSONErr(t, []string{"rm", "1", "--json", "--config"}, "busboy.rm.v1", "flag needs an argument: -config")
	checkJSONErr(t, []string{"empty", "--json", "--older", "--yes"}, "busboy.empty.v1", "flag needs an argument: -older")
	checkJSONErr(t, []string{"undo", "--json", "--batch"}, "busboy.undo.v1", "flag needs an argument: -batch")
	// An earlier mistake is reported first, as the flag package reads left to right.
	if errOut := checkUsageErr(t, []string{"scan", "--bogus", "--roots"}, "scan"); !strings.Contains(errOut, "not defined: -bogus") {
		t.Errorf("scan --bogus --roots: %q", errOut)
	}
}

// Values that look like flags still work where they are values: negative
// numbers, a lone "-", and anything as --flag=value. --flag=false works.
func TestArgvFlagValuesThatLookLikeFlags(t *testing.T) {
	optOutFixture(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	// A negative number is a value: it reaches the command's own check.
	if errOut := checkUsageErr(t, []string{"stats", "--price-per-gb", "-1"}, "stats"); !strings.Contains(errOut, `invalid value "-1" for flag -price-per-gb: must be a number`) {
		t.Errorf("stats --price-per-gb -1: %q", errOut)
	}
	// A negative count is read as the value, and refused as one.
	if errOut := checkUsageErr(t, []string{"history", "--limit", "-1"}, "history"); !strings.Contains(errOut, `invalid value "-1" for flag -limit: must not be negative`) {
		t.Errorf("history --limit -1: %q", errOut)
	}
	// --flag=value takes any value, even one starting with "-".
	if c, out, e := bb(t, "stats", "--html=-stats.html"); c != 0 || !strings.Contains(out, "-stats.html") {
		t.Errorf("stats --html=-stats.html: %d %q %q", c, out, e)
	}
	if _, err := os.Stat(filepath.Join(cwd, "-stats.html")); err != nil {
		t.Errorf("--html=-stats.html not written: %v", err)
	}
	// --json=false turns JSON off, wherever it is.
	for _, args := range [][]string{{"status", "--json=false"}, {"status", "--json", "--json=false"}} {
		if c, out, e := bb(t, args...); c != 0 || strings.HasPrefix(strings.TrimSpace(out), "{") {
			t.Errorf("%q: %d %q %q", args, c, out, e)
		}
	}
	if c, out, _ := bb(t, "status", "--json=false", "--json"); c != 0 || !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Errorf("status --json=false --json: %d %q", c, out)
	}
}

// undo <batch>: an empty or malformed id is a usage mistake (exit 2) and
// nothing is put back or recovered; a well-formed id not in holding is exit 1.
func TestArgvUndoBatchValidatedFirst(t *testing.T) {
	f := optOutFixture(t)
	fakeBatch(t, f.Home, "20000102T000000Z", false)
	fakeBatch(t, f.Home, "20000103T000000Z", false)
	strayLeft := strayRecovery(t)
	for _, args := range [][]string{
		{"undo", ""}, {"undo", "junk"}, {"undo", " "}, {"undo", "20000103T000000Z/.."}, {"undo", "--batch", ""}, {"undo", "--batch=junk"},
		{"undo", "--batch="}, {"undo", "junk", "extra"}, {"undo", "--", "--json"}, {"restore", ""}, {"restore", " "},
	} {
		checkUsageErr(t, args, args[0])
	}
	for _, args := range [][]string{{"undo", "", "--json"}, {"undo", "junk", "--json"}, {"undo", "--batch", "", "--json"}, {"restore", "", "--json"}} {
		checkJSONErr(t, args, "busboy."+args[0]+".v1", "")
	}
	if ids := batchIDs(t); len(ids) != 2 {
		t.Fatalf("a bad batch id put something back: %v", ids)
	}
	if !strayLeft() {
		t.Error("crash recovery ran for a bad batch id")
	}
	// Well-formed but not in holding: a runtime error, nothing put back.
	if c, _, e := bb(t, "undo", "20000101T000000Z"); c != 1 || !strings.Contains(e, "no longer in holding") {
		t.Errorf("undo <absent batch>: %d %q", c, e)
	}
	if ids := batchIDs(t); len(ids) != 2 {
		t.Fatalf("undo <absent batch> put something back: %v", ids)
	}
	// A real id, positional or --batch, puts back exactly that batch.
	if c, out, e := bb(t, "undo", "20000102T000000Z", "--json"); c != 0 || !strings.Contains(out, "20000102T000000Z") {
		t.Fatalf("undo <batch>: %d %s %s", c, out, e)
	}
	if ids := batchIDs(t); len(ids) != 1 || ids[0] != "20000103T000000Z" {
		t.Fatalf("undo <batch> left %v", ids)
	}
	if c, _, e := bb(t, "undo", "--batch", "20000103T000000Z"); c != 0 {
		t.Fatalf("undo --batch: %d %s", c, e)
	}
	if !clean.ValidBatchID("20260105T100000Z-2") || clean.ValidBatchID("20260105T100000Z-") || clean.ValidBatchID("x20260105T100000Z") {
		t.Error("ValidBatchID")
	}
}

// Holding crash recovery never runs for a usage mistake, in any command that
// recovers: bad values are checked first.
func TestArgvBadValuesBeforeRecovery(t *testing.T) {
	f := optOutFixture(t)
	stubAuto(t)
	fakeBatch(t, f.Home, "20000102T000000Z", false)
	strayLeft := strayRecovery(t)
	settings := filepath.Join(f.Home, ".busboy", "settings.json")
	before, _ := os.ReadFile(settings)
	for _, args := range [][]string{
		{"stats", "--price-per-gb", "bogus"}, {"stats", "--price-per-gb", "-1", "--json"}, {"empty", "--older", "soon"}, {"empty", "junk", "--yes"},
		{"undo", ""}, {"restore", ""}, {"done", "--project", filepath.Join(f.Home, "nope")}, {"rm"}, {"rm", "1", "--yes", "--dry-run"},
		{"clean", "--yes", "--dry-run"}, {"quick", "--yes", "--dry-run"}, {"now", "--budget", "soon"}, {"history", "--limit", "x"},
		{"status", "--json", "--bogus"}, {"restore", "a", "b"},
	} {
		if c, _, _ := bb(t, args...); c != 2 {
			t.Errorf("%q: exit %d, want 2", args, c)
		}
		if !strayLeft() {
			t.Fatalf("%q: crash recovery ran", args)
		}
	}
	if after, _ := os.ReadFile(settings); string(after) != string(before) {
		t.Errorf("settings changed: %s", after)
	}
	if ids := batchIDs(t); len(ids) != 1 {
		t.Errorf("holding changed: %v", ids)
	}
	// A good stats --price-per-gb does recover and save.
	if c, _, e := bb(t, "stats", "--price-per-gb", "0.05"); c != 0 || strayLeft() {
		t.Errorf("stats --price-per-gb 0.05: %d %s, recovered %v", c, e, !strayLeft())
	}
}

// empty <id>: retrying an interrupted empty finishes it; a batch crash
// recovery removed, or one never in holding, is exit 1 and nothing is deleted.
func TestArgvEmptyNamedBatchAfterRecovery(t *testing.T) {
	f := optOutFixture(t)
	root := clean.HoldingRoot()
	interrupt := func(id string) {
		t.Helper()
		fakeBatch(t, f.Home, id, false)
		if err := os.Rename(filepath.Join(root, id), filepath.Join(root, ".emptying-"+id)); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(p string) bool { _, err := os.Stat(p); return os.IsNotExist(err) }

	// Retrying "empty <id> --yes" after an interruption finishes it (a4b24e1
	// refused it with exit 2: .emptying-<id> isn't listed as a batch).
	fakeBatch(t, f.Home, "20000105T000000Z", false)
	interrupt("20000101T000000Z")
	if c, out, e := bb(t, "empty", "20000101T000000Z", "--yes"); c != 0 || !strings.Contains(out, "Finished 1 interrupted delete") {
		t.Fatalf("retry interrupted empty: %d %q %q", c, out, e)
	}
	if !gone(filepath.Join(root, ".emptying-20000101T000000Z")) {
		t.Error("the interrupted empty wasn't finished")
	}
	if ids := batchIDs(t); len(ids) != 1 || ids[0] != "20000105T000000Z" {
		t.Fatalf("other batches touched: %v", ids)
	}

	// An interrupted batch and a held one, named together.
	interrupt("20000102T000000Z")
	fakeBatch(t, f.Home, "20000106T000000Z", false)
	c, out, e := bb(t, "empty", "20000102T000000Z", "20000106T000000Z", "--yes", "--json")
	var m struct {
		Deleted  []string `json:"deleted"`
		Finished []string `json:"finished_interrupted"`
	}
	if json.Unmarshal([]byte(out), &m) != nil || c != 0 || len(m.Deleted) != 1 || m.Deleted[0] != "20000106T000000Z" ||
		len(m.Finished) != 1 || m.Finished[0] != "20000102T000000Z" {
		t.Fatalf("empty <interrupted> <held> --json: %d %s %s", c, out, e)
	}
	if ids := batchIDs(t); len(ids) != 1 || ids[0] != "20000105T000000Z" {
		t.Fatalf("after: %v", ids)
	}

	// A batch crash recovery rolls back and removes: exit 1, nothing else deleted.
	fakeBatch(t, f.Home, "20000103T000000Z", true)
	if c, _, e := bb(t, "empty", "20000103T000000Z", "--yes"); c != 1 || !strings.Contains(e, "rolled back") || !strings.Contains(e, "is not in holding") {
		t.Errorf("empty <rolled back>: %d %q", c, e)
	}
	// Well-formed, never in holding: exit 1, nothing deleted, as text or JSON.
	if c, _, e := bb(t, "empty", "20000105T000000Z", "20000104T000000Z", "--yes"); c != 1 || !strings.Contains(e, "20000104T000000Z is not in holding") {
		t.Errorf("empty <held> <absent>: %d %q", c, e)
	}
	if c, out, e := bb(t, "empty", "20000104T000000Z", "--yes", "--json"); c != 1 || e != "" || !strings.Contains(out, `"ok": false`) {
		t.Errorf("empty <absent> --json: %d %q %q", c, out, e)
	}
	// Malformed: a usage mistake. "--" makes --yes a word, never the confirmation.
	for _, args := range [][]string{{"empty", "junk", "--yes"}, {"empty", "", "--yes"}, {"empty", "--", "--yes"}, {"empty", "20000105T000000Z", "junk", "--yes"}} {
		checkUsageErr(t, args, "empty")
	}
	if ids := batchIDs(t); len(ids) != 1 || ids[0] != "20000105T000000Z" {
		t.Fatalf("a refused empty deleted something: %v", ids)
	}
	// No --yes and nobody to ask: a usage mistake, named like the others.
	// The list is printed first, then refused with exit 2.
	if c, out, e := bb(t, "empty"); c != 2 || !strings.Contains(out, "20000105T000000Z") || !strings.Contains(e, "not confirmed: pass --yes or use --dry-run") {
		t.Errorf("empty without --yes: %d %q %q", c, out, e)
	}
	checkJSONErr(t, []string{"empty", "--json"}, "busboy.empty.v1", "pass --yes")
	if ids := batchIDs(t); len(ids) != 1 {
		t.Fatalf("empty without --yes deleted: %v", ids)
	}
}

// Every usage mistake has the same shape under either program name: the
// mistake named "<prog> <cmd>: ...", then the usage line.
func TestArgvUsageFormatEverywhere(t *testing.T) {
	for _, name := range []string{"bb", "busboy"} {
		t.Run(name, func(t *testing.T) {
			f := optOutFixture(t)
			calls, _ := stubAuto(t)
			asProg(t, name)
			fakeBatch(t, f.Home, "20000102T000000Z", false)
			for _, c := range []struct {
				args []string
				cmd  string
				want string
			}{
				{[]string{"help", "bogus"}, "help", `unknown help topic "bogus"`},
				{[]string{"help", "scna"}, "help", "Did you mean " + name + " help scan?"},
				{[]string{"scna"}, "", "Did you mean " + name + " scan?"},
				{[]string{"rm"}, "rm", "name what to remove"},
				{[]string{"rm", "--yes", "--dry-run"}, "rm", "can't be used together"},
				{[]string{"rm", "3", "--yes", "--dry-run"}, "rm", "can't be used together"},
				{[]string{"auto", "on", "--time", "bogus"}, "auto on", `invalid value "bogus" for flag -time: use HH:MM`},
				{[]string{"auto", "on", "--time", "25:00"}, "auto on", "HH:MM"},
				{[]string{"review", "--tier", "x"}, "review", "--tier must be"},
				{[]string{"stats", "--price-per-gb", "bogus"}, "stats", `invalid value "bogus" for flag -price-per-gb: must be a number`},
				{[]string{"done", "--project", filepath.Join(f.Home, "nope")}, "done", "is not a folder"},
				{[]string{"start", "--project", filepath.Join(f.Home, "nope")}, "start", "is not a folder"},
				{[]string{"check", "--project", filepath.Join(f.Home, "nope")}, "check", "is not a folder"},
				{[]string{"volumes", "allow", "/"}, "volumes allow", "always mapped"},
				{[]string{"clean", "--yes", "--dry-run"}, "clean", "can't be used together"},
				{[]string{"undo", "junk"}, "undo", "not a batch id"},
				{[]string{"restore", ""}, "restore", "blank"},
			} {
				errOut := checkUsageErr(t, c.args, c.cmd)
				if !strings.Contains(errOut, c.want) {
					t.Errorf("%q: %q, want %q", c.args, errOut, c.want)
				}
			}
			if len(*calls) != 0 {
				t.Errorf("launchctl ran: %q", *calls)
			}
		})
	}
}

// takesWords are the commands with positional arguments.
var takesWords = map[string]bool{"map": true, "rm": true, "clean": true, "restore": true, "empty": true, "undo": true,
	"start": true, "protect": true, "unprotect": true, "telemetry": true}

// JSON mode and help follow the same reading of the line as the flag parser,
// and a JSON usage error is the same everywhere: JSON on stdout, nothing on
// stderr, exit 2.
func TestArgvJSONAndHelpFollowTheParse(t *testing.T) {
	optOutFixture(t)
	stubAuto(t)
	for _, c := range []struct {
		cmd    []string
		schema string
	}{
		{[]string{"scan"}, "busboy.scan.v1"}, {[]string{"map"}, "busboy.map.v1"}, {[]string{"storage"}, "busboy.storage.v1"},
		{[]string{"volumes"}, "busboy.volumes.v1"}, {[]string{"stats"}, "busboy.stats.v1"}, {[]string{"docker"}, "busboy.docker.v1"},
		{[]string{"paths"}, "busboy.paths.v1"}, {[]string{"history"}, "busboy.history.v1"}, {[]string{"now"}, "busboy.now.v1"},
		{[]string{"review"}, "busboy.review.v1"}, {[]string{"rm"}, "busboy.rm.v1"}, {[]string{"clean"}, "busboy.clean.v1"},
		{[]string{"status"}, "busboy.status.v1"}, {[]string{"restore"}, "busboy.restore.v1"}, {[]string{"empty"}, "busboy.empty.v1"},
		{[]string{"undo"}, "busboy.undo.v1"}, {[]string{"start"}, "busboy.start.v1"}, {[]string{"check"}, "busboy.check.v1"},
		{[]string{"done"}, "busboy.done.v1"}, {[]string{"protect"}, "busboy.protect.v1"}, {[]string{"unprotect"}, "busboy.protect.v1"},
		{[]string{"access"}, "busboy.access.v1"}, {[]string{"auto", "status"}, "busboy.auto.status.v1"},
		{[]string{"auto", "run"}, "busboy.auto.run.v1"}, {[]string{"telemetry"}, "busboy.telemetry.v1"}, {[]string{"report"}, "busboy.report.v1"},
	} {
		with := func(more ...string) []string { return append(append([]string{}, c.cmd...), more...) }
		want := "-bogus" // report too names the bad flag
		checkJSONErr(t, with("--json", "--bogus"), c.schema, want)
		checkJSONErr(t, with("--bogus", "--json"), c.schema, want)
		checkJSONErr(t, with("--json=false", "--json", "--bogus"), c.schema, want)
		// --json then --json=false is text: the error is on stderr only.
		checkUsageErr(t, with("--json", "--json=false", "--bogus"), strings.Join(c.cmd, " "))
		// A --json after "--" is a word, not JSON mode (commands that take
		// no words show it as a stray word, as text).
		if !takesWords[c.cmd[0]] {
			checkUsageErr(t, with("--", "--json"), strings.Join(c.cmd, " "))
		}
	}
	// Flag mistakes on the command line.
	checkJSONErr(t, []string{"scan", "junk", "--roots", "--json"}, "busboy.scan.v1", "flag needs an argument: -roots")
	checkUsageErr(t, []string{"scan", "junk", "--json", "--json=false"}, "scan")
	checkJSONErr(t, []string{"auto", "run", "--json", "--bogus"}, "busboy.auto.run.v1", "-bogus")
	checkJSONErr(t, []string{"scan", "--json", "--bogus"}, "busboy.scan.v1", "-bogus")
	// Usage mistakes found after the flags are read are JSON too.
	checkJSONErr(t, []string{"rm", "--json"}, "busboy.rm.v1", "name what to remove")
	checkJSONErr(t, []string{"rm", "1", "--yes", "--dry-run", "--json"}, "busboy.rm.v1", "can't be used together")
	checkJSONErr(t, []string{"clean", "--yes", "--dry-run", "--json"}, "busboy.clean.v1", "can't be used together")
	checkJSONErr(t, []string{"review", "--tier", "x", "--json"}, "busboy.review.v1", "--tier")
	checkJSONErr(t, []string{"stats", "--price-per-gb", "x", "--json"}, "busboy.stats.v1", `invalid value "x" for flag -price-per-gb`)
	checkJSONErr(t, []string{"telemetry", "maybe", "--json"}, "busboy.telemetry.v1", "unknown choice")
	checkJSONErr(t, []string{"map", "a", "b", "--json"}, "busboy.map.v1", "unexpected")
	checkJSONErr(t, []string{"report", "--json", "x"}, "busboy.report.v1", `unexpected argument "x"`)

	// --h is a flag wherever it is before "--" (never a value), so the flag
	// before it has no value: a usage mistake help does not hide.
	for _, c := range []struct {
		args []string
		flag string
	}{{[]string{"scan", "--roots", "--h"}, "roots"}, {[]string{"scan", "--h", "--roots"}, "roots"}, {[]string{"rm", "--config", "-h"}, "config"}} {
		if errOut := checkUsageErr(t, c.args, c.args[0]); !strings.Contains(errOut, "flag needs an argument: -"+c.flag) {
			t.Errorf("%q: %q", c.args, errOut)
		}
	}
	// After "--" it is a word: --roots has no value, and help isn't printed.
	if errOut := checkUsageErr(t, []string{"scan", "--roots", "--", "--help"}, "scan"); !strings.Contains(errOut, "flag needs an argument: -roots") {
		t.Errorf("scan --roots -- --help: %q", errOut)
	}
	if errOut := checkUsageErr(t, []string{"scan", "--", "--help"}, "scan"); !strings.Contains(errOut, `unexpected argument "--help"`) {
		t.Errorf("scan -- --help: %q", errOut)
	}
	// A value given with "=" is a value, not help or JSON.
	if code, out, errOut := bb(t, "history", "--limit=--json"); code != 2 || out != "" || !strings.Contains(errOut, "invalid value") {
		t.Errorf("history --limit=--json: %d %q %q", code, out, errOut)
	}
}

// "--" ends the flags in every command that takes words: what follows is a
// word even if it starts with "-".
func TestArgvDashDashEndsFlags(t *testing.T) {
	f := optOutFixture(t)
	fakeBatch(t, f.Home, "20000102T000000Z", false)
	// restore: "-x" is the path asked for, not a flag.
	if c, _, e := bb(t, "restore", "--", "-x"); c != 1 || !strings.Contains(e, "-x is not a batch or a held item") {
		t.Errorf("restore -- -x: %d %q", c, e)
	}
	// undo: the id after "--" is the batch.
	if c, _, e := bb(t, "undo", "--", "20000101T000000Z"); c != 1 || !strings.Contains(e, "20000101T000000Z is no longer in holding") {
		t.Errorf("undo -- <absent>: %d %q", c, e)
	}
	// start: the label after "--" is its words.
	if c, out, e := bb(t, "start", "--project", f.Home, "--json", "--", "--keep-open", "-x"); c != 0 || !strings.Contains(out, `"label": "--keep-open -x"`) {
		t.Errorf("start -- label: %d %s %s", c, out, e)
	}
	// done takes no words: "-- --json" is a stray word, as text.
	checkUsageErr(t, []string{"done", "--project", f.Home, "--", "--json"}, "done")
	// rm: --yes after "--" is something to remove, so nothing moves.
	if c, out, e := bb(t, "rm", "--dry-run", "--", "--yes"); c == 0 || strings.Contains(e, "flag") {
		t.Errorf("rm --dry-run -- --yes: %d %q %q", c, out, e)
	}
	// map: the folder after "--" is a folder, not a flag.
	if c, _, e := bb(t, "map", "--no-open", "--", "-nofolder"); c != 2 || strings.Contains(e, "flag provided") {
		t.Errorf("map -- -nofolder: %d %q", c, e)
	}
	if ids := batchIDs(t); len(ids) != 1 {
		t.Errorf("holding changed: %v", ids)
	}
}
