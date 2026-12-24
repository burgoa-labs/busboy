package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
)

// A malformed, empty, zero or negative --older is a usage mistake
// (exit 2) that deletes nothing, never "no age filter". Real batches sit in
// holding under the test's temporary HOME; every one is still there after.
func TestStrictEmptyOlderNeverEmptiesHolding(t *testing.T) {
	optOutFixture(t)
	t.Chdir(t.TempDir())
	ids := []string{"20000101T000000Z", "20000102T000000Z", "20000103T000000Z"}
	for _, id := range ids {
		fakeBatch(t, os.Getenv("HOME"), id, false)
	}
	stillThere := func(args []string) {
		t.Helper()
		got := batchIDs(t)
		if strings.Join(got, ",") != strings.Join(ids, ",") {
			t.Fatalf("%q emptied batches: left %v, want %v", args, got, ids)
		}
		for _, id := range ids {
			if _, err := os.Stat(filepath.Join(clean.HoldingRoot(), id, "item")); err != nil {
				t.Fatalf("%q: item of %s gone: %v", args, id, err)
			}
		}
	}
	for _, v := range []string{"0oopsd", "", "0", "0d", "0s", "0w", "-1d", "-1m", "NaNd", "Infd", "1e3d", "7d junk", " 7d", "7", "d", "1x", "+1d", "0x1p3d"} {
		args := []string{"empty", "--older=" + v, "--yes"}
		errOut := checkUsageErr(t, args, "empty")
		if !strings.Contains(errOut, "for flag -older") {
			t.Errorf("%q: %q does not name --older", args, errOut)
		}
		stillThere(args)
		checkJSONErr(t, append(args, "--json"), "busboy.empty.v1", "for flag -older")
		stillThere(args)
	}
	// As its own word too, and as the empty word.
	checkUsageErr(t, []string{"empty", "--older", "0oopsd", "--yes"}, "empty")
	checkUsageErr(t, []string{"empty", "--older", "", "--yes"}, "empty")
	checkUsageErr(t, []string{"empty", ids[0], "--older", "", "--yes"}, "empty")
	stillThere([]string{"empty", "--older", "..."})

	// A good age still empties exactly what is older than it.
	if c, out, e := bb(t, "empty", "--older=1h", "--yes"); c != 0 {
		t.Fatalf("empty --older=1h --yes: %d %s %s", c, out, e)
	}
	if got := batchIDs(t); len(got) != 0 {
		t.Fatalf("empty --older=1h left %v", got)
	}
}

func TestStrictParseAge(t *testing.T) {
	for _, s := range []string{"0oopsd", "0", "0d", "-1d", "NaNd", "Infd", "1e400d", "1e3d", "7d ", "+1d", "1.5", "1x"} {
		if d, err := clean.ParseAge(s); err == nil {
			t.Errorf("ParseAge(%q) = %v, want an error", s, d)
		}
	}
	for _, s := range []string{"7d", "1.5w", ".5d", "12h", "30m", "1h30m"} {
		if d, err := clean.ParseAge(s); err != nil || d <= 0 {
			t.Errorf("ParseAge(%q) = %v %v", s, d, err)
		}
	}
}

// Named batches are checked against holding before anything is
// deleted, even an interrupted empty's leftovers; what was deleted is
// reported in full.
func TestStrictEmptyChecksIDsBeforeDeleting(t *testing.T) {
	f := optOutFixture(t)
	root := clean.HoldingRoot()
	pending := filepath.Join(root, ".emptying-20000101T000000Z")
	fakeBatch(t, f.Home, "20000101T000000Z", false)
	if err := os.Rename(filepath.Join(root, "20000101T000000Z"), pending); err != nil {
		t.Fatal(err)
	}
	fakeBatch(t, f.Home, "20000105T000000Z", false)
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	// A well-formed id that isn't in holding: exit 1, the interrupted empty
	// is not finished, and the message saying nothing was deleted is true.
	c, out, e := bb(t, "empty", "20991231T000000Z", "--yes")
	if c != 1 || !strings.Contains(e, "nothing deleted") || strings.Contains(e, "Finished deleting") || out != "" {
		t.Fatalf("empty <missing> --yes: %d %q %q", c, out, e)
	}
	c, out, e = bb(t, "empty", "20000105T000000Z", "20991231T000000Z", "--yes", "--json")
	if c != 1 || strings.Contains(e, "nothing deleted") || !strings.Contains(out, "nothing deleted") {
		t.Fatalf("empty <held> <missing> --json: %d %q %q", c, out, e)
	}
	if !exists(pending) || len(batchIDs(t)) != 1 {
		t.Fatal("a refused empty deleted something")
	}
	// Without --yes (not at a terminal) it is a usage mistake: nothing is
	// deleted, the interrupted one included.
	// (Without --json, the interrupted empty is noted on stderr while it waits.)
	// The list (both batches) is printed, then refused with exit 2.
	if c, out, e := bb(t, "empty", "--json"); c != 2 || !strings.Contains(out, "pass --yes") || !strings.Contains(out, "20000101T000000Z") || e != "" {
		t.Fatalf("empty --json: %d %q %q", c, out, e)
	}
	if c, out, e := bb(t, "empty"); c != 2 || !strings.Contains(out, "20000105T000000Z") || !strings.Contains(out, "interrupted delete") || !strings.Contains(e, "pass --yes") {
		t.Fatalf("empty: %d %q %q", c, out, e)
	}
	if !exists(pending) || len(batchIDs(t)) != 1 {
		t.Fatal("empty without --yes deleted something")
	}
	// With --yes: the held batch and the interrupted one, both reported.
	c, out, e = bb(t, "empty", "--yes", "--json")
	var m struct {
		Deleted  []string `json:"deleted"`
		Finished []string `json:"finished_interrupted"`
	}
	if json.Unmarshal([]byte(out), &m) != nil || c != 0 ||
		strings.Join(m.Deleted, ",") != "20000105T000000Z" || strings.Join(m.Finished, ",") != "20000101T000000Z" {
		t.Fatalf("empty --yes --json: %d %s %q", c, out, e)
	}
	if exists(pending) || len(batchIDs(t)) != 0 {
		t.Fatal("empty --yes left something")
	}
}

// An explicitly empty value is a usage mistake for every value flag
// of every command, as --flag=, --flag "" and --flag ”.
func TestStrictEmptyFlagValues(t *testing.T) {
	optOutFixture(t)
	t.Chdir(t.TempDir())
	cases := []struct {
		cmd   []string
		flags []string
	}{
		{[]string{"scan"}, []string{"roots", "config", "lang", "budget"}},
		{[]string{"clean"}, []string{"roots", "config", "lang", "budget"}},
		{[]string{"now"}, []string{"roots", "config", "budget"}},
		{[]string{"review"}, []string{"category", "tier", "roots", "config", "budget"}},
		{[]string{"rm", "1"}, []string{"roots", "config", "budget"}},
		{[]string{"quick"}, []string{"roots", "config"}},
		{[]string{"undo"}, []string{"batch"}},
		{[]string{"empty"}, []string{"older"}},
		{[]string{"start"}, []string{"project", "config"}},
		{[]string{"check"}, []string{"project"}},
		{[]string{"done"}, []string{"project"}},
		{[]string{"map"}, []string{"depth", "out", "png", "html", "frame", "keys", "budget", "config", "roots", "lang"}},
		{[]string{"tree"}, []string{"rows", "frame", "keys", "budget"}},
		{[]string{"storage"}, []string{"config", "lang"}},
		{[]string{"stats"}, []string{"html", "png", "price-per-gb"}},
		{[]string{"history"}, []string{"limit"}},
		{[]string{"docker"}, []string{"timeout"}},
		{[]string{"paths"}, []string{"config"}},
		{[]string{"auto", "on"}, []string{"time"}},
	}
	for _, c := range cases {
		name := strings.Join(c.cmd, " ")
		if c.cmd[0] == "rm" {
			name = "rm"
		}
		for _, fl := range c.flags {
			for _, form := range [][]string{{"--" + fl + "="}, {"--" + fl, ""}, {"-" + fl + "="}} {
				args := append(append([]string{}, c.cmd...), form...)
				if c.cmd[0] == "auto" {
					args = append(args, "--dry-run")
				}
				errOut := checkUsageErr(t, args, name)
				if !strings.Contains(errOut, `invalid value "" for flag -`+fl+": blank value") {
					t.Errorf("%q: %q", args, errOut)
				}
			}
		}
	}
	// Flag mistakes, with JSON too.
	checkJSONErr(t, []string{"done", "--project=", "--json"}, "busboy.done.v1", `invalid value "" for flag -project`)
	checkJSONErr(t, []string{"check", "--project", "", "--json"}, "busboy.check.v1", `invalid value "" for flag -project`)
	if _, err := os.Stat(autoPlistPath()); err == nil {
		t.Fatal("auto on --time= wrote the LaunchAgent")
	}
}

// Numbers and durations are read strictly: trailing junk, negative counts,
// negative durations, a zero duration where 0 means nothing (--budget 0 is
// allowed: see TestZeroValuesKeepTheirMeaning), NaN and infinity are usage
// mistakes that name the flag and the value.
func TestStrictNumberAndFormatValues(t *testing.T) {
	optOutFixture(t)
	t.Chdir(t.TempDir())
	for _, c := range []struct {
		args []string
		cmd  string
		want string
	}{
		{[]string{"scan", "--budget=0oops"}, "scan", `invalid value "0oops" for flag -budget`},
		{[]string{"scan", "--budget=-5s"}, "scan", `invalid value "-5s" for flag -budget`},
		{[]string{"scan", "--budget", "-5"}, "scan", `invalid value "-5" for flag -budget`},
		{[]string{"scan", "--budget=10sx"}, "scan", `invalid value "10sx" for flag -budget`},
		{[]string{"map", "--depth=-1"}, "map", `invalid value "-1" for flag -depth: must be 1 or more`},
		{[]string{"map", "--depth=0"}, "map", `invalid value "0" for flag -depth: must be 1 or more`},
		{[]string{"map", "--depth=3x"}, "map", `invalid value "3x" for flag -depth`},
		{[]string{"map", "--frame=12x3junk"}, "map", `invalid value "12x3junk" for flag -frame: use WxH`},
		{[]string{"map", "--frame=0x10"}, "map", `invalid value "0x10" for flag -frame`},
		{[]string{"tree", "--frame=+12x30"}, "tree", `invalid value "+12x30" for flag -frame`},
		{[]string{"tree", "--rows", "-3"}, "tree", `invalid value "-3" for flag -rows: must not be negative`},
		{[]string{"history", "--limit=1e3"}, "history", `invalid value "1e3" for flag -limit`},
		{[]string{"docker", "--timeout=0s"}, "docker", `invalid value "0s" for flag -timeout`},
		{[]string{"stats", "--price-per-gb=NaN"}, "stats", `invalid value "NaN" for flag -price-per-gb`},
		{[]string{"stats", "--price-per-gb=Inf"}, "stats", `invalid value "Inf" for flag -price-per-gb`},
		{[]string{"stats", "--price-per-gb=0.02x"}, "stats", `invalid value "0.02x" for flag -price-per-gb`},
		{[]string{"auto", "on", "--time=+9:30", "--dry-run"}, "auto on", `invalid value "+9:30" for flag -time`},
		{[]string{"auto", "on", "--time=9:30pm", "--dry-run"}, "auto on", `invalid value "9:30pm" for flag -time`},
		{[]string{"auto", "on", "--time=24:00", "--dry-run"}, "auto on", `invalid value "24:00" for flag -time`},
		{[]string{"--app-frame", "+100x30", "--no-scan"}, "--app-frame", `bad size "+100x30"`},
	} {
		if errOut := checkUsageErr(t, c.args, c.cmd); !strings.Contains(errOut, c.want) {
			t.Errorf("%q: %q, want %q", c.args, errOut, c.want)
		}
	}
	checkJSONErr(t, []string{"scan", "--budget=0oops", "--json"}, "busboy.scan.v1", `invalid value "0oops" for flag -budget`)
	checkJSONErr(t, []string{"map", "--depth=-1", "--json"}, "busboy.map.v1", `invalid value "-1" for flag -depth`)
	// Good values still work: 0 is "all" for --limit, a real time for --time.
	if c, _, e := bb(t, "history", "--limit", "0"); c != 0 {
		t.Errorf("history --limit 0: %d %s", c, e)
	}
	if c, out, e := bb(t, "auto", "on", "--time", "09:30", "--dry-run"); c != 0 || !strings.Contains(out, "<integer>9</integer>") {
		t.Errorf("auto on --time 09:30 --dry-run: %d %s %s", c, out, e)
	}
}

// With --json every usage mistake is the command's JSON error on
// stdout, nothing on stderr, exit 2.
func TestStrictJSONUsageErrors(t *testing.T) {
	f := optOutFixture(t)
	t.Chdir(t.TempDir())
	checkJSONErr(t, []string{"clean", filepath.Join(f.Home, "no-such-thing"), "--json"}, "busboy.clean.v1", "is not in the scan results")
	checkJSONErr(t, []string{"map", filepath.Join(f.Home, "no-such-folder"), "--json"}, "busboy.map.v1", "no-such-folder")
	checkJSONErr(t, []string{"protect", "--json"}, "busboy.protect.v1", "give a path")
	checkJSONErr(t, []string{"unprotect", "--json"}, "busboy.protect.v1", "give a path")
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("roots: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ cmd, schema string }{
		{"scan", "busboy.scan.v1"}, {"clean", "busboy.clean.v1"}, {"map", "busboy.map.v1"}, {"storage", "busboy.storage.v1"}, {"paths", "busboy.paths.v1"},
	} {
		checkJSONErr(t, []string{c.cmd, "--config", bad, "--json"}, c.schema, "config error")
	}
	// Without --json they stay text on stderr.
	if c, out, e := bb(t, "map", filepath.Join(f.Home, "no-such-folder")); c != 2 || out != "" || !strings.Contains(e, "no-such-folder") {
		t.Errorf("map <missing>: %d %q %q", c, out, e)
	}
	checkUsageErr(t, []string{"protect"}, "protect")
}

// --help does not hide a mistake before it; a negative number is a value,
// "-1file" is not.
func TestStrictHelpAndNegativeValues(t *testing.T) {
	optOutFixture(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"auto", "run", "--bogus", "--help"}, {"scan", "--bogus", "-h"}, {"empty", "--older=0oopsd", "--help"}} {
		checkUsageErr(t, args, strings.Join(args[:len(args)-2], " "))
	}
	checkJSONErr(t, []string{"auto", "run", "--json", "--bogus", "--help"}, "busboy.auto.run.v1", "-bogus")
	// A mistake after the help flag is a mistake too.
	checkUsageErr(t, []string{"auto", "run", "--help", "--bogus"}, "auto run")
	for _, args := range [][]string{{"scan", "--help"}, {"map", "--depth", "2", "--help"}, {"empty", "--help"}} {
		if c, out, e := bb(t, args...); c != 0 || !strings.Contains(out, "Usage:") || e != "" {
			t.Errorf("%q: %d %q %q", args, c, out, e)
		}
	}
	if errOut := checkUsageErr(t, []string{"scan", "--roots", "-1file"}, "scan"); !strings.Contains(errOut, "flag needs an argument: -roots") {
		t.Errorf("scan --roots -1file: %q", errOut)
	}
	for w, want := range map[string]bool{"-1": true, "-0.5": true, "-.5": true, "-1e3": true, "-1.": true, "-": true, "x": true,
		"-1file": false, "-1x2": false, "-e1": false, "-.": false, "--1": false, "-1-": false, "--": false, "-x": false} {
		if got := isValueWord(w); got != want {
			t.Errorf("isValueWord(%q) = %v, want %v", w, got, want)
		}
	}
}
