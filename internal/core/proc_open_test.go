package core

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A process with a file open inside a folder uses that
// folder, wherever its working directory is.
func TestParseLsofOpenFiles(t *testing.T) {
	out := "p40\ncPreview\nR1\nfcwd\ntDIR\nn/\nfrtd\ntDIR\nn/\nftxt\ntREG\nn/Applications/Preview.app/Contents/MacOS/Preview\n" +
		"f3r\ntREG\nn/Users/x/notes/cache/page.pdf\nf4u\ntIPv4\nn127.0.0.1:5000\nf5\ntDIR\nn/Users/x/data/dir\nf6r\ntPIPE\nn->0x1\n" +
		"p41\nczsh\nR1\nfcwd\ntDIR\nn/Users/x/work\n"
	ps := ParseLsof(out)
	if len(ps) != 2 || ps[0].Cwd != "/" || ps[1].Cwd != "/Users/x/work" {
		t.Fatalf("parsed %+v", ps)
	}
	want := []string{"/Applications/Preview.app/Contents/MacOS/Preview", "/Users/x/data/dir", "/Users/x/notes/cache/page.pdf"}
	if len(ps[0].Open) != len(want) {
		t.Fatalf("open = %q; want %q", ps[0].Open, want)
	}
	for i := range want {
		if ps[0].Open[i] != want[i] {
			t.Fatalf("open = %q; want %q", ps[0].Open, want)
		}
	}
	for _, c := range []struct {
		path string
		in   bool
	}{
		{"/Users/x/notes/cache", true},
		{"/Users/x/notes", true},
		{"/Users/x/notes/cache/page.pdf", true},
		{"/Users/x/data/dir", true},
		{"/Users/x/notes/cache2", false},
		{"/Users/x/notes/cach", false},
		{"/Users/x/work", false},
	} {
		if got := len(ProcsUnder(ps[:1], c.path)) == 1; got != c.in {
			t.Errorf("ProcsUnder(%q) = %v; want %v", c.path, got, c.in)
		}
	}
	// The working-directory check alone does not see open files.
	if len(ProcsWorkingIn(ps, "/Users/x/notes")) != 0 || len(ProcsWorkingIn(ps, "/Users/x/work")) != 1 {
		t.Error("ProcsWorkingIn")
	}
	// A Proc built by hand, unsorted.
	p := Proc{PID: 1, Open: []string{"/z/b", "/a/x/y"}}
	if !p.HasOpenWithin("/a/x") || p.HasOpenWithin("/a/xx") {
		t.Error("hand-built Open")
	}
}

// A named pipe among the items never blocks the in-use check: the case
// probe opens only folders, and only when a name matches with case ignored.
func TestOpenCheckNeverOpensAFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no mkfifo:", err)
	}
	done := make(chan bool, 1)
	go func() {
		p := Proc{PID: 1, Open: []string{strings.ToUpper(fifo) + "/x"}}
		p.setOpen(p.Open)
		_ = p.HasOpenWithin(fifo)
		_ = CaseInsensitive(fifo)
		_ = TrueCase(fifo)
		done <- true
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-use check blocked opening a named pipe")
	}
}
