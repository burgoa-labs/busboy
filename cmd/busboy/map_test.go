package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func TestCLIMapWritesHTMLAndNeverOverwrites(t *testing.T) {
	f := testfix.New(t)
	f.Repo("app")
	out := filepath.Join(f.Root, "maps", "m.html")
	var so, se bytes.Buffer
	// path first, flags after: "busboy map <path> --no-open"
	code := run([]string{"map", f.Home, "--no-scan", "--no-open", "--out", out}, &so, &se)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if !strings.HasPrefix(so.String(), out+"\n") {
		t.Fatalf("stdout should start with the path: %q", so.String())
	}
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "id=\"tiles\"") || strings.Contains(strings.ToLower(string(b)), "http") {
		t.Fatalf("bad html: %v", err)
	}
	before, _ := os.ReadFile(out)
	so.Reset()
	se.Reset()
	if code := run([]string{"map", f.Home, "--no-scan", "--no-open", "--out", out}, &so, &se); code == 0 {
		t.Fatal("second run must refuse to overwrite")
	}
	after, _ := os.ReadFile(out)
	if !bytes.Equal(before, after) {
		t.Fatal("existing file was modified")
	}
}

func TestCLIMapDefaultsToHomeAndJSONOverlay(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	var so, se bytes.Buffer
	code := run([]string{"map", "--json", "--no-open", "--config", cfg, "--roots", filepath.Join(f.Home, "code", "app-worktrees")}, &so, &se)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	var m diskmap.Map
	if err := json.Unmarshal(so.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.Root != f.Home || m.Schema != diskmap.SchemaVersion || !m.Overlay {
		t.Fatalf("root=%s overlay=%v", m.Root, m.Overlay)
	}
	n := m.Find(wt)
	if n == nil || n.Verdict == "" || len(n.Reasons) == 0 {
		t.Fatalf("worktree node missing verdict overlay: %+v", n)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.Home, ".busboy")); len(entries) != 0 {
		t.Fatal("--json must not write files")
	}
}
