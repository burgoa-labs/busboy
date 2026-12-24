package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// Bare bb opens the app only on a terminal; with --no-ui,
// BUSBOY_NO_UI=1 or no terminal it prints help and exits 0.
func TestBareBBWithoutTerminal(t *testing.T) {
	cacheFixture(t)
	called := 0
	oldS := startApp
	startApp = func(io.Writer, io.Writer) int { called++; return 0 }
	t.Cleanup(func() { startApp = oldS })
	out, _ := wantExit(t, 0) // a buffer is not a terminal
	if called != 0 || !strings.Contains(out, "Usage:") {
		t.Fatalf("no terminal: app %d\n%s", called, out)
	}
	out, _ = wantExit(t, 0, "--no-ui")
	if called != 0 || !strings.Contains(out, "Usage:") {
		t.Fatalf("--no-ui: app %d", called)
	}
	t.Setenv("BUSBOY_NO_UI", "1")
	if out, _ = wantExit(t, 0); called != 0 || !strings.Contains(out, "Usage:") {
		t.Fatalf("BUSBOY_NO_UI=1: app %d", called)
	}
	// On a terminal: TestAppNoUI.
}

// Once a full-screen view returns, its key reader reads nothing
// more, so the next keys reach the app (here: whoever reads the input next).
func TestViewKeyReaderStops(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	keys := make(chan string)
	errs := make(chan error, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { readKeysUntil(r, stop, keys, errs); close(done) }()
	w.Write([]byte("q"))
	select {
	case k := <-keys:
		if k != "q" {
			t.Fatalf("key %q", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the view never got its key")
	}
	close(stop) // the view returned
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the key reader is still running after the view returned")
	}
	w.Write([]byte("y\n"))
	buf := make([]byte, 8)
	n, _ := r.Read(buf)
	if string(buf[:n]) != "y\n" {
		t.Fatalf("the app's answer went to the old view: got %q", buf[:n])
	}
}

// A command run in the app follows its own spec: the same run as the
// shell, with its refusals and exit codes (here rm without --review,
// and a usage mistake).
func TestAppRunsCommandsAsTheShell(t *testing.T) {
	cacheFixture(t)
	codes := []int{}
	exec := func(args []string, out, errw io.Writer) int {
		c := run(args, out, errw)
		codes = append(codes, c)
		return c
	}
	m := newTestApp(t, exec, 120, 40)
	typeKeys(m, `rm 1\r`)
	appWait(t, m, func() bool { return len(codes) == 1 })
	if codes[0] != 2 || !strings.Contains(plain(m), "--review") {
		t.Fatalf("rm 1 in the app: exit %v\n%s", codes, plain(m))
	}
	typeKeys(m, `empty --older 0d\r`)
	appWait(t, m, func() bool { return len(codes) == 2 })
	if codes[1] != 2 {
		t.Fatalf("empty --older 0d in the app: exit %v\n%s", codes, plain(m))
	}
}

func appWait(t *testing.T, m *appModel, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		appPump(m)
		if ok() && m.run == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("app command did not finish:\n%s", plain(m))
}
