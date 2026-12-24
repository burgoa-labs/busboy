package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stats --png onto an existing file
// and onto a symlink refuses with exit 1 and changes nothing; --force
// replaces a regular file but never writes through a symlink; with --json the
// result is one object and no "Wrote" line.
func TestStatsPNGExistingFileAndSymlink(t *testing.T) {
	f := optOutFixture(t)
	existing := filepath.Join(f.Root, "stats.png")
	os.WriteFile(existing, []byte("mine"), 0o644)
	code, out, errb := bb(t, "stats", "--png", existing)
	if code != 1 || !strings.Contains(errb, "already exists") {
		t.Fatalf("existing: exit %d\n%s\n%s", code, out, errb)
	}
	if b, _ := os.ReadFile(existing); string(b) != "mine" {
		t.Fatalf("existing file overwritten: %q", b)
	}
	victim := filepath.Join(f.Root, "victim.txt")
	os.WriteFile(victim, []byte("victim"), 0o644)
	link := filepath.Join(f.Root, "link.png")
	os.Symlink(victim, link)
	dangling := filepath.Join(f.Root, "dangling.png")
	os.Symlink(filepath.Join(f.Root, "made-by-busboy"), dangling)
	for _, args := range [][]string{{"--png", link}, {"--png", link, "--force"}, {"--png", dangling}, {"--png", dangling, "--force"}} {
		code, out, errb := bb(t, append([]string{"stats"}, args...)...)
		if code != 1 || !strings.Contains(errb, "symlink") {
			t.Fatalf("%v: exit %d\n%s\n%s", args, code, out, errb)
		}
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatalf("wrote through symlink: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(f.Root, "made-by-busboy")); err == nil {
		t.Fatal("dangling symlink target created")
	}
	// --json: one object, ok false, exit 1, nothing else on stdout.
	code, out, _ = bb(t, "stats", "--png", existing, "--json")
	var m map[string]any
	if code != 1 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false || !strings.Contains(m["error"].(string), "exists") {
		t.Fatalf("json refusal: exit %d %q", code, out)
	}
	// --force replaces a regular file atomically; --json carries the path.
	code, out, _ = bb(t, "stats", "--png", existing, "--force", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &m) != nil || strings.Contains(out, "Wrote") {
		t.Fatalf("force json: exit %d %q", code, out)
	}
	if files, _ := m["files"].(map[string]any); files["png"] != existing {
		t.Fatalf("files field: %v", m["files"])
	}
	if b, _ := os.ReadFile(existing); string(b) == "mine" || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Fatal("--force did not replace the file with a PNG")
	}
}

// map --png and --out refuse an existing file or a symlink
// unless --force (and never a symlink).
func TestMapFilesNoClobber(t *testing.T) {
	f := optOutFixture(t)
	dir := filepath.Join(f.Home, "code")
	existing := filepath.Join(f.Root, "map.png")
	os.WriteFile(existing, []byte("mine"), 0o644)
	code, _, errb := bb(t, "map", dir, "--no-scan", "--png", existing)
	if code != 1 {
		t.Fatalf("map --png existing: exit %d %s", code, errb)
	}
	if b, _ := os.ReadFile(existing); string(b) != "mine" {
		t.Fatal("map overwrote a file")
	}
	if code, _, errb := bb(t, "map", dir, "--no-scan", "--png", existing, "--force"); code != 0 {
		t.Fatalf("map --force: exit %d %s", code, errb)
	}
	victim := filepath.Join(f.Root, "victim.html")
	os.WriteFile(victim, []byte("victim"), 0o644)
	link := filepath.Join(f.Root, "out.html")
	os.Symlink(victim, link)
	if code, _, _ := bb(t, "map", dir, "--no-scan", "--out", link, "--force"); code != 1 {
		t.Fatalf("map --out symlink --force: exit %d", code)
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatal("map wrote through a symlink")
	}
}

// A browser that can't be opened is a failure (exit 1) that
// says so, and the written HTML is named.
func TestStatsOpenFailureIsReported(t *testing.T) {
	optOutFixture(t)
	o := openTarget
	openTarget = func(string) error { return errors.New("no browser") }
	t.Cleanup(func() { openTarget = o })
	code, out, _ := bb(t, "stats", "--open", "--json")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || code != 1 || m["ok"] != false || m["failed"] != "open" || !strings.Contains(m["error"].(string), "no browser") {
		t.Fatalf("open failure: %d %s", code, out)
	}
	if files, _ := m["files"].(map[string]any); files["html"] == nil {
		t.Fatalf("written HTML not named: %s", out)
	}
}

// A generated share name never replaces a file, even under
// map --force: a collision gets the next suffix.
func TestGeneratedNamesIgnoreForce(t *testing.T) {
	dir := t.TempDir()
	mapForce = true
	t.Cleanup(func() { mapForce = false })
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p1, err1 := writeNew(dir, "map", ".png", now, []byte("one"))
	p2, err2 := writeNew(dir, "map", ".png", now, []byte("two"))
	if err1 != nil || err2 != nil || p1 == p2 || !strings.HasSuffix(p2, "-2.png") {
		t.Fatalf("%q %v %q %v", p1, err1, p2, err2)
	}
	if b, _ := os.ReadFile(p1); string(b) != "one" {
		t.Fatalf("first file replaced: %q", b)
	}
}
