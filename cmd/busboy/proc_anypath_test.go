package main

// Real-process tests for "rm any path": a throwaway
// HOME, the real bb binary, real exit codes and the real filesystem.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (w *procWorld) mkdir(rel string) string {
	w.t.Helper()
	p := filepath.Join(w.Home, rel)
	if err := os.MkdirAll(p, 0o755); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *procWorld) git(dir string, args ...string) {
	w.t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = w.env("")
	if out, err := c.CombinedOutput(); err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// A chosen file and a chosen folder move with
// --yes, with the note; undo puts them back; history shows them as chosen.
func TestProcRmAnyPathFileAndFolder(t *testing.T) {
	w := newProcWorld(t)
	file := w.write("old-export.zip", "zip")
	dir := w.write("notes/old-export/a.txt", "hello")
	dir = filepath.Dir(dir)
	code, out, errb := w.bb("rm", file, dir, "--yes")
	if code != 0 || !strings.Contains(out, "busboy didn't flag this; you are choosing it.") {
		t.Fatalf("rm: %d\n%s\n%s", code, out, errb)
	}
	if pexists(file) || pexists(dir) {
		t.Fatal("chosen items did not move")
	}
	code, out, _ = w.bb("status")
	if code != 0 || !strings.Contains(out, "chosen by you") {
		t.Fatalf("status: %d\n%s", code, out)
	}
	code, out, _ = w.bb("history")
	if code != 0 || !strings.Contains(out, "chosen by you") {
		t.Fatalf("history: %d\n%s", code, out)
	}
	if code, out, errb := w.bb("undo"); code != 0 {
		t.Fatalf("undo: %d %s %s", code, out, errb)
	}
	if !pexists(file) || !pexists(filepath.Join(dir, "a.txt")) {
		t.Fatal("undo did not put the chosen items back")
	}
	// restore by original path works too.
	if code, _, errb := w.bb("rm", dir, "--yes"); code != 0 {
		t.Fatalf("rm again: %d %s", code, errb)
	}
	if code, out, errb := w.bb("restore", dir); code != 0 || !pexists(dir) {
		t.Fatalf("restore: %d %s %s", code, out, errb)
	}
}

// --dry-run shows the note and moves nothing; no
// terminal and no --yes refuses with exit 2; JSON marks the item chosen.
func TestProcRmAnyPathDryRunAndNoTerminal(t *testing.T) {
	w := newProcWorld(t)
	dir := filepath.Dir(w.write("notes/old-export/a.txt", "hello"))
	code, out, _ := w.bb("rm", dir, "--dry-run")
	if code != 0 || !strings.Contains(out, "didn't flag this") || !pexists(dir) {
		t.Fatalf("dry run: %d\n%s", code, out)
	}
	code, out, errb := w.bb("rm", dir)
	if code != 2 || !strings.Contains(out, "didn't flag this") || !strings.Contains(errb, "not confirmed") || !pexists(dir) {
		t.Fatalf("no terminal: %d\n%s\n%s", code, out, errb)
	}
	code, out, _ = w.bb("rm", dir, "--json")
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || code != 2 || m["ok"] != false || !pexists(dir) {
		t.Fatalf("json no --yes: %d %s", code, out)
	}
	code, out, _ = w.bb("rm", dir, "--dry-run", "--json")
	if json.Unmarshal([]byte(out), &m) != nil || code != 0 {
		t.Fatalf("json dry run: %d %s", code, out)
	}
	items, _ := m["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["chosen"] != true {
		t.Fatalf("json plan does not mark the item chosen: %s", out)
	}
}

// Every refusal class exits 1, names the reason, moves nothing.
func TestProcRmAnyPathRefusals(t *testing.T) {
	w := newProcWorld(t)
	outside := filepath.Join(w.Root, "outside")
	if err := os.MkdirAll(filepath.Join(outside, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "a", "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.mkdir("Documents/keep")
	w.mkdir(".busboy/holding")
	w.write("Library/Keychains/login.keychain-db", "k")
	w.write("Library/Containers/com.example.app/Data/x", "x")
	w.write(".ssh/id_ed25519", "k")
	pinned := filepath.Dir(w.write("notes/pinned/a.txt", "p"))
	if code, _, errb := w.bb("protect", pinned); code != 0 {
		t.Fatalf("protect: %s", errb)
	}
	// An open agent session on a project inside a chosen folder.
	proj := w.mkdir("work/area/proj")
	w.git(proj, "init", "-q")
	if code, out, errb := w.bb("start", "--project", proj); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	// A parent symlink that leads outside home, and ".." through a symlink.
	if err := os.Symlink(outside, filepath.Join(w.Home, "outlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "a", "b"), filepath.Join(w.Home, "notes", "deep")); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ arg, want string }{
		{filepath.Join(outside, "a", "x"), "outside your home folder"},
		{w.Home, "your home folder"},
		{filepath.Join(w.Home, "Documents"), "top-level folder"},
		{filepath.Join(w.Home, ".busboy", "holding"), "busboy's own folder"},
		{filepath.Join(w.Home, "Library", "Keychains"), "protected system data"},
		{filepath.Join(w.Home, "Library", "Containers", "com.example.app"), "app's own data folder"},
		{filepath.Join(w.Home, ".ssh"), "keys or credentials"},
		{pinned, "protected"},
		{filepath.Join(w.Home, "work", "area"), "dev session open"},
		{filepath.Join(w.Home, "outlink", "a", "x"), "outside your home folder"},
		{filepath.Join(w.Home, "notes", "deep") + "/../x", "outside your home folder"},
		{filepath.Join(w.Home, "notes", "missing"), "does not exist"},
	}
	for _, c := range cases {
		code, out, errb := w.bb("rm", c.arg, "--yes")
		if code != 1 || !strings.Contains(errb, c.want) {
			t.Errorf("rm %s: want exit 1 with %q, got %d\n%s\n%s", c.arg, c.want, code, out, errb)
		}
	}
	for _, p := range []string{filepath.Join(outside, "a", "x"), filepath.Join(w.Home, "Documents", "keep"), filepath.Join(w.Home, ".busboy", "holding"),
		filepath.Join(w.Home, "Library", "Keychains", "login.keychain-db"), filepath.Join(w.Home, ".ssh", "id_ed25519"), pinned, proj} {
		if !pexists(p) {
			t.Errorf("%s moved", p)
		}
	}
	if b, _ := os.ReadDir(filepath.Join(w.Home, ".busboy", "holding")); len(b) != 0 {
		t.Errorf("a refused rm made a batch: %v", b)
	}
}

// A symlink operand moves the link itself, never its target.
func TestProcRmAnyPathSymlinkOperand(t *testing.T) {
	w := newProcWorld(t)
	target := filepath.Dir(w.write("notes/target/a.txt", "t"))
	link := filepath.Join(w.Home, "notes", "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bb("rm", link, "--yes")
	if code != 0 || !strings.Contains(out, "symlink") {
		t.Fatalf("rm link: %d\n%s\n%s", code, out, errb)
	}
	if pexists(link) || !pexists(filepath.Join(target, "a.txt")) {
		t.Fatal("the link should move and its target stay")
	}
	if code, _, errb := w.bb("undo"); code != 0 {
		t.Fatalf("undo: %s", errb)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("undo did not bring the link back as a link")
	}
}

// A dirty git repo gets a rescue patch before it moves.
func TestProcRmAnyPathDirtyRepoRescue(t *testing.T) {
	w := newProcWorld(t)
	repo := w.mkdir("work/side-project")
	w.git(repo, "init", "-q")
	w.write("work/side-project/a.txt", "one")
	w.git(repo, "add", "a.txt")
	w.git(repo, "commit", "-q", "-m", "first")
	w.write("work/side-project/a.txt", "two")
	w.write(".busboy/settings.json", `{"update_check": false, "protect_days": -1}`)
	code, out, errb := w.bb("rm", repo, "--yes", "--json")
	if code != 0 {
		t.Fatalf("rm dirty repo: %d\n%s\n%s", code, out, errb)
	}
	if pexists(repo) {
		t.Fatal("the repo did not move")
	}
	var m struct {
		Moved []struct {
			Rescue []string `json:"rescue"`
			Chosen bool     `json:"chosen"`
		} `json:"moved"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || len(m.Moved) != 1 || !m.Moved[0].Chosen {
		t.Fatalf("json: %v %s", err, out)
	}
	found := false
	for _, f := range m.Moved[0].Rescue {
		if strings.HasSuffix(f, ".patch") && pexists(f) && strings.HasPrefix(f, filepath.Join(w.Home, ".busboy", "rescue")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no rescue patch: %v", m.Moved[0].Rescue)
	}
	// The plan names the uncommitted work.
	repo2 := w.mkdir("work/other")
	w.git(repo2, "init", "-q")
	w.write("work/other/b.txt", "b")
	w.git(repo2, "add", "b.txt")
	w.git(repo2, "commit", "-q", "-m", "b")
	w.write("work/other/b.txt", "bb")
	code, out, _ = w.bb("rm", repo2, "--dry-run")
	if code != 0 || !strings.Contains(out, "uncommitted or unpushed work") || !strings.Contains(out, "rescue") {
		t.Fatalf("dry run warning: %d\n%s", code, out)
	}
}

// --remember writes remembered.yaml after the move, the next
// review lists the path as a review item, clean never moves it, and a
// broken remembered.yaml exits 2 naming the file.
func TestProcRmAnyPathRemember(t *testing.T) {
	w := newProcWorld(t)
	dir := filepath.Dir(w.write("notes/old-export/a.txt", "hello"))
	if code, out, _ := w.bb("rm", dir, "--dry-run", "--remember"); code != 0 || !strings.Contains(out, "Would remember") || pexists(filepath.Join(w.Home, ".busboy", "remembered.yaml")) {
		t.Fatalf("dry run remember: %d %s", code, out)
	}
	if code, out, errb := w.bb("rm", "1", "--review", "abc123", "--remember"); code != 2 {
		t.Fatalf("--remember with a number: %d %s %s", code, out, errb)
	}
	code, out, errb := w.bb("rm", dir, "--yes", "--remember")
	if code != 0 || !strings.Contains(out, "Remembered") {
		t.Fatalf("rm --remember: %d\n%s\n%s", code, out, errb)
	}
	b, err := os.ReadFile(filepath.Join(w.Home, ".busboy", "remembered.yaml"))
	if err != nil || !strings.Contains(string(b), "old-export") || !strings.Contains(string(b), "added:") || !strings.Contains(string(b), "version:") {
		t.Fatalf("remembered.yaml: %v\n%s", err, b)
	}
	if code, _, errb := w.bb("undo"); code != 0 {
		t.Fatalf("undo: %s", errb)
	}
	code, out, _ = w.bb("review")
	if code != 0 || !strings.Contains(out, "old-export") || !strings.Contains(out, "remember") {
		t.Fatalf("review does not list the remembered path: %d\n%s", code, out)
	}
	if code, out, _ := w.bb("clean", "--yes", "--include-review"); code > 1 || !pexists(dir) {
		t.Fatalf("clean moved a remembered path: %d %s", code, out)
	}
	code, out, _ = w.bb("rm", dir, "--yes", "--remember")
	if code != 0 || !strings.Contains(out, "already remembered") {
		t.Fatalf("remember twice: %d %s", code, out)
	}
	w.write(".busboy/remembered.yaml", "remembered: [\n")
	code, out, errb = w.bb("review")
	if code != 2 || !strings.Contains(out+errb, "remembered.yaml") {
		t.Fatalf("broken remembered.yaml: %d\n%s\n%s", code, out, errb)
	}
}
