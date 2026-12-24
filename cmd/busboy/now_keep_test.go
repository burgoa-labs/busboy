package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// bb now used to label its guard-protected count "Keep", so on the same Mac
// scan said "Keep 25 items" and now said "Keep 6 items". Now's Keep is scan's
// Keep (top-level items with verdict keep) and protection is its own line.

func TestNowKeepMatchesScanTotalsOnSameItems(t *testing.T) {
	items := []core.Item{
		{Path: "/a", Verdict: core.Keep, SizeBytes: 100},
		{Path: "/a/inner", Verdict: core.Keep, SizeBytes: 40, NestedIn: "/a"}, // nested: not counted
		{Path: "/b", Verdict: core.Keep, SizeBytes: 7},
		{Path: "/c", Verdict: core.Removable, SizeBytes: 1000},
		{Path: "/d", Verdict: core.Review, SizeBytes: 3},
		{Path: "/e", Verdict: core.ReportOnly, SizeBytes: 9},
	}
	n, b := nowKeep(items)
	tot := scan.TotalsOf(items)
	if n != tot.ByVerdict["keep"] || b != tot.BytesByVerdict["keep"] || n != 2 || b != 107 {
		t.Fatalf("now keep %d/%d, scan keep %d/%d", n, b, tot.ByVerdict["keep"], tot.BytesByVerdict["keep"])
	}
}

type nowCounts struct {
	Keep *struct {
		Count int
		Bytes int64
	} `json:"keep"`
	Protected *struct {
		Count int
		Bytes int64
	} `json:"protected"`
	Safe *struct {
		Count int
		Bytes int64
	} `json:"safe"`
}

func TestNowKeepMatchesScanEndToEnd(t *testing.T) {
	f := cacheFixture(t)
	useFakeGH(t, f)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "work.txt", "unpushed") // UNIQUE_COMMITS: Keep in scan
	// A pinned cache: removable by verdict, protected by the guard.
	pinned := filepath.Join(f.Home, ".bun", "install", "cache")
	if _, err := guard.PinPath(pinned); err != nil {
		t.Fatal(err)
	}

	rep := dfScan(t, f)
	if it := itemAt(rep, wt); it == nil || it.Verdict != core.Keep {
		t.Fatalf("setup: worktree should be keep: %+v", it)
	}
	if it := itemAt(rep, pinned); it == nil || it.Verdict == core.Keep {
		t.Fatalf("setup: pinned cache should not be verdict keep: %+v", it)
	}
	wantN, wantB := rep.Totals.ByVerdict["keep"], rep.Totals.BytesByVerdict["keep"]
	if wantN == 0 {
		t.Fatal("setup: scan found no keep items")
	}

	code, out, e := bb(t, "now", "--json")
	if code != 0 {
		t.Fatalf("now: %d %s", code, e)
	}
	var n nowCounts
	if err := json.Unmarshal([]byte(out), &n); err != nil || n.Keep == nil || n.Protected == nil || n.Safe == nil {
		t.Fatalf("now json: %v\n%s", err, out)
	}
	if n.Keep.Count != wantN || n.Keep.Bytes != wantB {
		t.Fatalf("now keep %d/%d, scan keep %d/%d", n.Keep.Count, n.Keep.Bytes, wantN, wantB)
	}
	// Protected keeps its old meaning (guard-protected, top level): the pin
	// and the recently active repo and worktree are in it.
	if n.Protected.Count < 1 || n.Protected.Bytes < 300000 {
		t.Fatalf("protected: %+v", *n.Protected)
	}

	_, txt, _ := bb(t, "now")
	var keepLine, protLine string
	for _, l := range strings.Split(txt, "\n") {
		switch {
		case strings.HasPrefix(l, "  Keep "):
			keepLine = l
		case strings.HasPrefix(l, "  Protected "):
			protLine = l
		}
	}
	if !strings.HasSuffix(keepLine, fmt.Sprintf(" · %d %s", wantN, plural(wantN, "item"))) {
		t.Fatalf("keep line %q (want %d items)\n%s", keepLine, wantN, txt)
	}
	if !strings.Contains(protLine, fmt.Sprintf(" · %d %s in use", n.Protected.Count, plural(n.Protected.Count, "item"))) {
		t.Fatalf("protected line %q\n%s", protLine, txt)
	}
}
