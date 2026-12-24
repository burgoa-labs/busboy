package main

// Real-process tests for the state-lock error in the move
// engine, restore after a batch swap, and other plain wrong results.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// When the state lock can't be taken right before a move,
// nothing moves, no record claims a move, and the run exits 1 with a clear
// message in JSON and text.
func TestProcStateLockErrorMovesNothing(t *testing.T) {
	for _, asJSON := range []bool{true, false} {
		w := newProcWorld(t)
		bun, yarn := w.twoCaches()
		args := []string{"clean", "--yes"}
		if asJSON {
			args = append(args, "--json")
		}
		r := w.start("move.before-lock", args...)
		r.waitPoint("move.before-lock")
		lock := filepath.Join(w.Home, ".busboy", "state.lock")
		_ = os.Remove(lock)
		if err := os.Mkdir(lock, 0o700); err != nil {
			t.Fatal(err)
		}
		r.release("move.before-lock")
		code, out, errb := r.wait()
		if code != 1 || !strings.Contains(out+errb, "state lock") {
			t.Fatalf("json=%v: want exit 1 naming the state lock, got %d\n%s\n%s", asJSON, code, out, errb)
		}
		if !pexists(bun) || !pexists(yarn) {
			t.Fatalf("json=%v: an item moved although the state lock failed", asJSON)
		}
		if asJSON {
			var m map[string]any
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatalf("one JSON object: %v\n%s", err, out)
			}
			if m["ok"] != false || m["error"] == "" || m["error"] == nil {
				t.Fatalf("JSON: %v", m)
			}
			if mv, _ := m["moved"].([]any); len(mv) != 0 {
				t.Fatalf("JSON claims a move: %v", m["moved"])
			}
		}
		_ = os.Remove(lock)
		if code, out, _ := w.bb("status", "--json"); code != 0 || strings.Contains(out, "cache") {
			t.Fatalf("status after the failed move: %d %s", code, out)
		}
	}
}

// The batch folder is moved away right after the item
// left holding, and the item can't go back (its old name is taken). The
// result says it is neither restored nor in holding, never "kept"; exit 1;
// status no longer counts it as held.
func TestProcRestoreRollbackFailureIsReported(t *testing.T) {
	w := newProcWorld(t)
	id, held := w.heldBatch()
	r := w.start("restore.moved", "undo", "--json")
	orig := r.waitPoint("restore.moved")
	batch := w.holding(id)
	if err := os.Rename(batch, batch+"-away"); err != nil {
		t.Fatal(err)
	}
	var heldOne string
	for _, h := range held {
		if !pexists(filepath.Join(batch+"-away", filepath.Base(h))) {
			heldOne = h
		}
	}
	if heldOne == "" {
		t.Fatal("no item left the batch")
	}
	if err := os.WriteFile(filepath.Join(batch+"-away", filepath.Base(heldOne)), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.release("restore.moved")
	code, out, errb := r.wait()
	if code != 1 {
		t.Fatalf("want exit 1, got %d\n%s\n%s", code, out, errb)
	}
	var m struct {
		Failed []struct {
			Path      string `json:"path"`
			Displaced string `json:"displaced"`
			InHolding bool   `json:"in_holding"`
		} `json:"failed"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json: %v %s", err, out)
	}
	found := false
	for _, f := range m.Failed {
		if f.Path == orig && f.Displaced != "" && !f.InHolding {
			found = true
		}
	}
	if !found || !strings.Contains(m.Error, "neither restored nor in holding") {
		t.Fatalf("the failed rollback is not reported as such: %s", out)
	}
	if !pexists(orig) {
		t.Fatal("the item should be at its original path (the rollback failed)")
	}
}

// An rm whose only problem is a skip (an item pinned
// between plan and move) exits 1 with ok: false and a non-empty error.
func TestProcRmSkipOnlyJSONHasError(t *testing.T) {
	w := newProcWorld(t)
	bun, _ := w.twoCaches()
	r := w.start("move.before-lock", "rm", bun, "--yes", "--json")
	first := r.waitPoint("move.before-lock")
	if code, out, errb := w.bb("protect", first); code != 0 {
		t.Fatalf("protect: %d %s %s", code, out, errb)
	}
	r.release("move.before-lock")
	code, out, _ := r.wait()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json: %v %s", err, out)
	}
	if code != 1 || m["ok"] != false || m["error"] == nil || m["error"] == "" {
		t.Fatalf("skip-only rm: %d %s", code, out)
	}
	if sk, _ := m["skipped"].([]any); len(sk) != 1 || !pexists(bun) {
		t.Fatalf("skipped: %v", m["skipped"])
	}
}

// A null line or an event without an action is counted as skipped
// (exit 1), never silently dropped.
func TestProcHistoryNullAndActionlessLines(t *testing.T) {
	w := newProcWorld(t)
	w.write(".busboy/clean.log", "{\"time\":\"2026-12-20T10:00:00Z\",\"action\":\"move\",\"path\":\"/x\",\"bytes\":1}\nnull\n{\"time\":\"2026-12-20T10:00:01Z\"}\n")
	code, out, _ := w.bb("history", "--json")
	var m struct {
		OK      bool `json:"ok"`
		Skipped int  `json:"skipped_lines"`
		Count   int  `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 1 || m.OK || m.Skipped != 2 || m.Count != 1 {
		t.Fatalf("history: %d %s", code, out)
	}
}
