package main

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/testfix"
)

func TestHelpLayoutListsEveryCommand(t *testing.T) {
	var out bytes.Buffer
	printHelp(&out)
	s := out.String()
	if strings.Contains(s, "\x1b[") {
		t.Fatal("piped help must be plain")
	}
	for _, r := range s {
		if r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) {
			t.Fatalf("help should have no emoji, found %q", r)
		}
	}
	for _, want := range []string{"Usage: busboy <command> [flags]", "Everyday:", "Dev sessions:", "Look around:", "Clean up:", "Setup:", "Flags:", "--json", "--version", "-h, --help", "Run 'busboy help <command>' for details."} {
		if !strings.Contains(s, want) {
			t.Fatalf("help lacks %q:\n%s", want, s)
		}
	}
	// Commands appear in the agreed order, aligned, one line each.
	want := []string{}
	for _, g := range helpGroups {
		want = append(want, g.cmds...)
	}
	if len(want) != len(commands) {
		t.Fatalf("help groups list %d commands, commands has %d", len(want), len(commands))
	}
	sec := s[strings.Index(s, "Everyday:"):strings.Index(s, "Flags:")]
	var got []string
	col := -1
	for _, l := range strings.Split(sec, "\n")[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Fields(l)
		if !strings.HasPrefix(l, "  ") { // group heading
			continue
		}
		got = append(got, f[0])
		c := strings.Index(l, f[1])
		if col >= 0 && c != col {
			t.Fatalf("descriptions not aligned:\n%s", sec)
		}
		col = c
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("commands = %v", got)
	}
	if n := strings.Count(s, "\n"); n > 55 { // One line per command, including unprotect, hooks and standby, and the two-line premise.
		t.Fatalf("help should stay short, got %d lines", n)
	}
	if strings.Contains(s, "Before a session") {
		t.Fatal("tips belong in busboy help tips")
	}
	for _, c := range append(want, "tips") {
		var o, e bytes.Buffer
		if code := run([]string{"help", c}, &o, &e); code != 0 {
			t.Fatalf("help %s: exit %d", c, code)
		}
		if c != "tips" && !strings.Contains(o.String(), "Usage: busboy "+c) {
			t.Fatalf("help %s lacks a Usage line:\n%s", c, o.String())
		}
	}
	var o, e bytes.Buffer
	run([]string{"help", "tips"}, &o, &e)
	if !strings.Contains(o.String(), "After a session") || !strings.Contains(o.String(), "busboy clean") {
		t.Fatalf("tips:\n%s", o.String())
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestCleanDryRunNeverMoves(t *testing.T) {
	testfix.New(t) // HOME points at a throwaway fixture
	var out, errb bytes.Buffer
	if code := run([]string{"clean", "--dry-run", "--yes"}, &out, &errb); code != 2 {
		t.Fatalf("--dry-run --yes should be refused, exit %d", code)
	}
}
