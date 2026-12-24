package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// Busboy, help, --help, -h and "help <cmd>" all show help and exit 0.
func TestHelpAliases(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 {
			t.Fatalf("%v: exit %d (%s)", args, code, errb.String())
		}
		s := out.String()
		for _, want := range []string{"AI coding agents", "Usage: busboy <command> [flags]", "scan", "map", "tree", "storage", "clean", "mcp"} {
			if !strings.Contains(s, want) {
				t.Fatalf("%v: help lacks %q:\n%s", args, want, s)
			}
		}
		if strings.Contains(s, "\x1b[") || strings.Contains(s, "unknown command") {
			t.Fatalf("%v: piped help must be plain:\n%q", args, s)
		}
	}
	for _, args := range [][]string{{"help", "scan"}, {"scan", "--help"}, {"scan", "-h"}, {"map", "--help"}, {"tree", "-h"}, {"storage", "--help"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || !strings.Contains(out.String(), "busboy "+args[0+boolInt(args[0] == "help")]) {
			t.Fatalf("%v: exit %d\n%s%s", args, code, out.String(), errb.String())
		}
	}
	var out, errb bytes.Buffer
	run([]string{"--version"}, &out, &errb)
	if !strings.HasPrefix(out.String(), "busboy ") {
		t.Fatalf("version: %q", out.String())
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// An unknown command gets a friendly message and the closest command.
func TestHelpUnknownSuggests(t *testing.T) {
	for typo, want := range map[string]string{"scna": "busboy scan", "stroage": "busboy storage", "tre": "busboy tree", "mpa": "busboy map"} {
		var out, errb bytes.Buffer
		if code := run([]string{typo}, &out, &errb); code != 2 {
			t.Fatalf("%s: exit %d", typo, code)
		}
		if !strings.Contains(errb.String(), "Did you mean "+want) || !strings.Contains(errb.String(), "busboy help") {
			t.Fatalf("%s: %q", typo, errb.String())
		}
	}
	var out, errb bytes.Buffer
	run([]string{"xyzzyplugh"}, &out, &errb)
	if strings.Contains(errb.String(), "Did you mean") {
		t.Fatalf("no suggestion expected: %q", errb.String())
	}
}

// The brand is lowercase in the page and in CLI output, and the
// Storage tab no longer carries the removed notes.
func TestHelpLowercaseBrandAndQuietStorage(t *testing.T) {
	tpl := diskmap.Template()
	if !strings.Contains(tpl, "<title>busboy map</title>") || !strings.Contains(tpl, "busboy<i>map</i>") {
		t.Fatal("page brand must be lowercase")
	}
	if strings.Contains(strings.ReplaceAll(tpl, "__BUSBOY", ""), "Busboy") {
		t.Fatal("page still says Busboy")
	}
	for _, gone := range []string{"Capacity only", "Measured = read from macOS", "Nothing flagged", "PROTECTED", "tag prot"} {
		if strings.Contains(tpl, gone) {
			t.Fatalf("Storage tab still has %q", gone)
		}
	}
	var out, errb bytes.Buffer
	run(nil, &out, &errb)
	if strings.Contains(out.String(), "Busboy") {
		t.Fatal("help says Busboy")
	}
	o, _ := scanFixture(t)
	if !strings.HasPrefix(o, "busboy scan · ") || strings.Contains(o, "Busboy") {
		t.Fatalf("scan header not lowercase: %q", o[:40])
	}
}

func TestHelpUnprotect(t *testing.T) {
	f := testfix.New(t)
	for _, args := range [][]string{{"help", "unprotect"}, {"unprotect", "--help"}} {
		code, out, errOut := bb(t, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
		}
		for _, want := range []string{"Usage: busboy unprotect <path>...", "Flags:", "--json", "Examples:", "bb unprotect ~/code/app"} {
			if !strings.Contains(out, want) {
				t.Fatalf("%v: help lacks %q", args, want)
			}
		}
	}
	if code, out, _ := bb(t, "help"); code != 0 || !strings.Contains(out, "unprotect") {
		t.Fatal("main help must list unprotect")
	}
	if code, _, errOut := bb(t, "protect", f.Home+"/code"); code != 0 {
		t.Fatalf("protect: %d %s", code, errOut)
	}
	if code, out, errOut := bb(t, "unprotect", f.Home+"/code", "--json"); code != 0 || !strings.Contains(out, `"action": "unprotect"`) {
		t.Fatalf("unprotect: %d %s %s", code, out, errOut)
	}
}

func TestHelpScanOptions(t *testing.T) {
	for cmd, flags := range map[string][]string{
		"scan": {"--lang", "--budget"}, "map": {"--lang", "--budget", "--no-open", "--frame", "--keys"},
		"clean": {"--lang", "--budget", "--override-protection"}, "storage": {"--lang"},
		"now": {"--budget"}, "review": {"--budget"}, "rm": {"--budget", "--override-protection"},
		"tree": {"--budget", "--frame", "--keys"},
	} {
		code, out, _ := bb(t, "help", cmd)
		for _, flag := range flags {
			if code != 0 || !strings.Contains(out, "  "+flag) {
				t.Errorf("help %s omits %s", cmd, flag)
			}
		}
	}
}
