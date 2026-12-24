package main

// Real-process tests for restore and undo.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type procUndoOut struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	Restored []struct {
		Orig string `json:"orig"`
	} `json:"restored"`
	Failed []struct {
		Path, Why string
	} `json:"failed"`
	Records []struct {
		Path, Why string
	} `json:"record_errors"`
}

func decodeUndo(t *testing.T, out string) procUndoOut {
	t.Helper()
	var m procUndoOut
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("undo JSON: %v\n%s", err, out)
	}
	return m
}

// A destination created between the last check and the rename
// is never replaced; that item stays in holding and undo exits 1.
func TestProcRestoreDestinationCreatedAtLastMoment(t *testing.T) {
	w := newProcWorld(t)
	_, held := w.heldBatch()
	r := w.start("restore.before-rename", "undo", "--json")
	orig := r.waitPoint("restore.before-rename")
	if err := os.MkdirAll(orig, 0o755); err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(orig, "theirs.txt")
	_ = os.WriteFile(theirs, []byte("created by someone else"), 0o644)
	r.release("restore.before-rename")
	code, out, _ := r.wait()
	m := decodeUndo(t, out)
	if code != 1 || m.OK || len(m.Failed) != 1 || len(m.Restored) != 1 || !strings.Contains(m.Failed[0].Why, "already exists") {
		t.Fatalf("exit %d %s", code, out)
	}
	if b, _ := os.ReadFile(theirs); string(b) != "created by someone else" {
		t.Fatal("the destination created at the last moment was replaced")
	}
	if !pexists(held[0]) {
		t.Fatal("the item that could not go back left holding")
	}
}

// The destination's folder is replaced by a symlink between the last
// check and the rename. Nothing goes through the symlink; the item stays in
// holding.
func TestProcRestoreParentSwappedAtLastMoment(t *testing.T) {
	w := newProcWorld(t)
	_, held := w.heldBatch()
	r := w.start("restore.before-rename", "restore", held[0], "--json")
	orig := r.waitPoint("restore.before-rename")
	parent := filepath.Dir(orig)
	aside := filepath.Join(w.Root, "aside-parent")
	evil := filepath.Join(w.Root, "evil")
	_ = os.MkdirAll(evil, 0o755)
	if err := os.Rename(parent, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(evil, parent); err != nil {
		t.Fatal(err)
	}
	r.release("restore.before-rename")
	code, out, _ := r.wait()
	if code != 1 || !strings.Contains(out, `"ok": false`) || !strings.Contains(out, "while restoring") {
		t.Fatalf("exit %d %s", code, out)
	}
	if ents, _ := os.ReadDir(evil); len(ents) != 0 {
		t.Fatal("restored through the swapped-in symlink")
	}
	if !pexists(filepath.Join(held[0], "a.bin")) || pexists(filepath.Join(aside, filepath.Base(orig))) {
		t.Fatal("the item did not stay in holding")
	}
	// Status still lists it as held, with no journal state left behind.
	_ = os.Remove(parent)
	_ = os.Rename(aside, parent)
	if code, out, _ := w.bb("status", "--json"); code != 0 || !strings.Contains(out, held[0]) || strings.Contains(out, `"state"`) {
		t.Fatalf("status after: %d %s", code, out)
	}
}

// The holding side is swapped at the last moment (the batch
// folder is renamed and a look-alike put in its place). Restore refuses:
// exit 1, nothing moved, the held item untouched, the look-alike untouched.
func TestProcRestoreHoldingSwappedAtLastMoment(t *testing.T) {
	w := newProcWorld(t)
	id, held := w.heldBatch()
	r := w.start("restore.before-rename", "restore", held[0], "--json")
	orig := r.waitPoint("restore.before-rename")
	batch := w.holding(id)
	if err := os.Rename(batch, batch+"-real"); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(held[0], 0o755)
	_ = os.WriteFile(filepath.Join(held[0], "decoy.txt"), []byte("decoy"), 0o644)
	r.release("restore.before-rename")
	code, out, _ := r.wait()
	if code != 1 || !strings.Contains(out, "moved or replaced") {
		t.Fatalf("want refusal (exit 1), got %d %s", code, out)
	}
	if pexists(filepath.Join(orig, "a.bin")) || pexists(filepath.Join(orig, "decoy.txt")) {
		t.Fatal("restore moved something after the batch folder was replaced")
	}
	if !pexists(filepath.Join(held[0], "decoy.txt")) || !pexists(filepath.Join(batch+"-real", filepath.Base(held[0]), "a.bin")) {
		t.Fatal("the held item or the look-alike was touched")
	}
}

// The item is back but the batch record can't be updated.
// undo/restore say exactly that (restored, record error, exit 1), never
// "kept"; the next run's recovery fixes the record.
func TestProcRestoreRecordFailureAfterRealRestore(t *testing.T) {
	w := newProcWorld(t)
	id, held := w.heldBatch()
	r := w.start("restore.after-rename", "restore", held[0], "--json")
	orig := r.waitPoint("restore.after-rename")
	batch := w.holding(id)
	if err := os.Chmod(batch, 0o555); err != nil {
		t.Fatal(err)
	}
	r.release("restore.after-rename")
	code, out, _ := r.wait()
	_ = os.Chmod(batch, 0o755)
	var m struct {
		OK       bool   `json:"ok"`
		Error    string `json:"error"`
		Restored []struct {
			RecordErr string `json:"record_error"`
		} `json:"restored"`
		Kept []any `json:"kept"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &m) != nil || m.OK || len(m.Restored) != 1 || m.Restored[0].RecordErr == "" || len(m.Kept) != 0 || !strings.Contains(m.Error, "restored") {
		t.Fatalf("exit %d %s", code, out)
	}
	if !pexists(filepath.Join(orig, "a.bin")) {
		t.Fatal("not back at its path")
	}
	// The next run reconciles the journal: the item is not held any more.
	code, st, _ := w.bb("status", "--json")
	if code != 0 || strings.Contains(st, held[0]) || !strings.Contains(st, "restore_finished") {
		t.Fatalf("status after: %d %s", code, st)
	}
}

// A restore interrupted after the rename, and then something else put
// at the original path. Recovery checks the object's identity: it never
// says the item came back, keeps the journal entry and exits 1.
func TestProcRestoreJournalReconciledByIdentity(t *testing.T) {
	w := newProcWorld(t)
	_, held := w.heldBatch()
	r := w.start("restore.after-rename", "restore", held[0], "--json")
	orig := r.waitPoint("restore.after-rename")
	_ = r.c.Process.Kill() // the process dies right after the rename
	r.wait()
	// Something else takes the item's place.
	_ = os.Rename(orig, filepath.Join(w.Root, "elsewhere"))
	_ = os.MkdirAll(orig, 0o755)
	code, st, _ := w.bb("status", "--json")
	if code != 1 || strings.Contains(st, "restore_finished") || !strings.Contains(st, "not the held item") {
		t.Fatalf("status: %d %s", code, st)
	}
}

// undo and restore never prompt, with or without a terminal: they run
// with stdin closed and finish.
func TestProcUndoNeverPrompts(t *testing.T) {
	w := newProcWorld(t)
	_, held := w.heldBatch()
	code, out, errb := w.bb("undo")
	if code != 0 || strings.Contains(out+errb, "[y/N]") || pexists(held[0]) {
		t.Fatalf("undo: %d %s %s", code, out, errb)
	}
}
