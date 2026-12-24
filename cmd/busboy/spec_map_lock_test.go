package main

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// tryLock reports whether another open file can take ~/.busboy/lock now, the
// way a second busboy process would. flock is per open file, so this sees a
// lock this process holds through clean.Hold.
func tryLock(t *testing.T) bool {
	t.Helper()
	os.MkdirAll(clean.Dir(), 0o700)
	f, err := os.OpenFile(clean.LockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return false
		}
		t.Fatal(err)
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return true
}

// The terminal map's typed prompt holds the holding lock
// from the moment it opens until it closes; if another busboy holds it, the
// prompt doesn't open. A wrong phrase is a decline, not an error.
func TestMapPromptHoldsTheLock(t *testing.T) {
	_, m := mapFixture(t)
	v := newTreeView(m)
	v.act = newMapShare(m, true)
	v.act.items = []core.Item{}
	v.frame(100, 30)
	v.sel = tileIndex(t, v, "code")
	v.tiles[v.sel].Verdict = "removable"

	if !tryLock(t) {
		t.Fatal("the lock should be free before the prompt opens")
	}
	v.key("d")
	if v.act.confirm == nil {
		t.Fatalf("d should open the prompt: %q", v.act.msg)
	}
	if tryLock(t) {
		t.Fatal("the lock must be held while the prompt is open")
	}
	v.key("\x1b")
	if v.act.confirm != nil || !tryLock(t) {
		t.Fatal("esc should close the prompt and release the lock")
	}

	// a wrong phrase: a decline, lock released, nothing marked held
	v.key("d")
	for _, r := range "remove 2 items" {
		v.key(string(r))
	}
	v.key("\r")
	if v.act.isErr || !strings.Contains(v.act.msg, "didn't match") || !strings.Contains(v.act.msg, "nothing moved") {
		t.Fatalf("a wrong phrase should be a plain decline: err=%v %q", v.act.isErr, v.act.msg)
	}
	if v.tiles[v.sel].Verdict != "removable" || !tryLock(t) {
		t.Fatal("a declined prompt must move nothing and release the lock")
	}

	// another busboy holds the lock: the prompt doesn't open
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	// clean.Lock in this process is a separate open file, like another busboy
	v.key("d")
	unlock()
	if v.act.confirm != nil || !v.act.isErr || !strings.Contains(v.act.msg, "Another busboy is working") {
		t.Fatalf("a held lock should keep the prompt closed: %q", v.act.msg)
	}
}

// While Hold keeps the lock, the confirmed action's own Lock call shares
// it, and a second process still can't take it until release.
func TestHoldIsSharedInProcessOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	release, err := clean.Hold()
	if err != nil {
		t.Fatal(err)
	}
	inner, err := clean.Lock()
	if err != nil {
		t.Fatalf("Lock under Hold should share it: %v", err)
	}
	inner()
	if tryLock(t) {
		t.Fatal("the inner unlock must not release the held lock")
	}
	release()
	release() // twice is harmless
	if !tryLock(t) {
		t.Fatal("release should free the lock")
	}
}
