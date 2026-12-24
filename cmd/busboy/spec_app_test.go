package main

import (
	"io"
	"strings"
	"sync"
	"testing"
)

// Input is parsed like a shell; an unfinished quote or a
// trailing backslash is an error shown in the app and nothing runs. "undo \"
// never becomes bare undo.
func TestAppTokenizerRefusesUnfinishedInput(t *testing.T) {
	for _, in := range []string{`undo \`, `rm "a b`, `restore 'x`, `undo --batch \`} {
		if args, _, err := resolveInputErr(in); err == nil || args != nil {
			t.Fatalf("%q -> %v %v, want an error", in, args, err)
		}
	}
	if args, _, err := resolveInputErr(`rm "a b" c\ d`); err != nil || strings.Join(args, "|") != "rm|a b|c d" {
		t.Fatalf("quoted words: %v %v", args, err)
	}
	rec := &recorder{}
	m := newTestApp(t, rec.exec, 100, 30)
	typeKeys(m, `undo \\\r`)
	if rec.last() != "" || !strings.Contains(plain(m), "backslash") || !strings.Contains(plain(m), "Nothing ran") {
		t.Fatalf("undo \\ ran %q:\n%s", rec.last(), plain(m))
	}
	typeKeys(m, `rm "a b\r`)
	if rec.last() != "" || !strings.Contains(plain(m), "unfinished quote") {
		t.Fatalf("unfinished quote ran %q:\n%s", rec.last(), plain(m))
	}
}

// One command at a time: while a command runs, neither
// the command menu nor Enter starts another; the app says so.
func TestAppOneCommandAtATime(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var runs []string
	exec := func(args []string, out, _ io.Writer) int {
		mu.Lock()
		runs = append(runs, strings.Join(args, " "))
		mu.Unlock()
		if args[0] == "status" {
			<-release
		}
		io.WriteString(out, "ran "+strings.Join(args, " ")+"\n")
		return 0
	}
	m := newTestApp(t, exec, 100, 30)
	for _, k := range scriptKeys(`status\r`) {
		m.Update(k)
	}
	if m.run == nil {
		t.Fatal("status should be running")
	}
	// The menu: "/" then Enter picks the first command.
	for _, k := range scriptKeys(`/\r`) {
		m.Update(k)
	}
	if !strings.Contains(plain(m), "a command is running") {
		t.Fatalf("menu while running:\n%s", plain(m))
	}
	// A typed command and Enter: refused out loud, not dropped silently.
	before := strings.Count(plain(m), "a command is running")
	for _, k := range scriptKeys(`now\r`) {
		m.Update(k)
	}
	if strings.Count(plain(m), "a command is running") <= before {
		t.Fatalf("Enter while running said nothing:\n%s", plain(m))
	}
	// A queued command (header scan stopping) also blocks new ones.
	if got := m.submit("history"); got != nil {
		t.Fatal("submit started a second command")
	}
	close(release)
	appPump(m)
	mu.Lock()
	defer mu.Unlock()
	if len(runs) != 1 || runs[0] != "status" {
		t.Fatalf("runs = %v, want only status", runs)
	}
}
