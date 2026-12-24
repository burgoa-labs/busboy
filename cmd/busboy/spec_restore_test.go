package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// holdPaths moves ~/rel... into one new batch and returns its id and the
// original paths.
func holdPaths(t *testing.T, f *testfix.Fix, now time.Time, rels ...string) (string, []string) {
	t.Helper()
	same := func(_ context.Context, it core.Item) (core.Item, error) { return it, nil }
	var items []core.Item
	var paths []string
	for _, rel := range rels {
		p := filepath.Join(f.Home, rel)
		f.Write(p, "blob", "zzzz")
		items = append(items, core.Item{ID: p, Path: p, Kind: "category", Verdict: core.Removable, SizeBytes: 4, Fingerprint: core.Fingerprint{SizeBytes: 4}})
		paths = append(paths, p)
	}
	res, err := clean.Execute(context.Background(), clean.Plan{Items: items}, clean.Options{Reevaluate: same, Now: now})
	if err != nil || res.Batch == nil || len(res.Moved) != len(rels) {
		t.Fatalf("hold: %+v %v", res, err)
	}
	return res.Batch.ID, paths
}

// undo with one destination taken says "Partly undid",
// keeps that item in holding and exits 1; JSON has ok, batch, restored,
// failed and recovered.
func TestUndoPartlyText(t *testing.T) {
	f := optOutFixture(t)
	id, paths := holdPaths(t, f, time.Now(), "one", "two")
	os.WriteFile(paths[1], []byte("new"), 0o644)
	code, out, e := bb(t, "undo")
	if code != 1 || !strings.Contains(out, "Partly undid batch "+id+": 1 restored, 1 kept") || strings.Contains(out, "Undid batch") {
		t.Fatalf("undo: %d %q %q", code, out, e)
	}
	if b, _ := os.ReadFile(paths[1]); string(b) != "new" {
		t.Fatal("undo overwrote the new file")
	}
	os.Remove(paths[1])
	code, out, _ = bb(t, "undo", "--json")
	var u struct {
		OK        *bool            `json:"ok"`
		Batch     string           `json:"batch"`
		Restored  []clean.Entry    `json:"restored"`
		Failed    []map[string]any `json:"failed"`
		Recovered []any            `json:"recovered"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &u) != nil || u.OK == nil || !*u.OK || u.Batch != id || len(u.Restored) != 1 || u.Failed == nil || u.Recovered == nil {
		t.Fatalf("undo json: %d %s", code, out)
	}
	// A second undo: holding is empty, exit 1.
	if code, _, e := bb(t, "undo"); code != 1 || !strings.Contains(e, "nothing to undo") {
		t.Fatalf("undo on empty holding: %d %s", code, e)
	}
}

// undo and restore never ask, at a terminal or not, and
// need no --yes.
func TestUndoRestoreNeverPrompt(t *testing.T) {
	f := optOutFixture(t)
	_, p1 := holdPaths(t, f, time.Now().Add(-time.Hour), "a")
	id2, p2 := holdPaths(t, f, time.Now(), "b")
	interactive(t, "n\nn\n")
	code, out, e := ttyRun("undo")
	if code != 0 || !strings.Contains(out, "Undid batch "+id2) || strings.Contains(out+e, "?") {
		t.Fatalf("undo at a terminal: %d %q %q", code, out, e)
	}
	if _, err := os.Stat(p2[0]); err != nil {
		t.Fatal("undo did not restore")
	}
	if b, _ := stdin.(*strings.Reader); b.Len() != len("n\nn\n") {
		t.Fatal("undo read an answer")
	}
	stdinTTY = func() bool { return false }
	if code, out, e := bb(t, "restore", p1[0]); code != 0 || !strings.Contains(out, "restored") {
		t.Fatalf("restore without a terminal: %d %q %q", code, out, e)
	}
}

// An original path held in two batches restores nothing,
// exits 1 and lists the batches.
func TestRestoreAmbiguousPath(t *testing.T) {
	f := optOutFixture(t)
	id1, p := holdPaths(t, f, time.Now().Add(-time.Hour), "dup")
	id2, _ := holdPaths(t, f, time.Now(), "dup")
	code, out, e := bb(t, "restore", p[0])
	if code != 1 || !strings.Contains(e, id1) || !strings.Contains(e, id2) || !strings.Contains(e, prog()+" restore BATCH") {
		t.Fatalf("ambiguous restore: %d %q %q", code, out, e)
	}
	if _, err := os.Stat(p[0]); err == nil {
		t.Fatal("restored something")
	}
	code, out, _ = bb(t, "restore", p[0], "--json")
	var r struct {
		OK      *bool    `json:"ok"`
		Error   string   `json:"error"`
		Batches []string `json:"batches"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &r) != nil || r.OK == nil || *r.OK || len(r.Batches) != 2 || r.Error == "" {
		t.Fatalf("ambiguous restore json: %d %s", code, out)
	}
	if code, _, e := bb(t, "restore", id1); code != 0 {
		t.Fatalf("restore by batch: %d %s", code, e)
	}
}

// restore onto a taken destination keeps the item, JSON lists
// it under kept with ok false, exit 1.
func TestRestoreJSONKept(t *testing.T) {
	f := optOutFixture(t)
	id, p := holdPaths(t, f, time.Now(), "taken")
	os.MkdirAll(p[0], 0o755)
	code, out, _ := bb(t, "restore", id, "--json")
	var r struct {
		OK       *bool            `json:"ok"`
		Restored []any            `json:"restored"`
		Kept     []map[string]any `json:"kept"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &r) != nil || r.OK == nil || *r.OK || len(r.Restored) != 0 || len(r.Kept) != 1 {
		t.Fatalf("restore json: %d %s", code, out)
	}
	if !strings.Contains(r.Kept[0]["why"].(string), "not overwriting") {
		t.Fatalf("kept reason: %v", r.Kept[0])
	}
	if bs := batchIDs(t); len(bs) != 1 {
		t.Fatalf("batches after a kept restore: %v", bs)
	}
}
