//go:build darwin

package main

// Real-process terminal tests: bb runs with a real pseudo-terminal as stdin
// (and, for text, as stdout), so isatty is true exactly as for a person.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY opens a pseudo-terminal pair: master for the test, slave for bb.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	fd := m.Fd()
	if err := unix.IoctlSetInt(int(fd), unix.TIOCPTYGRANT, 0); err != nil {
		t.Skipf("grantpt: %v", err)
	}
	if err := unix.IoctlSetInt(int(fd), unix.TIOCPTYUNLK, 0); err != nil {
		t.Skipf("unlockpt: %v", err)
	}
	var name [128]byte
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, fd, unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		t.Skipf("ptsname: %v", e)
	}
	s, err := os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open the terminal: %v", err)
	}
	t.Cleanup(func() { m.Close(); s.Close() })
	return m, s
}

// bbPTY runs bb with the terminal as stdin (and as stdout when ttyOut), the
// answer already typed. It returns the exit code, stdout (the terminal's
// output when ttyOut) and stderr.
func (w *procWorld) bbPTY(answer string, ttyOut bool, args ...string) (int, string, string) {
	w.t.Helper()
	m, s := openPTY(w.t)
	c := w.cmd("", args...)
	var out, errb bytes.Buffer
	c.Stdin, c.Stderr = s, &errb
	c.Stdout = &out
	if ttyOut {
		c.Stdout = s
	}
	if _, err := m.Write([]byte(answer)); err != nil {
		w.t.Fatal(err)
	}
	termOut := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		_, _ = io.Copy(&b, m)
		termOut <- b.String()
	}()
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		_ = c.Process.Kill()
		w.t.Fatalf("bb %v hung at the terminal", args)
	}
	s.Close()
	m.Close()
	code := exitCode(w.t, err)
	if ttyOut {
		select {
		case o := <-termOut:
			return code, o, errb.String()
		case <-time.After(5 * time.Second):
			return code, "", errb.String()
		}
	}
	return code, out.String(), errb.String()
}

// With --json at a real terminal and no --yes,
// rm, quick, empty and clean never ask (a "y" already typed is never read):
// they refuse with exit 2, the plan is in the one valid JSON object, and
// nothing moves or is deleted. With --yes the JSON is valid and it acts.
func TestProcJSONAtTerminalNeedsYes(t *testing.T) {
	w := newProcWorld(t)
	dir := filepath.Dir(w.write("notes/old-export/a.txt", "hello"))
	yarn := filepath.Dir(w.write(".cache/yarn/a", strings.Repeat("y", 4096)))
	old := time.Now().Add(-60 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(yarn, "a"), old, old)
	_ = os.Chtimes(yarn, old, old)
	for _, args := range [][]string{{"rm", dir, "--json"}, {"quick", "--json"}, {"clean", "--json"}} {
		code, out, errb := w.bbPTY("y\n", false, args...)
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%v: stdout is not one JSON object: %v\n%s\n%s", args, err, out, errb)
		}
		if code != 2 || m["ok"] != false || m["error"] != notConfirmedMsg || strings.Contains(errb, "[y/N]") || strings.Contains(errb, "type") {
			t.Fatalf("%v at a terminal without --yes: want exit 2 and no question, got %d\n%s\n%s", args, code, out, errb)
		}
		if !pexists(dir) || !pexists(yarn) {
			t.Fatalf("%v moved something without --yes", args)
		}
	}
	code, out, errb := w.bbPTY("y\n", false, "rm", dir, "--json")
	var plan struct {
		Items []struct {
			Path   string `json:"path"`
			Chosen bool   `json:"chosen"`
			Size   int64  `json:"size_bytes"`
		} `json:"items"`
	}
	_ = json.Unmarshal([]byte(out), &plan)
	if code != 2 || len(plan.Items) != 1 || plan.Items[0].Path != dir || !plan.Items[0].Chosen || plan.Items[0].Size == 0 {
		t.Fatalf("rm JSON refusal should carry the plan: %d\n%s\n%s", code, out, errb)
	}
	// With --yes: valid JSON and it moves.
	code, out, errb = w.bbPTY("", false, "rm", dir, "--json", "--yes")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || code != 0 || m["ok"] != true || pexists(dir) {
		t.Fatalf("rm --json --yes: %d\n%s\n%s", code, out, errb)
	}
	// empty: refuses without --yes, deletes nothing; with --yes it deletes.
	code, out, errb = w.bbPTY("y\n", false, "empty", "--json")
	m = nil
	if json.Unmarshal([]byte(out), &m) != nil || code != 2 || m["ok"] != false || !strings.Contains(out, "old-export") {
		t.Fatalf("empty --json at a terminal: %d\n%s\n%s", code, out, errb)
	}
	if code, out, _ := w.bb("status"); code != 0 || !strings.Contains(out, "old-export") {
		t.Fatalf("empty deleted without --yes: %d\n%s", code, out)
	}
	code, out, errb = w.bbPTY("", false, "empty", "--json", "--yes")
	m = nil
	if json.Unmarshal([]byte(out), &m) != nil || code != 0 || m["ok"] != true {
		t.Fatalf("empty --json --yes: %d\n%s\n%s", code, out, errb)
	}
}

// In text at a real terminal, the itemized plan (path, size and the
// chosen note) is shown before the question, and a "n" moves nothing.
func TestProcRmTextAtTerminalShowsPlanBeforeAsking(t *testing.T) {
	w := newProcWorld(t)
	dir := filepath.Dir(w.write("notes/old-export/a.txt", "hello"))
	code, out, errb := w.bbPTY("n\n", true, "rm", dir)
	plan := strings.Index(out, "old-export (")
	note := strings.Index(out, "busboy didn't flag this; you are choosing it.")
	q := strings.Index(out, "[y/N]")
	if code != 0 || plan < 0 || note < 0 || q < 0 || plan > q || note > q {
		t.Fatalf("want the plan, then the question, exit 0: %d\n%s\n%s", code, out, errb)
	}
	if !pexists(dir) {
		t.Fatal("moved after no")
	}
	code, out, errb = w.bbPTY("y\n", true, "rm", dir)
	if code != 0 || pexists(dir) || strings.Index(out, "old-export (") > strings.Index(out, "[y/N]") {
		t.Fatalf("yes at the terminal: %d\n%s\n%s", code, out, errb)
	}
}
