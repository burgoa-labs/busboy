package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/session"
)

// pinWhileReading adds a pin the first time the prompt reads its answer,
// like a pin made in another terminal while the prompt is open.
type pinWhileReading struct {
	t      *testing.T
	path   string
	answer *strings.Reader
	pinned bool
}

func (r *pinWhileReading) Read(b []byte) (int, error) {
	if !r.pinned {
		r.pinned = true
		if _, err := guard.PinPath(r.path); err != nil {
			r.t.Fatal(err)
		}
	}
	return r.answer.Read(b)
}

// The override takes its baseline before the prompt, so a
// pin added while the prompt is open is not overridden by the answer.
func TestOverrideBaselineTakenBeforePrompt(t *testing.T) {
	home := core.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	p := filepath.Join(home, "code", "cache")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	old := stdin
	defer func() { stdin = old }()
	stdin = &pinWhileReading{t: t, path: p, answer: strings.NewReader(p + "\n")}
	ov := overrides{}
	it := core.Item{Path: p}
	ok, err := ov.ask(io.Discard, it)
	if err != nil || !ok {
		t.Fatalf("ask: %v %v", ok, err)
	}
	why, err := protectedNow(ov)(it)
	if err != nil {
		t.Fatal(err)
	}
	if why == "" {
		t.Fatal("a pin added while the prompt was open was overridden")
	}
}

// replaceWhileReading runs swap the first time the prompt reads its answer:
// a protection replaced by one with the same reason text while the prompt is
// open (an unpin and re-pin, or a session restarted with the same id).
type replaceWhileReading struct {
	swap   func()
	answer *strings.Reader
	done   bool
}

func (r *replaceWhileReading) Read(b []byte) (int, error) {
	if !r.done {
		r.done = true
		r.swap()
	}
	return r.answer.Read(b)
}

// The override covers the protections it showed by
// identity, never by reason text. A pin removed and added again at the same
// path, and a session restarted with the same id, during the prompt still
// stop the item.
func TestOverrideBaselineComparesIdentityNotReason(t *testing.T) {
	home := core.Canonical(t.TempDir())
	t.Setenv("HOME", home)
	p := filepath.Join(home, "code", "cache")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	old := stdin
	defer func() { stdin = old }()
	it := core.Item{Path: p}

	// The pin shown, then replaced by a new pin with the same reason.
	if _, err := guard.PinPath(p); err != nil {
		t.Fatal(err)
	}
	stdin = &replaceWhileReading{answer: strings.NewReader(p + "\n"), swap: func() {
		if _, _, err := guard.Unpin(p); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
		if _, err := guard.PinPath(p); err != nil {
			t.Fatal(err)
		}
	}}
	ov := overrides{}
	if ok, err := ov.ask(io.Discard, it); err != nil || !ok {
		t.Fatalf("ask: %v %v", ok, err)
	}
	if why, err := protectedNow(ov)(it); err != nil || why == "" {
		t.Fatalf("a re-pinned path was overridden by the old answer: %q %v", why, err)
	}
	// Unchanged, the same answer does override the pin it showed.
	ov = overrides{}
	stdin = strings.NewReader(p + "\n")
	if ok, err := ov.ask(io.Discard, it); err != nil || !ok {
		t.Fatalf("ask: %v %v", ok, err)
	}
	if why, err := protectedNow(ov)(it); err != nil || why != "" {
		t.Fatalf("the pin that was shown was not overridden: %q %v", why, err)
	}
	if _, _, err := guard.Unpin(p); err != nil {
		t.Fatal(err)
	}

	// A session restarted with the same id while the prompt is open.
	s := session.Session{ID: "cc-same", Project: filepath.Join(home, "code"), Started: time.Now().UTC()}
	if err := session.Save(s); err != nil {
		t.Fatal(err)
	}
	stdin = &replaceWhileReading{answer: strings.NewReader(p + "\n"), swap: func() {
		if err := session.Close(s); err != nil {
			t.Fatal(err)
		}
		s2 := s
		s2.Started = s.Started.Add(time.Second)
		if err := session.Save(s2); err != nil {
			t.Fatal(err)
		}
	}}
	ov = overrides{}
	if ok, err := ov.ask(io.Discard, it); err != nil || !ok {
		t.Fatalf("ask: %v %v", ok, err)
	}
	if why, err := protectedNow(ov)(it); err != nil || why == "" {
		t.Fatalf("a restarted session was overridden by the old answer: %q %v", why, err)
	}
}
