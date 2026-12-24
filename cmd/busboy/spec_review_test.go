package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

func reviewArgs(t *testing.T, args ...string) reviewJSON {
	t.Helper()
	code, out, errb := bb(t, append([]string{"review", "--json"}, args...)...)
	if code != 0 {
		t.Fatalf("review %v exit %d: %s %s", args, code, out, errb)
	}
	var r reviewJSON
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// review prints a snapshot id; numbers need it
// (exit 2 without); a stale or unknown id is refused with exit 1 and moves
// nothing; a filtered listing numbers only what it showed.
func TestReviewNumbersBoundToSnapshot(t *testing.T) {
	f := cacheFixture(t)
	bun := filepath.Join(f.Home, ".bun/install/cache")
	first := review(t)
	if len(first.Review) != 6 {
		t.Fatalf("no snapshot id in review JSON: %q", first.Review)
	}
	code, out, _ := bb(t, "review")
	if code != 0 || !strings.Contains(out, "review ") || !strings.Contains(out, "--review ") {
		t.Fatalf("text review lacks the snapshot id and the rm command:\n%s", out)
	}
	// The text listing saved a newer snapshot; the JSON one is now stale.
	latest, _ := clean.LoadReview()
	if latest.ID == first.Review {
		t.Fatal("each listing gets a new snapshot id")
	}
	n, _, _ := first.bySuffix(t, ".bun/install/cache")
	code, _, errb := bb(t, "rm", itoa(n), "--yes")
	if code != 2 || !strings.Contains(errb, "--review") {
		t.Fatalf("number without --review: exit %d %s", code, errb)
	}
	code, out, _ = bb(t, "rm", itoa(n), "--review", first.Review, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "is stale; run") {
		t.Fatalf("stale snapshot: exit %d %s", code, out)
	}
	code, out, _ = bb(t, "rm", itoa(n), "--review", "ffffff", "--yes", "--json")
	if code != 1 || !strings.Contains(out, "is stale") {
		t.Fatalf("unknown snapshot: exit %d %s", code, out)
	}
	if _, err := os.Stat(bun); err != nil {
		t.Fatal("a stale number moved something")
	}
	// Filtered listing: only the review tier is numbered, 1..k.
	filtered := reviewArgs(t, "--tier", "review")
	for i, it := range filtered.Items {
		if it.N != i+1 || it.Tier != "review" {
			t.Fatalf("filtered numbering: %+v", filtered.Items)
		}
	}
	saved, _ := clean.LoadReview()
	if saved.ID != filtered.Review || len(saved.Items) != len(filtered.Items) {
		t.Fatalf("saved snapshot has hidden rows: %d saved, %d shown", len(saved.Items), len(filtered.Items))
	}
	hidden := strconv.Itoa(len(filtered.Items) + 1)
	code, out, _ = bb(t, "rm", hidden, "--review", filtered.Review, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "was not shown") {
		t.Fatalf("hidden number: exit %d %s", code, out)
	}
	// The current snapshot works; an id without --review works when it is one current item.
	full := review(t)
	n, _, _ = full.bySuffix(t, ".bun/install/cache")
	_, yarnID, _ := full.bySuffix(t, ".cache/yarn")
	code, out, errb = bb(t, "rm", itoa(n), "--review", full.Review, "--yes", "--json")
	if code != 0 {
		t.Fatalf("current snapshot: exit %d %s %s", code, out, errb)
	}
	code, out, errb = bb(t, "rm", yarnID, "--yes", "--json")
	if code != 0 {
		t.Fatalf("id without --review: exit %d %s %s", code, out, errb)
	}
}

// The snapshot records each item's identity: the same path now naming
// another folder (same size, same mtime) is refused.
func TestReviewNumberRefusesReplacedObject(t *testing.T) {
	f := cacheFixture(t)
	r := review(t)
	n, _, _ := r.bySuffix(t, ".cache/yarn")
	yarn := filepath.Join(f.Home, ".cache/yarn")
	fi, _ := os.Stat(yarn)
	afi, _ := os.Stat(filepath.Join(yarn, "a"))
	tmp := yarn + ".new"
	os.MkdirAll(tmp, 0o755)
	data, _ := os.ReadFile(filepath.Join(yarn, "a"))
	os.WriteFile(filepath.Join(tmp, "a"), data, 0o644)
	os.Chtimes(filepath.Join(tmp, "a"), afi.ModTime(), afi.ModTime())
	os.RemoveAll(yarn)
	os.Rename(tmp, yarn)
	os.Chtimes(yarn, fi.ModTime(), fi.ModTime())
	code, out, _ := bb(t, "rm", itoa(n), "--review", r.Review, "--yes", "--json")
	if code != 1 || !strings.Contains(out, "replaced since") {
		t.Fatalf("replaced folder: exit %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(yarn, "a")); err != nil {
		t.Fatal("replaced folder moved")
	}
}

// done prints its rows with numbers under a saved snapshot id.
func TestDoneSavesSnapshot(t *testing.T) {
	f := cacheFixture(t)
	proj := filepath.Join(f.Home, "code", "app")
	projectArtifact(t, proj, 0)
	os.RemoveAll(filepath.Join(proj, ".next"))
	if code, out, errb := bb(t, "start", "--project", proj, "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	projectArtifact(t, proj, 200000)
	ageProject(t, proj)
	code, out, errb := bb(t, "done", "--project", proj, "--json")
	if code != 0 {
		t.Fatalf("done: %d %s %s", code, out, errb)
	}
	var d struct {
		Review  string `json:"review"`
		Changes []struct {
			N    int    `json:"n"`
			Path string `json:"path"`
		} `json:"changes"`
	}
	json.Unmarshal([]byte(out), &d)
	saved, ok := clean.LoadReview()
	if len(d.Changes) == 0 || !ok || saved.ID != d.Review || saved.Source != "done" || d.Changes[0].N != 1 {
		t.Fatalf("done snapshot: %+v saved %+v", d, saved)
	}
}

// projectArtifact puts an old, gitignored .next folder of n bytes in the git
// project proj (made if missing): a safe in-project item that appears after
// bb start.
func projectArtifact(t *testing.T, proj string, n int) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(proj, ".git")); err != nil {
		os.MkdirAll(proj, 0o755)
		os.WriteFile(filepath.Join(proj, "README.md"), []byte("app"), 0o644)
		os.WriteFile(filepath.Join(proj, ".gitignore"), []byte(".next/\n"), 0o644)
		for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "init"}} {
			c := exec.Command("git", append([]string{"-C", proj, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s", a, out)
			}
		}
	}
	gi := filepath.Join(proj, ".gitignore")
	old, _ := os.ReadFile(gi)
	if !strings.Contains(string(old), ".next/") {
		os.WriteFile(gi, append(old, []byte("\n.next/\n")...), 0o644)
	}
	dir := filepath.Join(proj, ".next")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "x"), make([]byte, n), 0o644)
	then := time.Now().Add(-5 * 24 * time.Hour)
	os.Chtimes(filepath.Join(dir, "x"), then, then)
	os.Chtimes(dir, then, then)
	return dir
}

// A map's confirmed selection is bound to the item's full
// identity: a same-size edit deep inside after the map was made is refused,
// and nothing moves.
func TestMapSelectionBoundToFullIdentity(t *testing.T) {
	f := cacheFixture(t)
	yarn := filepath.Join(f.Home, ".cache/yarn")
	deep := filepath.Join(yarn, "v6", "pkg", "index.js")
	os.MkdirAll(filepath.Dir(deep), 0o755)
	os.WriteFile(deep, []byte("aaaaaaaaaa"), 0o644)
	code, out, _ := bb(t, "scan", "--json")
	var rep struct {
		Items []core.Item `json:"items"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
		t.Fatalf("scan: %d %s", code, out)
	}
	mv := newMapMover(rep.Items)
	time.Sleep(20 * time.Millisecond)
	os.WriteFile(deep, []byte("bbbbbbbbbb"), 0o644) // same size, new content
	res, err := mv.remove([]string{yarn}, false)
	if err != nil || res.OK || len(res.Moved) != 0 || len(res.Refused) != 1 {
		t.Fatalf("map remove after a nested edit: %+v %v", res, err)
	}
	if _, err := os.Stat(deep); err != nil {
		t.Fatal("moved an item that changed after the map was made")
	}
}
