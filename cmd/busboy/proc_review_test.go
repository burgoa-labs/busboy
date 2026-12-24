package main

// Real-process tests for numbered picks.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type procReview struct {
	OK     bool   `json:"ok"`
	Review string `json:"review"`
	Items  []struct {
		N    int    `json:"n"`
		Path string `json:"path"`
	} `json:"items"`
}

func (w *procWorld) review(args ...string) (int, procReview, string) {
	w.t.Helper()
	code, out, _ := w.bb(append([]string{"review", "--json"}, args...)...)
	var r procReview
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		w.t.Fatalf("review JSON: %v\n%s", err, out)
	}
	return code, r, out
}

func numberOf(t *testing.T, r procReview, suffix string) string {
	t.Helper()
	for _, it := range r.Items {
		if strings.HasSuffix(it.Path, suffix) {
			return strconv.Itoa(it.N)
		}
	}
	t.Fatalf("no %s in review", suffix)
	return ""
}

// Numbers from a snapshot a newer listing replaced are refused
// (exit 1) and nothing moves.
func TestProcStaleReviewSnapshot(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	_, r1, _ := w.review()
	_, r2, _ := w.review()
	if r1.Review == "" || r1.Review == r2.Review {
		t.Fatalf("snapshots %q %q", r1.Review, r2.Review)
	}
	code, out, errb := w.bb("rm", numberOf(t, r1, ".cache/yarn"), "--review", r1.Review, "--yes", "--json")
	if code != 1 || !strings.Contains(out+errb, "stale") || !pexists(yarn) {
		t.Fatalf("rm with a stale snapshot: %d %s %s", code, out, errb)
	}
	// The latest snapshot works.
	if code, out, errb := w.bb("rm", numberOf(t, r2, ".cache/yarn"), "--review", r2.Review, "--yes", "--json"); code != 0 || pexists(yarn) {
		t.Fatalf("rm with the latest snapshot: %d %s %s", code, out, errb)
	}
}

// A newer snapshot published while rm scanned or waited (after
// it loaded its snapshot) is honored: rm stops with exit 1, nothing moves.
func TestProcSnapshotPublishedWhileRmWaits(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	_, r1, _ := w.review()
	r := w.start("move.before-lock", "rm", numberOf(t, r1, ".cache/yarn"), "--review", r1.Review, "--yes", "--json")
	r.waitPoint("move.before-lock")
	if code, r2, out := w.review(); code != 0 || r2.Review == r1.Review {
		t.Fatalf("second review: %d %s", code, out)
	}
	r.release("move.before-lock")
	code, out, errb := r.wait()
	if code != 1 || !strings.Contains(out+errb, "stale") || !pexists(yarn) {
		t.Fatalf("rm after a newer snapshot: %d %s %s", code, out, errb)
	}
}

// A same-size edit deep inside the item after the listing is a
// change: rm N refuses it (exit 1) and nothing moves.
func TestProcSameSizeNestedEditAfterListing(t *testing.T) {
	w := newProcWorld(t)
	w.twoCaches()
	deep := w.write(".cache/yarn/v6/pkg/index.js", "aaaaaaaaaa")
	_, r1, _ := w.review()
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(deep, []byte("bbbbbbbbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bb("rm", numberOf(t, r1, ".cache/yarn"), "--review", r1.Review, "--yes", "--json")
	if code != 1 || !strings.Contains(out+errb, "changed since") || !pexists(deep) {
		t.Fatalf("rm after a same-size nested edit: %d %s %s", code, out, errb)
	}
}

// A partial review saves no snapshot and prints no numbers.
func TestProcPartialReviewHasNoNumbers(t *testing.T) {
	w := newProcWorld(t)
	w.twoCaches()
	_, good, _ := w.review()
	code, r, out := w.review("--budget", "1ms")
	if code != 1 || r.OK || r.Review != "" {
		t.Fatalf("partial review: %d %s", code, out)
	}
	for _, it := range r.Items {
		if it.N != 0 {
			t.Fatalf("a partial review printed number %d: %s", it.N, out)
		}
	}
	code, text, _ := w.bb("review", "--budget", "1ms")
	if code != 1 || strings.Contains(text, "--review") {
		t.Fatalf("partial review text: %d %s", code, text)
	}
	// The earlier snapshot is still the saved one.
	b, _ := os.ReadFile(filepath.Join(w.Home, ".busboy", "review.json"))
	if !strings.Contains(string(b), good.Review) {
		t.Fatal("a partial review replaced the saved snapshot")
	}
}
