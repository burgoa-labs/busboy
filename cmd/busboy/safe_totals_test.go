package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/i18n"
)

// scan, map, storage, now and the cleanup plans all give the same "safe to
// clear" total: removable and not protected. A removable item whose project
// is protected (such as a .next folder) is shown as "held back as protected".
//
// The map's and scan's Keep totals also agree when a folder is reached both
// directly and through a symlink (Claude's Cache.noindex and its Cache link):
// both report the folder's real size.

func TestSafeToClearSameOnEveryScreen(t *testing.T) {
	f := cacheFixture(t)
	held := filepath.Join(f.Home, ".bun", "install", "cache")
	if _, err := guard.PinPath(held); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(f.Home, "Library", "Application Support", "Claude")
	f.Write(filepath.Join(claude, "Cache.noindex"), "Cache_Data/data_1", strings.Repeat("c", 64<<10))
	if err := os.Symlink("Cache.noindex", filepath.Join(claude, "Cache")); err != nil {
		t.Fatal(err)
	}

	rep := dfScan(t, f)
	tot := rep.Totals
	hb := itemAt(rep, held)
	if hb == nil || hb.Verdict != core.Removable || hb.HeldBack == "" {
		t.Fatalf("setup: the pinned cache should be removable and held back: %+v", hb)
	}
	if tot.HeldBack != 1 || tot.HeldBackBytes != hb.SizeBytes || tot.SafeToClear != tot.ByVerdict["removable"]-1 ||
		tot.SafeToClearBytes != tot.BytesByVerdict["removable"]-hb.SizeBytes || tot.SafeToClear == 0 {
		t.Fatalf("scan totals: %+v", tot)
	}
	cc := itemAt(rep, filepath.Join(claude, "Cache.noindex"))
	if cc == nil || cc.SizeBytes < 64<<10 {
		t.Fatalf("Claude Cache.noindex must be sized, not 0 B: %+v", cc)
	}

	// bb scan (text): safe to clear and held back are separate groups.
	_, out, _ := bb(t, "scan")
	safeHead := fmt.Sprintf("Safe to clear · %d · %s", tot.SafeToClear, i18n.Size("en", tot.SafeToClearBytes))
	heldHead := fmt.Sprintf("Held back · 1 · %s", i18n.Size("en", tot.HeldBackBytes))
	if !strings.Contains(out, safeHead) || !strings.Contains(out, heldHead) || !strings.Contains(out, "held back as protected: protected by you") {
		t.Fatalf("scan text should show %q and %q:\n%s", safeHead, heldHead, out)
	}

	// bb now
	code, out, e := bb(t, "now", "--json")
	if code != 0 {
		t.Fatalf("now: %d %s", code, e)
	}
	var now struct {
		Safe, HeldBack struct {
			Count int
			Bytes int64
		}
	}
	now.HeldBack.Count = -1
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw["safe"], &now.Safe)
	json.Unmarshal(raw["held_back"], &now.HeldBack)
	if now.Safe.Count != tot.SafeToClear || now.Safe.Bytes != tot.SafeToClearBytes || now.HeldBack.Count != 1 || now.HeldBack.Bytes != tot.HeldBackBytes {
		t.Fatalf("now %+v != scan %+v", now, tot)
	}
	_, out, _ = bb(t, "now")
	if !strings.Contains(out, "more held back as protected (1 item)") {
		t.Fatalf("now text should say what is held back:\n%s", out)
	}

	// bb map --json
	code, out, e = bb(t, "map", "--json", "--no-open")
	if code != 0 {
		t.Fatalf("map: %d %s", code, e)
	}
	var m diskmap.Map
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	s := m.Summary
	if s.Removable != tot.SafeToClear || s.RemovableBytes != tot.SafeToClearBytes || s.HeldBack != 1 || s.HeldBackBytes != tot.HeldBackBytes {
		t.Fatalf("map summary %+v != scan %+v", s, tot)
	}
	if s.Keep != tot.ByVerdict["keep"] || s.KeepBytes != tot.BytesByVerdict["keep"] {
		t.Fatalf("map keep %d/%d != scan keep %d/%d", s.Keep, s.KeepBytes, tot.ByVerdict["keep"], tot.BytesByVerdict["keep"])
	}
	if n := m.Find(core.Canonical(held)); n == nil || n.Verdict != "keep" || n.HeldBack == "" {
		t.Fatalf("map must not show the held-back cache as safe to clear: %+v", n)
	}

	// bb storage --json
	code, out, e = bb(t, "storage", "--json")
	if code != 0 {
		t.Fatalf("storage: %d %s", code, e)
	}
	var st struct {
		ScanTotals *struct {
			SafeBytes     int64 `json:"safe_bytes"`
			SafeItems     int   `json:"safe_items"`
			HeldBackBytes int64 `json:"held_back_bytes"`
			HeldBackItems int   `json:"held_back_items"`
		} `json:"scan_totals"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.ScanTotals == nil {
		t.Fatalf("storage json: %v", err)
	}
	if st.ScanTotals.SafeItems != tot.SafeToClear || st.ScanTotals.SafeBytes != tot.SafeToClearBytes ||
		st.ScanTotals.HeldBackItems != 1 || st.ScanTotals.HeldBackBytes != tot.HeldBackBytes {
		t.Fatalf("storage %+v != scan %+v", *st.ScanTotals, tot)
	}

	// The cleanup plans.
	for _, args := range [][]string{{"clean", "--dry-run"}, {"quick", "--dry-run"}} {
		_, out, _ := bb(t, args...)
		head := fmt.Sprintf("plan · %d items · %s", tot.SafeToClear, i18n.Size("en", tot.SafeToClearBytes))
		if !strings.Contains(out, head) || !strings.Contains(out, "held back as protected: protected by you") {
			t.Fatalf("%v should plan %q and list the held-back item:\n%s", args, head, out)
		}
	}
}
