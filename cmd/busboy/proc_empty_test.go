package main

// Real-process tests for permanent deletion: every case runs the built bb binary in a
// throwaway HOME and checks its exit code and what is left on disk.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type procEmptyOut struct {
	OK       *bool    `json:"ok"`
	Error    string   `json:"error"`
	Deleted  []string `json:"deleted"`
	Partial  []string `json:"partial"`
	Bytes    int64    `json:"bytes"`
	Finished []string `json:"finished_interrupted"`
	Kept     []struct {
		Batch, Path, Why string
	} `json:"kept"`
	Gone []struct {
		Batch, Path, Why string
	} `json:"already_gone"`
	Items []struct {
		Batch string `json:"batch"`
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
	} `json:"deleted_items"`
}

func decodeProcEmpty(t *testing.T, out string) procEmptyOut {
	t.Helper()
	var m procEmptyOut
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("empty JSON: %v\n%s", err, out)
	}
	return m
}

// heldBatch moves two caches into holding with a real bb clean and returns
// the batch id and the two held paths.
func (w *procWorld) heldBatch() (id string, held []string) {
	w.t.Helper()
	w.write(".bun/install/cache/a.bin", strings.Repeat("a", 3000))
	w.write(".cache/yarn/b.bin", strings.Repeat("b", 3000))
	code, out, errb := w.bb("clean", "--yes", "--json")
	var m struct {
		Result struct {
			Batch struct {
				ID    string `json:"id"`
				Items []struct {
					Held string `json:"held"`
				} `json:"items"`
			} `json:"batch"`
		} `json:"result"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &m) != nil || m.Result.Batch.ID == "" || len(m.Result.Batch.Items) != 2 {
		w.t.Fatalf("setup clean: %d %s %s", code, out, errb)
	}
	for _, it := range m.Result.Batch.Items {
		held = append(held, it.Held)
	}
	return m.Result.Batch.ID, held
}

func (w *procWorld) holding(rel ...string) string {
	return filepath.Join(append([]string{w.Home, ".busboy", "holding"}, rel...)...)
}

// The selected batch folder is replaced after the list
// was shown, right before deleting starts. Nothing in the replacement and
// nothing in the original is deleted.
func TestProcEmptySelectedFolderReplacedAfterPreview(t *testing.T) {
	w := newProcWorld(t)
	id, _ := w.heldBatch()
	r := w.start("empty.before-batch-rename", "empty", "--yes", "--json")
	r.waitPoint("empty.before-batch-rename")
	aside := filepath.Join(w.Root, "aside")
	if err := os.Rename(w.holding(id), aside); err != nil {
		t.Fatal(err)
	}
	// A look-alike folder with the same names and a copy of the manifest.
	_ = os.MkdirAll(w.holding(id, "001-cache"), 0o755)
	precious := w.holding(id, "001-cache", "precious.txt")
	_ = os.WriteFile(precious, []byte("not busboy's"), 0o644)
	man, _ := os.ReadFile(filepath.Join(aside, "manifest.json"))
	_ = os.WriteFile(w.holding(id, "manifest.json"), man, 0o600)
	r.release("empty.before-batch-rename")
	code, out, _ := r.wait()
	m := decodeProcEmpty(t, out)
	if code != 1 || m.OK == nil || *m.OK || len(m.Deleted) != 0 || len(m.Items) != 0 || m.Bytes != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !pexists(precious) || !pexists(filepath.Join(aside, "001-cache", "a.bin")) || !pexists(filepath.Join(aside, "002-yarn", "b.bin")) {
		t.Fatal("something outside the confirmed folder was deleted")
	}
}

// An item is replaced inside the batch at the last moment
// (after the batch is being deleted). The replacement is kept, the batch
// stays an interrupted delete with its manifest, and a later empty never
// deletes the replacement either.
func TestProcEmptyItemReplacedAtLastMoment(t *testing.T) {
	w := newProcWorld(t)
	id, held := w.heldBatch()
	r := w.start("empty.before-item", "empty", "--yes", "--json")
	orig := r.waitPoint("empty.before-item")
	trash := w.holding(".emptying-" + id)
	victim := filepath.Join(trash, filepath.Base(held[0]))
	if !strings.HasSuffix(orig, ".bun/install/cache") {
		// Items are deleted in manifest order; the first is the bun cache.
		t.Fatalf("paused at %s", orig)
	}
	if err := os.Rename(victim, filepath.Join(w.Root, "moved-away")); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(victim, 0o755)
	precious := filepath.Join(victim, "precious.txt")
	_ = os.WriteFile(precious, []byte("put here by someone else"), 0o644)
	r.release("empty.before-item")
	code, out, _ := r.wait()
	m := decodeProcEmpty(t, out)
	if code != 1 || *m.OK || len(m.Items) != 1 || !strings.HasSuffix(m.Items[0].Path, ".cache/yarn") || len(m.Partial) != 1 || len(m.Kept) != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !pexists(precious) || !pexists(filepath.Join(trash, "manifest.json")) {
		t.Fatal("the replacement or the batch record is gone")
	}
	// A later confirmed empty still never deletes the replacement.
	code, out, _ = w.bb("empty", "--yes", "--json")
	m = decodeProcEmpty(t, out)
	if code != 1 || !pexists(precious) || len(m.Items) != 0 || m.Bytes != 0 {
		t.Fatalf("second empty: exit %d %s", code, out)
	}
}

// An interrupted delete whose manifest is corrupt or missing,
// with files inside, is never deleted (busboy can't identify them): empty
// says so and exits 1, and status lists it as unreadable.
func TestProcEmptyCorruptOrMissingInterruptedManifest(t *testing.T) {
	for _, tc := range []struct{ name, manifest string }{{"corrupt", "{not json"}, {"null", "null"}, {"missing", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newProcWorld(t)
			dir := w.holding(".emptying-20261201T000000Z")
			_ = os.MkdirAll(filepath.Join(dir, "001-thing"), 0o755)
			keep := filepath.Join(dir, "001-thing", "data.txt")
			_ = os.WriteFile(keep, []byte("unknown"), 0o644)
			if tc.manifest != "" {
				_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(tc.manifest), 0o600)
			}
			for _, args := range [][]string{{"empty", "--yes", "--json"}, {"empty", "20261201T000000Z", "--yes", "--json"}, {"empty", "--yes"}} {
				code, out, errb := w.bb(args...)
				if code != 1 || !pexists(keep) || !strings.Contains(out+errb, "20261201T000000Z") {
					t.Fatalf("%v: exit %d %s %s", args, code, out, errb)
				}
			}
			if code, out, _ := w.bb("status", "--json"); code != 1 || !strings.Contains(out, `"ok": false`) {
				t.Fatalf("status: %d %s", code, out)
			}
		})
	}
}

// An interrupted delete with no manifest and nothing inside is only an
// empty folder: listed, and removed when confirmed.
func TestProcEmptyBareInterruptedFolder(t *testing.T) {
	w := newProcWorld(t)
	dir := w.holding(".emptying-20261201T000000Z")
	_ = os.MkdirAll(dir, 0o755)
	code, out, _ := w.bb("empty", "--yes", "--json")
	m := decodeProcEmpty(t, out)
	if code != 0 || len(m.Finished) != 1 || pexists(dir) {
		t.Fatalf("exit %d %s", code, out)
	}
}

// Files busboy did not record sit in a batch folder. The
// recorded items are deleted, the batch is reported partial (text, JSON and
// the log), the manifest stays, and no later empty deletes those files.
func TestProcEmptyUnrecordedFilesKeepManifest(t *testing.T) {
	w := newProcWorld(t)
	id, _ := w.heldBatch()
	stray := w.holding(id, "stray-notes.txt")
	_ = os.WriteFile(stray, []byte("mine"), 0o644)
	code, out, _ := w.bb("empty", "--yes", "--json")
	m := decodeProcEmpty(t, out)
	if code != 1 || *m.OK || len(m.Items) != 2 || len(m.Partial) != 1 || m.Partial[0] != id || len(m.Deleted) != 0 || m.Bytes <= 0 {
		t.Fatalf("exit %d %s", code, out)
	}
	trash := w.holding(".emptying-" + id)
	if !pexists(filepath.Join(trash, "stray-notes.txt")) || !pexists(filepath.Join(trash, "manifest.json")) {
		t.Fatal("unrecorded file or the manifest was removed")
	}
	for i := 0; i < 2; i++ {
		code, out, errb := w.bb("empty", "--yes")
		if code != 1 || !pexists(filepath.Join(trash, "stray-notes.txt")) || !strings.Contains(out+errb, "did not record") {
			t.Fatalf("retry %d: exit %d %s %s", i, code, out, errb)
		}
	}
	// History shows exactly what happened: two items deleted, the batch partial.
	code, hist, _ := w.bb("history", "--all", "--json")
	if code != 0 || strings.Count(hist, `"empty_item"`) != 2 || !strings.Contains(hist, `"empty_partial"`) || strings.Contains(hist, `"action": "empty"`) {
		t.Fatalf("history: %d %s", code, hist)
	}
}

// An item another program removes after the check and before
// the delete is "already gone", not counted, and not credited in stats.
func TestProcEmptyAnotherActorRemovedItemFirst(t *testing.T) {
	w := newProcWorld(t)
	id, held := w.heldBatch()
	r := w.start("empty.before-item", "empty", "--yes", "--json")
	r.waitPoint("empty.before-item")
	// The other program removes the second item (bun's is first in line).
	if err := os.RemoveAll(filepath.Join(w.holding(".emptying-"+id), filepath.Base(held[1]))); err != nil {
		t.Fatal(err)
	}
	r.release("empty.before-item")
	code, out, _ := r.wait()
	m := decodeProcEmpty(t, out)
	if code != 0 || len(m.Items) != 1 || len(m.Gone) != 1 || !strings.HasSuffix(m.Gone[0].Path, ".cache/yarn") || m.Items[0].Bytes != m.Bytes {
		t.Fatalf("exit %d %s", code, out)
	}
	code, st, _ := w.bb("stats", "--json")
	var s struct {
		FreedItems int `json:"freed_items"`
	}
	if code != 0 || json.Unmarshal([]byte(st), &s) != nil || s.FreedItems != 1 {
		t.Fatalf("stats credited an item busboy did not delete: %d %s", code, st)
	}
}

// Two busboy processes at once. While one empty holds the lock,
// a second empty refuses with exit 1 and deletes nothing; the first deletes
// exactly its confirmed list.
func TestProcEmptyTwoProcessesAtOnce(t *testing.T) {
	w := newProcWorld(t)
	id, _ := w.heldBatch()
	r := w.start("empty.before-batch-rename", "empty", "--yes", "--json")
	r.waitPoint("empty.before-batch-rename")
	code, out, _ := w.bb("empty", "--yes", "--json")
	if code != 1 || !strings.Contains(out, "another busboy is working") || !pexists(w.holding(id)) {
		t.Fatalf("second empty: %d %s", code, out)
	}
	if code, out, _ := w.bb("undo", "--json"); code != 1 || !strings.Contains(out, "another busboy is working") {
		t.Fatalf("undo while empty runs: %d %s", code, out)
	}
	r.release("empty.before-batch-rename")
	code, out, _ = r.wait()
	m := decodeProcEmpty(t, out)
	if code != 0 || len(m.Deleted) != 1 || m.Deleted[0] != id || pexists(w.holding(id)) {
		t.Fatalf("first empty: %d %s", code, out)
	}
}

// An interrupted delete that appears while empty runs
// (after its list was built) is not finished by that run.
func TestProcEmptyLateInterruptedDeleteUntouched(t *testing.T) {
	w := newProcWorld(t)
	id, _ := w.heldBatch()
	r := w.start("empty.before-batch-rename", "empty", "--yes", "--json")
	r.waitPoint("empty.before-batch-rename")
	late := w.holding(".emptying-20261101T000000Z")
	_ = os.MkdirAll(filepath.Join(late, "001-x"), 0o755)
	_ = os.WriteFile(filepath.Join(late, "001-x", "f"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(late, "manifest.json"), []byte(`{"id":"20261101T000000Z","created":"2026-11-01T00:00:00Z","items":[{"orig":"/nowhere/x","held":"`+filepath.Join(w.holding("20261101T000000Z"), "001-x")+`","size":1}]}`), 0o600)
	r.release("empty.before-batch-rename")
	code, out, _ := r.wait()
	m := decodeProcEmpty(t, out)
	if code != 0 || len(m.Deleted) != 1 || m.Deleted[0] != id || len(m.Finished) != 0 || !pexists(filepath.Join(late, "001-x", "f")) {
		t.Fatalf("exit %d %s", code, out)
	}
}
