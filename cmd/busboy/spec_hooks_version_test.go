package main

import (
	"strings"
	"testing"
)

// Hook migration takes out only busboy's own lifecycle
// commands; unrelated commands that mention busboy, BUSBOY_HOOK=1 or its
// path survive.
func TestHookMigrationMatchesOnlyBusboyCommands(t *testing.T) {
	own := []string{
		hookCommand("start"), hookCommand("done"),
		"bb start --json", "bb done --json", "busboy done --json",
		"BUSBOY_HOOK=1 '/opt/homebrew/bin/bb' start --json",
		"BUSBOY_HOOK=1 /Users/x/go/bin/busboy done --json",
	}
	for _, c := range own {
		if !isBusboyHookCommand(c) {
			t.Errorf("busboy's own hook not recognized: %q", c)
		}
	}
	other := []string{
		"BUSBOY_HOOK=1 ./my-script.sh",
		"echo BUSBOY_HOOK=1",
		exePath() + " status --json",
		"'" + exePath() + "' scan --json",
		"bb start --json && notify-send done",
		"my-tool start --json",
		"bb done --json; rm -rf ~/tmp/x",
		"busboy-wrapper done --json",
	}
	for _, c := range other {
		if isBusboyHookCommand(c) {
			t.Errorf("unrelated command treated as busboy's: %q", c)
		}
	}
	list := []any{map[string]any{"matcher": "", "hooks": []any{
		map[string]any{"type": "command", "command": "BUSBOY_HOOK=1 ./my-script.sh"},
		map[string]any{"type": "command", "command": hookCommand("done")},
	}}}
	kept := withoutBusboy(list)
	if len(kept) != 1 || len(kept[0].(map[string]any)["hooks"].([]any)) != 1 {
		t.Fatalf("migration: %v", kept)
	}
}

// Version --help= and --help=bogus are usage mistakes, not help.
func TestVersionHelpValuesAreChecked(t *testing.T) {
	for _, a := range []string{"--help=", "--help= ", "--help=bogus", "-h=maybe"} {
		code, out, _ := bb(t, "version", a)
		if code != 2 || strings.Contains(out, "Print the version") {
			t.Errorf("version %q: %d %q", a, code, out)
		}
	}
	if code, out, _ := bb(t, "version", "--help"); code != 0 || !strings.Contains(out, "Usage:") {
		t.Errorf("version --help: %d %q", code, out)
	}
}
