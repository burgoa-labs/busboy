package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
)

// hookReader answers the prompt with answer, after running hook (something
// that happens while the question is open).
type hookReader struct {
	hook   func()
	answer string
	done   bool
}

func (r *hookReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		r.hook()
	}
	if r.answer == "" {
		return 0, os.ErrClosed
	}
	n := copy(p, r.answer)
	r.answer = r.answer[n:]
	return n, nil
}

// empty lists every batch and held item,
// and an interrupted delete that appears while the question is open is not
// on the confirmed list, so it is not finished.
func TestInterruptedDeleteAppearingDuringEmptyIsNotFinished(t *testing.T) {
	f, oldID, newID := holdingFixture(t)
	interactive(t, "")
	late := filepath.Join(clean.HoldingRoot(), ".emptying-20200101T000000Z")
	stdin = &hookReader{answer: "y\n", hook: func() {
		os.MkdirAll(filepath.Join(late, "stuff"), 0o700)
		os.WriteFile(filepath.Join(late, "stuff", "f"), []byte("late"), 0o600)
	}}
	code, out, errb := ttyRun("empty")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	for _, want := range []string{oldID, newID, "~/old-stuff", "~/new-stuff", "Permanently delete everything listed above"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list lacks %q:\n%s", want, out)
		}
	}
	if !exists(late) {
		t.Fatal("an interrupted delete that appeared after the list was finished")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatalf("confirmed batches left: %+v", bs)
	}
	_ = f
}

// Answering no deletes nothing (exit 0); the list was printed first.
func TestEmptyListsThenAsks(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	interactive(t, "n\n")
	code, out, _ := ttyRun("empty", oldID)
	if code != 0 || !strings.Contains(out, "~/old-stuff") || !strings.Contains(out, "Nothing deleted.") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatal("declined empty deleted")
	}
	// --dry-run prints the list and exits 0 without asking.
	code, out, _ = ttyRun("empty", "--dry-run")
	if code != 0 || !strings.Contains(out, "Dry run: nothing deleted") || strings.Contains(out, "[y/N]") {
		t.Fatalf("dry run: %d\n%s", code, out)
	}
}

// A held item replaced by another folder (other inode) is kept and
// reported; its batch stays as an interrupted delete; exit 1.
func TestEmptyKeepsReplacedHeldItem(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	bs, _ := clean.Batches()
	held := bs[0].Items[0].Held
	os.RemoveAll(held)
	os.MkdirAll(held, 0o700)
	os.WriteFile(filepath.Join(held, "blob"), []byte("someone else's"), 0o600)
	code, out, _ := bb(t, "empty", oldID, "--yes", "--json")
	m := decodeEmpty(t, out)
	if code != 1 || len(m.Kept) != 1 || !strings.Contains(m.Kept[0].Why, "replaced") || m.Bytes != 0 {
		t.Fatalf("exit %d %+v", code, m)
	}
	kept := filepath.Join(clean.HoldingRoot(), ".emptying-"+oldID, filepath.Base(held), "blob")
	if b, err := os.ReadFile(kept); err != nil || string(b) != "someone else's" {
		t.Fatalf("replaced item deleted or lost: %v", err)
	}
}

// An item already missing is reported as "already gone", not counted.
func TestEmptyAlreadyGoneNotCounted(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	bs, _ := clean.Batches()
	os.RemoveAll(bs[0].Items[0].Held)
	code, out, _ := bb(t, "empty", oldID, "--yes", "--json")
	var m struct {
		Bytes int64            `json:"bytes"`
		Gone  []clean.KeptItem `json:"already_gone"`
		Del   []string         `json:"deleted"`
	}
	json.Unmarshal([]byte(out), &m)
	if code != 0 || m.Bytes != 0 || len(m.Gone) != 1 || m.Gone[0].Why != "already gone" || len(m.Del) != 1 {
		t.Fatalf("exit %d %s", code, out)
	}
}

// Two busboy runs at once: while one holds the lock (here: the
// test), the other stops with exit 1 and "another busboy is working", in
// text and JSON, and changes nothing.
func TestSecondBusboyStops(t *testing.T) {
	holdingFixture(t)
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, args := range [][]string{{"empty", "--yes"}, {"empty", "--yes", "--json"}, {"undo"}, {"undo", "--json"}, {"restore", "--json"}} {
		code, out, errb := bb(t, args...)
		if code != 1 || !strings.Contains(out+errb, "another busboy is working") {
			t.Fatalf("%v: exit %d %q %q", args, code, out, errb)
		}
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatal("a locked-out run changed holding")
	}
}
