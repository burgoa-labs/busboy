package main

import (
	"strings"
	"testing"
)

// Every listed blank operand or flag value is a usage error (exit
// 2) that says the value is blank, and nothing runs.
func TestBlankValuesRejected(t *testing.T) {
	optOutFixture(t)
	for _, args := range [][]string{
		{"rm", ""}, {"rm", "  "}, {"clean", ""}, {"undo", ""}, {"undo", "--batch", ""}, {"restore", ""},
		{"map", ""}, {"map", "--out", ""}, {"map", "--png", ""}, {"map", "--html", ""}, {"tree", ""},
		{"volumes", "allow", ""}, {"volumes", "deny", ""}, {"protect", ""}, {"unprotect", ""},
		{"start", ""}, {"start", "--project", ""}, {"check", "--project", ""}, {"done", "--project", ""},
		{"scan", "--roots", ""}, {"scan", "--config", ""}, {"review", "--category", ""},
		{"stats", "--png", ""}, {"stats", "--html", ""}, {"auto", "on", "--time", ""},
		{"empty", ""}, {"quick", "--roots", ""}, {"clean", "--config", " "},
	} {
		code, out, e := bb(t, args...)
		if code != 2 || !strings.Contains(strings.ToLower(out+e), "blank") {
			t.Errorf("%q: exit %d, out %q, err %q", args, code, out, e)
		}
	}
}

// A usage mistake anywhere on a line that asks for help is
// reported (exit 2, naming the bad word or flag); otherwise help, exit 0.
// --json with --help prints text help.
func TestHelpNeverHidesUsageError(t *testing.T) {
	optOutFixture(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "junk", "--help"}, `unexpected argument "junk"`},
		{[]string{"status", "--help", "junk"}, `unexpected argument "junk"`},
		{[]string{"scan", "stray", "--help"}, `unexpected argument "stray"`},
		{[]string{"scan", "--roots", "--help"}, "flag needs an argument: -roots"},
		{[]string{"empty", "--older", "--help"}, "flag needs an argument: -older"},
		{[]string{"auto", "run", "--bogus", "--help"}, "-bogus"},
		{[]string{"auto", "bogus", "--help"}, `"bogus"`},
		{[]string{"restore", "a", "b", "-h"}, `unexpected argument "b"`},
		{[]string{"rm", "", "--help"}, "blank"},
		{[]string{"map", "--depth", "x", "--help"}, "-depth"},
	} {
		code, out, e := bb(t, c.args...)
		if code != 2 || out != "" || !strings.Contains(e, c.want) || !strings.HasPrefix(e, prog()+" ") {
			t.Errorf("%q: exit %d, out %q, err %q", c.args, code, out, e)
		}
	}
	for _, args := range [][]string{{"scan", "--help"}, {"scan", "--json", "--help"}, {"rm", "a", "b", "--help"}, {"auto", "run", "-h"}, {"help", "scan"}} {
		code, out, _ := bb(t, args...)
		if code != 0 || strings.HasPrefix(strings.TrimSpace(out), "{") || out == "" {
			t.Errorf("%q: exit %d, %q", args, code, out)
		}
	}
}

// The operand limits help uses (maxOperands) are the commands' own: one
// operand too many is a usage error without --help too.
func TestOperandLimitsMatchCommands(t *testing.T) {
	optOutFixture(t)
	for name, max := range maxOperands {
		args := strings.Fields(name)
		if strings.HasSuffix(name, " install") {
			args = []string{strings.TrimSuffix(name, " install"), "install"}
		}
		for i := 0; i <= max; i++ {
			args = append(args, "/nonexistent/x")
		}
		if code, _, _ := bb(t, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

// A root list with an empty entry or a broken glob is a usage
// error naming the entry, in text and JSON; nothing is dropped silently.
func TestMalformedRootLists(t *testing.T) {
	optOutFixture(t)
	for _, c := range []struct {
		val, want string
	}{
		{",a", "entry 1 of the root list is empty"},
		{"a,,b", "entry 2 of the root list is empty"},
		{"a, ", "entry 2 of the root list is empty"},
		{"~/code,[x", `root "[x" is not a valid pattern`},
	} {
		for _, cmd := range []string{"scan", "review", "clean", "rm", "quick", "now", "map"} {
			args := []string{cmd, "--roots=" + c.val}
			if cmd == "rm" {
				args = append(args, "x")
			}
			if errOut := checkUsageErr(t, args, cmd); !strings.Contains(errOut, c.want) {
				t.Errorf("%q: %q, want %q", args, errOut, c.want)
			}
		}
		checkJSONErr(t, []string{"scan", "--roots=" + c.val, "--json"}, "busboy.scan.v1", c.want)
	}
}
