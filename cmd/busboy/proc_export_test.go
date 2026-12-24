package main

// Real-process tests for files busboy writes.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stats --png onto an existing file and onto a symlink (live
// or dangling) refuses with exit 1 and changes nothing, with or without
// --force for the symlink; --force replaces a regular file.
func TestProcStatsPNGOntoExistingFileAndSymlink(t *testing.T) {
	w := newProcWorld(t)
	existing := w.write("out/stats.png", "mine")
	victim := w.write("victim.txt", "victim")
	link := filepath.Join(w.Home, "out", "link.png")
	os.Symlink(victim, link)
	dangling := filepath.Join(w.Home, "out", "dangling.png")
	os.Symlink(filepath.Join(w.Home, "made-by-busboy"), dangling)
	if code, _, errb := w.bb("stats", "--png", existing); code != 1 || !strings.Contains(errb, "already exists") {
		t.Fatalf("existing: %d %s", code, errb)
	}
	for _, args := range [][]string{{link}, {link, "--force"}, {dangling}, {dangling, "--force"}} {
		if code, _, errb := w.bb(append([]string{"stats", "--png"}, args...)...); code != 1 || !strings.Contains(errb, "symlink") {
			t.Fatalf("%v: %d %s", args, code, errb)
		}
	}
	if b, _ := os.ReadFile(existing); string(b) != "mine" {
		t.Fatalf("existing changed: %q", b)
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatalf("wrote through a symlink: %q", b)
	}
	if pexists(filepath.Join(w.Home, "made-by-busboy")) {
		t.Fatal("a dangling symlink's target was created")
	}
	if code, _, errb := w.bb("stats", "--png", existing, "--force"); code != 0 {
		t.Fatalf("--force: %d %s", code, errb)
	}
	if b, _ := os.ReadFile(existing); !strings.HasPrefix(string(b), "\x89PNG") {
		t.Fatal("--force did not replace the file")
	}
}

// A symlinked folder on the way to an output file is not followed:
// stats and map refuse, exit 1, and nothing appears where it points.
func TestProcExportRefusesSymlinkedParent(t *testing.T) {
	w := newProcWorld(t)
	real := filepath.Join(w.Home, "real")
	os.MkdirAll(real, 0o755)
	via := filepath.Join(w.Home, "via")
	os.Symlink(real, via)
	for _, args := range [][]string{
		{"stats", "--png", filepath.Join(via, "s.png")},
		{"stats", "--html", filepath.Join(via, "s.html"), "--force"},
		{"map", "--no-scan", "--png", filepath.Join(via, "m.png"), filepath.Join(w.Home, "code")},
		{"map", "--no-scan", "--out", filepath.Join(via, "m.html"), "--force", filepath.Join(w.Home, "code")},
	} {
		if code, out, errb := w.bb(args...); code != 1 || !strings.Contains(out+errb, "symlink") {
			t.Fatalf("%v: %d %s %s", args, code, out, errb)
		}
	}
	if ents, _ := os.ReadDir(real); len(ents) != 0 {
		t.Fatalf("wrote through a symlinked folder: %v", ents)
	}
}

// A PNG published before the HTML failed is reported as
// written, the failing file is named, and with --json it is one object.
func TestProcStatsHTMLFailsAfterPNG(t *testing.T) {
	w := newProcWorld(t)
	png := filepath.Join(w.Home, "out", "s.png")
	html := w.write("out/s.html", "mine")
	code, out, _ := w.bb("stats", "--png", png, "--html", html, "--json")
	var m struct {
		OK     bool              `json:"ok"`
		Error  string            `json:"error"`
		Failed string            `json:"failed"`
		Files  map[string]string `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 1 || m.OK || m.Failed != "html" || m.Files["png"] != png ||
		!strings.Contains(m.Error, "PNG was written to "+png) {
		t.Fatalf("json: %d %v %s", code, err, out)
	}
	os.Remove(png)
	code, out, errb := w.bb("stats", "--png", png, "--html", html)
	if code != 1 || !strings.Contains(out, "Wrote "+png) || !strings.Contains(errb, "html") || !strings.Contains(errb, "PNG was written") {
		t.Fatalf("text: %d %s %s", code, out, errb)
	}
	if b, _ := os.ReadFile(html); string(b) != "mine" {
		t.Fatalf("html replaced: %q", b)
	}
}

// Saving the price fails with --json: one object, ok false, exit 1.
func TestProcStatsPriceSaveFailureJSON(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder")
	}
	w := newProcWorld(t)
	dir := filepath.Join(w.Home, ".busboy")
	os.Remove(filepath.Join(dir, "settings.json"))
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	code, out, _ := w.bb("stats", "--price-per-gb", "0.05", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 1 || m["ok"] != false || !strings.Contains(m["error"].(string), "price") {
		t.Fatalf("price save failure: %d %v %s", code, err, out)
	}
}
