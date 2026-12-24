package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// --budget 0 means "no time limit" on every command. 0 keeps its
// meaning for --limit (all) and --rows (fit the terminal). Malformed or empty
// budgets, map --depth 0, and a 0 timeout for docker (0 means nothing there)
// are usage mistakes.
func TestZeroValuesKeepTheirMeaning(t *testing.T) {
	f := cacheFixture(t)
	dir := filepath.Join(f.Home, ".cache")
	for _, args := range [][]string{
		{"map", dir, "--json", "--no-scan", "--budget", "0"},
		{"map", dir, "--json", "--no-scan", "--budget=0"},
		{"map", dir, "--json", "--no-scan", "--budget", "0s", "--depth", "1"},
		{"tree", dir, "--budget", "0", "--frame", "80x24", "--rows", "0"},
		{"scan", "--budget", "0", "--json"},
		{"scan", "--budget=0"},
		{"review", "--budget", "0", "--json"},
		{"clean", "--budget", "0", "--dry-run", "--json"},
		{"now", "--budget", "0", "--json"},
		{"history", "--limit", "0", "--json"},
		{"stats", "--price-per-gb", "0", "--json"},
	} {
		if c, out, e := bb(t, args...); c != 0 {
			t.Errorf("%q: exit %d\n%s\n%s", args, c, out, e)
		}
	}
	for _, c := range []struct {
		args      []string
		cmd, want string
	}{
		{[]string{"map", dir, "--budget", "oops"}, "map", `invalid value "oops" for flag -budget`},
		{[]string{"map", dir, "--budget=0oops"}, "map", `invalid value "0oops" for flag -budget`},
		{[]string{"map", dir, "--budget="}, "map", `invalid value "" for flag -budget: blank value`},
		{[]string{"tree", dir, "--budget=-1s"}, "tree", `invalid value "-1s" for flag -budget`},
		{[]string{"scan", "--budget", "oops"}, "scan", `invalid value "oops" for flag -budget`},
		{[]string{"scan", "--budget="}, "scan", `invalid value "" for flag -budget: blank value`},
		{[]string{"docker", "--timeout", "0"}, "docker", `invalid value "0" for flag -timeout: must be more than 0`},
		{[]string{"map", dir, "--depth", "0"}, "map", `invalid value "0" for flag -depth: must be 1 or more`},
		{[]string{"empty", "--older", "0"}, "empty", `invalid value "0" for flag -older`},
		{[]string{"empty", "--older=0oopsd"}, "empty", `invalid value "0oopsd" for flag -older`},
		{[]string{"empty", "--older="}, "empty", `invalid value "" for flag -older: blank value`},
	} {
		if errOut := checkUsageErr(t, c.args, c.cmd); !strings.Contains(errOut, c.want) {
			t.Errorf("%q: %q, want %q", c.args, errOut, c.want)
		}
	}
	checkJSONErr(t, []string{"scan", "--budget=0oops", "--json"}, "busboy.scan.v1", `invalid value "0oops" for flag -budget`)
	checkJSONErr(t, []string{"empty", "--older", "0", "--json"}, "busboy.empty.v1", `invalid value "0" for flag -older`)
}

type emptyJSON struct {
	OK       *bool            `json:"ok"`
	Error    string           `json:"error"`
	Deleted  []string         `json:"deleted"`
	Partial  []string         `json:"partial"`
	Kept     []clean.KeptItem `json:"kept"`
	Finished []string         `json:"finished_interrupted"`
	Bytes    int64            `json:"bytes"`
}

func decodeEmpty(t *testing.T, out string) emptyJSON {
	t.Helper()
	var m emptyJSON
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("stdout is not one JSON value: %v\n%s", err, out)
	}
	return m
}

// interruptBatch turns a real held batch into what a killed empty leaves:
// the batch folder renamed to .emptying-<id>, its contents still there.
func interruptBatch(t *testing.T, id string) string {
	t.Helper()
	trash := filepath.Join(clean.HoldingRoot(), ".emptying-"+id)
	if err := os.Rename(filepath.Join(clean.HoldingRoot(), id), trash); err != nil {
		t.Fatal(err)
	}
	return trash
}

// Finishing an interrupted empty deletes, so it needs --yes like any other
// empty, with or without --json, even when it is the only thing pending.
func TestEmptyInterruptedNeedsConfirmation(t *testing.T) {
	_, oldID, newID := holdingFixture(t)
	trash := interruptBatch(t, oldID)
	interruptBatch(t, newID)
	trash2 := filepath.Join(clean.HoldingRoot(), ".emptying-"+newID)
	if ids := batchIDs(t); len(ids) != 0 {
		t.Fatalf("setup: batches still listed %v", ids)
	}
	// The list shows every interrupted delete the selection
	// matches (a named id only that one), then refuses without --yes.
	for _, c := range []struct {
		args []string
		want []string
		not  []string
	}{
		{[]string{"empty", "--json"}, []string{oldID, newID}, nil},
		{[]string{"empty"}, []string{oldID, newID}, nil},
		{[]string{"empty", newID, "--json"}, []string{newID}, []string{oldID}},
	} {
		code, out, e := bb(t, c.args...)
		if code != 2 || !strings.Contains(out+e, "pass --yes") || !strings.Contains(out, "interrupted") {
			t.Fatalf("%q: %d %q %q", c.args, code, out, e)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Fatalf("%q: list lacks %s: %q", c.args, w, out)
			}
		}
		listed, _, _ := strings.Cut(out, `"recovered"`) // recovery notes name every interrupted one
		for _, w := range c.not {
			if strings.Contains(listed, w) {
				t.Fatalf("%q: list has unselected %s: %q", c.args, w, out)
			}
		}
		if strings.Contains(c.args[len(c.args)-1], "json") && e != "" {
			t.Errorf("%q wrote to stderr: %q", c.args, e)
		}
		if !exists(trash) || !exists(trash2) {
			t.Fatalf("%q deleted an interrupted batch without --yes", c.args)
		}
	}
	c, out, e := bb(t, "empty", "--json", "--yes")
	m := decodeEmpty(t, out)
	if c != 0 || e != "" || len(m.Deleted) != 0 || len(m.Finished) != 2 {
		t.Fatalf("empty --json --yes: %d %+v %q", c, m, e)
	}
	got := strings.Join(m.Finished, " ")
	if !strings.Contains(got, oldID) || !strings.Contains(got, newID) {
		t.Fatalf("finished %v, want %s and %s", m.Finished, oldID, newID)
	}
	if exists(trash) || exists(trash2) {
		t.Fatal("--yes didn't finish the interrupted empties")
	}
}

// expiredWorktreeFixture holds a pushed worktree and a cache folder in one
// batch 20 days old, and a fresh batch.
func expiredWorktreeFixture(t *testing.T) (*testfix.Fix, string, string, string) {
	f := cacheFixture(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "feat", "feat")
	f.Git(wt, "push", "-q", "origin", "feat")
	cache := filepath.Join(f.Home, "old-cache")
	f.Write(cache, "a.bin", strings.Repeat("a", 4000))
	same := func(_ context.Context, it core.Item) (core.Item, error) { return it, nil }
	wtIt := core.Item{ID: wt, Path: wt, Kind: "worktree", Verdict: core.Removable, SizeBytes: 10, Fingerprint: core.Fingerprint{SizeBytes: 10}}
	cIt := core.Item{ID: cache, Path: cache, Kind: "category", Verdict: core.Removable, SizeBytes: 4000, Fingerprint: core.Fingerprint{SizeBytes: 4000}}
	res, err := clean.Execute(context.Background(), clean.Plan{Items: []core.Item{wtIt, cIt}},
		clean.Options{Reevaluate: same, WT: worktrees.Options{Runner: testfix.Rec}, Now: time.Now().Add(-20 * 24 * time.Hour)})
	if err != nil || res.Batch == nil || len(res.Moved) != 2 {
		t.Fatalf("setup: %+v %v", res, err)
	}
	fresh := filepath.Join(f.Home, "fresh")
	f.Write(fresh, "b.bin", "b")
	fIt := core.Item{ID: fresh, Path: fresh, Kind: "category", Verdict: core.Removable, SizeBytes: 1, Fingerprint: core.Fingerprint{SizeBytes: 1}}
	res2, err := clean.Execute(context.Background(), clean.Plan{Items: []core.Item{fIt}}, clean.Options{Reevaluate: same})
	if err != nil || res2.Batch == nil {
		t.Fatalf("setup: %v", err)
	}
	var heldWT string
	for _, e := range res.Batch.Items {
		if e.Repo != "" {
			heldWT = e.Held
		}
	}
	// The held worktree changes while in holding: git worktree remove refuses it.
	f.Write(heldWT, "README.md", "changed in holding\n")
	return f, res.Batch.ID, res2.Batch.ID, heldWT
}

// empty --expired never counts a batch it kept in holding as deleted.
func TestEmptyExpiredKeptBatchNotReportedDeleted(t *testing.T) {
	_, oldID, newID, heldWT := expiredWorktreeFixture(t)
	c, out, e := bb(t, "empty", "--expired", "--yes", "--json")
	m := decodeEmpty(t, out)
	// A confirmed item that wasn't deleted is exit 1, ok false, listed with why.
	if c != 1 || e != "" || m.OK == nil || *m.OK || len(m.Deleted) != 0 || len(m.Partial) != 1 || m.Partial[0] != oldID || len(m.Kept) != 1 || m.Bytes <= 0 || m.Bytes > 16384 {
		t.Fatalf("empty --expired --json: %d %+v %q", c, m, e)
	}
	if !exists(heldWT) || !exists(filepath.Join(clean.HoldingRoot(), oldID)) || !exists(filepath.Join(clean.HoldingRoot(), newID)) {
		t.Fatal("the kept worktree, its batch or the fresh batch is gone")
	}
	// The same in plain text: 0 batches deleted, 1 partly kept.
	_, oldID2, _, _ := expiredWorktreeFixture(t)
	c, out, e = bb(t, "empty", "--expired", "--yes")
	if c != 1 || !strings.Contains(out, "(0 batches; 1 batch partly kept in holding)") || !strings.Contains(out, "kept in holding") {
		t.Fatalf("empty --expired: %d %q %q", c, out, e)
	}
	if !exists(filepath.Join(clean.HoldingRoot(), oldID2)) {
		t.Fatal("the partly kept batch is gone")
	}
}

// After a partial failure the output lists exactly the batches the deletion
// removed, in text and in JSON.
func TestEmptyPartialFailureListsExactlyDeleted(t *testing.T) {
	if _, err := exec.LookPath("chflags"); err != nil {
		t.Skip("needs chflags to make a file undeletable")
	}
	for _, asJSON := range []bool{false, true} {
		f := cacheFixture(t)
		same := func(_ context.Context, it core.Item) (core.Item, error) { return it, nil }
		var ids []string
		for i, name := range []string{"one", "two", "three"} {
			p := filepath.Join(f.Home, name)
			f.Write(p, "x.bin", "xxxx")
			it := core.Item{ID: p, Path: p, Kind: "category", Verdict: core.Removable, SizeBytes: 4, Fingerprint: core.Fingerprint{SizeBytes: 4}}
			res, err := clean.Execute(context.Background(), clean.Plan{Items: []core.Item{it}}, clean.Options{Reevaluate: same, Now: time.Now().Add(-time.Duration(10-i) * time.Hour)})
			if err != nil || res.Batch == nil {
				t.Fatalf("setup: %v", err)
			}
			ids = append(ids, res.Batch.ID)
		}
		bs, _ := clean.Batches()
		if len(bs) != 3 {
			t.Fatalf("setup: %d batches", len(bs))
		}
		// Empty goes through the batches in this order: the second one fails.
		first, stuck, third := bs[0], bs[1], bs[2]
		locked := filepath.Join(stuck.Items[0].Held, "x.bin")
		if err := exec.Command("chflags", "uchg", locked).Run(); err != nil {
			t.Skipf("chflags: %v", err)
		}
		t.Cleanup(func() { _ = exec.Command("chflags", "-R", "nouchg", f.Root).Run() })

		args := []string{"empty", "--yes"}
		if asJSON {
			args = append(args, "--json")
		}
		c, out, e := bb(t, args...)
		if c != 1 {
			t.Fatalf("%q: exit %d %q %q", args, c, out, e)
		}
		// The failure doesn't stop the others; it is reported, never counted.
		if exists(first.Dir) || exists(third.Dir) || !exists(filepath.Join(clean.HoldingRoot(), ".emptying-"+stuck.ID)) {
			t.Fatalf("on disk: first left %v, third left %v", exists(first.Dir), exists(third.Dir))
		}
		if asJSON {
			m := decodeEmpty(t, out)
			if e != "" || m.Error == "" || m.OK == nil || *m.OK || strings.Join(m.Deleted, ",") != first.ID+","+third.ID || m.Bytes <= 0 || len(m.Kept) != 1 {
				t.Fatalf("empty --yes --json: %+v stderr %q", m, e)
			}
		} else {
			if !strings.Contains(out, "(2 batches; 1 batch partly kept in holding)") && !strings.Contains(out, "(2 batches") || !strings.Contains(out, "kept in holding ~/two") || !strings.Contains(e, "busboy empty:") {
				t.Fatalf("empty --yes: %q %q", out, e)
			}
		}
		_ = ids
	}
}

// With --json, a command's output is only its JSON: crash-recovery notes
// stay off stderr (empty's JSON carries them as "recovered").
func TestJSONRunsPrintNoRecoveryNotes(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	interruptBatch(t, oldID)
	c, out, e := bb(t, "clean", filepath.Join(t.TempDir(), "not-in-scan"), "--json")
	if c != 2 || e != "" || !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("clean <unmatched> --json: %d %q %q", c, out, e)
	}
	c, out, e = bb(t, "empty", "--json")
	if c != 2 || e != "" || !strings.Contains(out, "pass --yes") {
		t.Fatalf("empty --json: %d %q %q", c, out, e)
	}
	// Plain text: the note is on stderr, and an unmatched path is a usage
	// mistake with the usage line.
	c, out, e = bb(t, "clean", filepath.Join(t.TempDir(), "not-in-scan"))
	if c != 2 || out != "" || !strings.Contains(e, "recovered an interrupted run") || !strings.Contains(e, "usage: busboy clean") {
		t.Fatalf("clean <unmatched>: %d %q %q", c, out, e)
	}
}
