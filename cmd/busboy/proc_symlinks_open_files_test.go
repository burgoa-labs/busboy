package main

// Real-process regression tests: the one path checker walks
// every path part by part (a folder busboy may not search before ".." is
// refused), output paths never go through a symlink, reserved
// folders are reserved where they really are, suggested commands
// name absolute paths, remembered.yaml refuses merges and aliases, restore PATH/. for a held folder, open files make a folder in
// use, remembered paths matched by a differently spelled
// rule, sessions started by an earlier build, and the smaller contract
// items. Each runs the real bb binary in a throwaway HOME.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// bbAt runs bb with its working folder set to dir.
func (w *procWorld) bbAt(dir string, args ...string) (int, string, string) {
	w.t.Helper()
	c := w.cmd("", args...)
	c.Dir = dir
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	return exitCode(w.t, err), out.String(), errb.String()
}

// A folder busboy may not search, before "..", can't be followed.
// A forced export through it never replaces the file, an unprotect through
// it never removes the pin, and every other path-taking command refuses it.
func TestProcUnsearchableBeforeDotDot(t *testing.T) {
	w := newProcWorld(t)
	if os.Geteuid() == 0 {
		t.Skip("root searches a chmod 000 folder")
	}
	n := filepath.Join(w.Home, "notes")
	html := w.write("notes/report.html", "ORIGINAL")
	txt := w.write("notes/report.txt", "pinned")
	w.write("notes/old/a.bin", "x")
	if code, out, errb := w.bb("protect", "~/notes/report.txt"); code != 0 {
		t.Fatalf("protect: %d\n%s\n%s", code, out, errb)
	}
	// Something in holding, so restore gets as far as the path.
	w.write("notes/held.txt", "h")
	if code, out, errb := w.bb("rm", "~/notes/held.txt", "--yes", "--json"); code != 0 {
		t.Fatalf("rm: %d\n%s\n%s", code, out, errb)
	}
	blocked := filepath.Join(n, "blocked")
	if err := os.MkdirAll(filepath.Join(blocked, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })

	for _, args := range [][]string{
		{"stats", "--html", "~/notes/blocked/../report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/blocked/../report.html", "--force"},
		{"stats", "--png", "~/notes/blocked/../report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/blocked/in/../../report.html", "--force", "--json"},
		{"map", n + "/old", "--no-scan", "--no-open", "--out", "~/notes/blocked/../report.html", "--force"},
		{"map", n + "/old", "--no-scan", "--html", "~/notes/blocked/../report.html", "--force"},
		{"unprotect", "~/notes/blocked/../report.txt", "--json"},
		{"unprotect", "~/notes/blocked/../report.txt"},
		{"unprotect", n + "/blocked/../report.txt", "--json"},
		{"protect", "~/notes/blocked/../old", "--json"},
		{"rm", "~/notes/blocked/../old", "--yes", "--json"},
		{"restore", "~/notes/blocked/../old"},
		{"clean", "~/notes/blocked/../old", "--dry-run"},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if args[len(args)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		}
		if !strings.Contains(out+errb, "permission denied") {
			t.Fatalf("%v: the reason does not say the folder can't be searched\n%s\n%s", args, out, errb)
		}
		if b, _ := os.ReadFile(html); string(b) != "ORIGINAL" {
			t.Fatalf("%v replaced ~/notes/report.html", args)
		}
		if !strings.Contains(pinsOf(t, w), txt) {
			t.Fatalf("%v removed the pin on ~/notes/report.txt", args)
		}
		if !pexists(filepath.Join(n, "old/a.bin")) {
			t.Fatalf("%v moved ~/notes/old", args)
		}
	}
	// The pin itself, named plainly, still comes off.
	if code, out, errb := w.bb("unprotect", "~/notes/report.txt", "--json"); code != 0 || strings.Contains(pinsOf(t, w), txt) {
		t.Fatalf("unprotect the real path: %d\n%s\n%s", code, out, errb)
	}
}

// An output path that goes through a symlink, before ".."
// or as a folder on the way, is refused before anything is written; a
// final symlink is never written through.
func TestProcOutputThroughSymlinkRefused(t *testing.T) {
	w := newProcWorld(t)
	n := filepath.Join(w.Home, "notes")
	victim := w.write("notes/report.html", "ORIGINAL")
	inside := w.write("notes/real/report.html", "INSIDE")
	w.write("notes/old/a.bin", "x")
	if err := os.Symlink(filepath.Join(n, "real"), filepath.Join(n, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(n, "final.html")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"stats", "--html", "~/notes/link/../report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/link/report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/final.html", "--force", "--json"},
		{"stats", "--png", "~/notes/link/../report.html", "--force", "--json"},
		{"map", n + "/old", "--no-scan", "--no-open", "--out", "~/notes/link/../report.html", "--force"},
		{"map", n + "/old", "--no-scan", "--html", "~/notes/link/report.html", "--force"},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if args[len(args)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		}
		if !strings.Contains(out+errb, "symlink") {
			t.Fatalf("%v: the reason does not name the symlink\n%s\n%s", args, out, errb)
		}
		if b, _ := os.ReadFile(victim); string(b) != "ORIGINAL" {
			t.Fatalf("%v replaced ~/notes/report.html", args)
		}
		if b, _ := os.ReadFile(inside); string(b) != "INSIDE" {
			t.Fatalf("%v replaced ~/notes/real/report.html", args)
		}
		if fi, err := os.Lstat(filepath.Join(n, "final.html")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%v replaced the final symlink", args)
		}
	}
}

// start --config reads and saves the same file, the one the system
// reaches: a symlink before ".." is followed, never cleaned away.
func TestProcStartConfigSavedAsRead(t *testing.T) {
	w := newProcWorld(t)
	def, err := os.ReadFile(filepath.Join(w.Home, ".busboy/config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	real := w.write("other/busboy.yaml", string(def))
	w.write("cfgs/busboy.yaml", "not: [valid")
	if err := os.MkdirAll(filepath.Join(w.Home, "other/sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.Home, "other/sub"), filepath.Join(w.Home, "cfgs/link")); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(w.Home, "code/app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bb("start", "--project", app, "--config", "~/cfgs/link/../busboy.yaml", "--json")
	if code != 0 {
		t.Fatalf("start --config through a symlink before ..: %d\n%s\n%s", code, out, errb)
	}
	files := w.sessionFiles()
	if len(files) != 1 {
		t.Fatalf("sessions: %v", files)
	}
	b, _ := os.ReadFile(filepath.Join(w.Home, ".busboy/sessions", files[0]))
	var s struct {
		Config string `json:"config"`
	}
	if json.Unmarshal(b, &s) != nil || s.Config != real {
		t.Fatalf("start saved config %q; want %q (the file it read)\n%s", s.Config, real, b)
	}
	// A config path that can't be followed is refused, not cleaned.
	if code, out, errb := w.bb("start", "--project", app, "--config", "~/cfgs/missing/../busboy.yaml", "--json"); code != 2 {
		t.Fatalf("start --config through a missing folder: want exit 2, got %d\n%s\n%s", code, out, errb)
	}
}

// A reserved folder relocated by a symlink is reserved
// where it really is. ~/.ssh -> ~/private/keys: rm and clean refuse
// ~/.ssh/project/node_modules and the same folder named at its real place,
// with --reinstall-ok too; an unnamed clean never moves a rule item there.
// A custom rule can't reach ~/Library/Developer either.
func TestProcRelocatedCredentialFolder(t *testing.T) {
	w := newProcWorld(t)
	keys := filepath.Join(w.Home, "private/keys")
	w.write("private/keys/project/package.json", "{}")
	nm := w.write("private/keys/project/node_modules/left-pad/index.js", "module.exports = 1")
	if err := os.Symlink(keys, filepath.Join(w.Home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"~/.ssh/project/node_modules", "~/private/keys/project/node_modules", keys + "/project/node_modules", "~/private/keys/project", "~/private/keys"} {
		for _, extra := range [][]string{{"--yes", "--reinstall-ok"}, {"--yes", "--reinstall-ok", "--json"}, {"--dry-run"}} {
			full := append([]string{"rm", a}, extra...)
			code, out, errb := w.bb(full...)
			if code != 1 || !strings.Contains(out+errb, "keys or credentials") {
				t.Fatalf("%v: want exit 1 with the reserved-folder reason, got %d\n%s\n%s", full, code, out, errb)
			}
		}
		if code, out, errb := w.bb("clean", a, "--yes", "--json"); code != 1 || !strings.Contains(out+errb, "keys or credentials") {
			t.Fatalf("clean %s --yes: want exit 1, got %d\n%s\n%s", a, code, out, errb)
		}
	}
	if !pexists(nm) {
		t.Fatal("a node_modules inside the relocated ~/.ssh moved")
	}
	// Rules that match inside the relocated folder and inside
	// ~/Library/Developer: an unnamed clean --yes and quick --yes never move
	// them (the engine gate).
	cfgPath := filepath.Join(w.Home, ".busboy/config.yaml")
	cfg, _ := os.ReadFile(cfgPath)
	rule := "categories:\n" +
		"  - id: test.keys_cache\n    labels: {en: \"Test cache\"}\n    safety_class: S1\n    verdict: removable\n    confirmed: true\n    reason: \"test\"\n    match:\n      paths: [\"~/private/keys/*/cache\"]\n      type: dir\n\n" +
		"  - id: test.dev_cache\n    labels: {en: \"Test dev cache\"}\n    safety_class: S1\n    verdict: removable\n    confirmed: true\n    reason: \"test\"\n    match:\n      paths: [\"~/Library/Developer/CoreSimulator/*\"]\n      type: dir\n\n"
	w.write(".busboy/config.yaml", strings.Replace(string(cfg), "categories:\n", rule, 1))
	cache := w.write("private/keys/project/cache/blob.bin", strings.Repeat("x", 4000))
	dev := w.write("Library/Developer/CoreSimulator/Devices/d.bin", strings.Repeat("d", 4000))
	for _, args := range [][]string{{"clean", "--yes", "--json"}, {"quick", "--yes", "--json"}} {
		code, out, errb := w.bb(args...)
		if !pexists(cache) || !pexists(dev) {
			t.Fatalf("%v moved a rule item in a reserved place: %d\n%s\n%s", args, code, out, errb)
		}
	}
	for _, a := range []string{"~/.ssh/project/cache", "~/private/keys/project/cache"} {
		if code, out, errb := w.bb("rm", a, "--yes", "--json"); code != 1 || !strings.Contains(out, "keys or credentials") {
			t.Fatalf("rm %s: %d\n%s\n%s", a, code, out, errb)
		}
	}
	if code, out, errb := w.bb("rm", "~/Library/Developer/CoreSimulator/Devices", "--yes", "--json"); code != 1 || !strings.Contains(out, "developer data") {
		t.Fatalf("rm a rule item in ~/Library/Developer: %d\n%s\n%s", code, out, errb)
	}
	if !pexists(cache) || !pexists(dev) {
		t.Fatal("a rule item in a reserved place moved")
	}
}

// A dry run of a relative operand suggests the path from
// $HOME (~/...), quoted; run from a folder that has its own .cache/yarn,
// the suggested command moves the folder that was shown, not that one. The
// MCP clean_plan command is absolute too.
func TestProcSuggestedCommandIsAbsolute(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	other := filepath.Join(w.Home, "code/proj")
	decoy := w.write("code/proj/.cache/yarn/decoy.bin", strings.Repeat("z", 3000))
	code, out, errb := w.bbAt(w.Home, "clean", ".cache/yarn", "--dry-run")
	if code != 0 {
		t.Fatalf("clean .cache/yarn --dry-run: %d\n%s\n%s", code, out, errb)
	}
	m := regexp.MustCompile(`(\S+) clean '([^']*)' --yes`).FindStringSubmatch(out)
	if m == nil || m[2] != "~/.cache/yarn" {
		t.Fatalf("the suggestion does not name '~/.cache/yarn':\n%s", out)
	}
	// Run the suggested command, as printed, from the other folder.
	code, out, errb = w.bbAt(other, "clean", m[2], "--yes", "--json")
	if code != 0 {
		t.Fatalf("the suggested command from another folder: %d\n%s\n%s", code, out, errb)
	}
	if pexists(yarn) {
		t.Fatalf("the suggested command did not move %s:\n%s", yarn, out)
	}
	if !pexists(decoy) {
		t.Fatalf("the suggested command moved the other folder's .cache/yarn:\n%s", out)
	}
	// A path outside $HOME is suggested in full.
	if s := scopedCleanCommand("bb", []string{"/private/tmp/x y"}, false, "", ""); s != "bb clean '/private/tmp/x y' --yes" {
		t.Fatalf("outside $HOME: %s", s)
	}

	// MCP: the server's working folder is $HOME; a relative path in the
	// plan comes back absolute (or ~/) in the command.
	w.twoCaches()
	r := mcpCall(t, w, "clean_plan", map[string]any{"paths": []string{".cache/yarn"}})
	sc, _ := r["structuredContent"].(map[string]any)
	cmd, _ := sc["command"].(string)
	if !strings.Contains(cmd, "clean '~/.cache/yarn' --yes") || strings.Contains(cmd, "'.cache/yarn'") {
		t.Fatalf("MCP clean_plan command is not absolute: %q\n%v", cmd, r)
	}
}

// A remembered.yaml whose list comes through a YAML merge
// (with a null entry), an alias or an anchor is a config error: exit 2
// naming the file, and the file is never rewritten.
func TestProcRememberedMergeKeyFailsLoudly(t *testing.T) {
	for name, content := range map[string]string{
		"merge-null": "<<: {remembered: [{path: ~/notes/old-export, match: exact, added: 2026-12-21T00:00:00Z, version: 1.0.0}, null]}\n",
		"merge":      "<<: {remembered: [{path: ~/notes/old-export, match: exact, added: 2026-12-21T00:00:00Z, version: 1.0.0}]}\n",
		"alias":      "base: &b\n  - path: ~/notes/old-export\n    match: exact\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\nremembered: *b\n",
	} {
		t.Run(name, func(t *testing.T) {
			w := newProcWorld(t)
			w.write("notes/old-export/a.txt", "x")
			w.write("notes/new/b.txt", "y")
			rp := w.write(".busboy/remembered.yaml", content)
			for _, args := range [][]string{
				{"review", "--json"}, {"review"}, {"scan", "--json"},
				{"rm", "~/notes/new", "--yes", "--remember", "--json"},
				{"rm", "~/notes/new", "--yes", "--remember"},
			} {
				code, out, errb := w.bb(args...)
				if code != 2 || !strings.Contains(out+errb, "remembered.yaml") {
					t.Fatalf("%v: want exit 2 naming remembered.yaml, got %d\n%s\n%s", args, code, out, errb)
				}
			}
			if b, _ := os.ReadFile(rp); string(b) != content {
				t.Fatalf("remembered.yaml was rewritten:\n%s", b)
			}
			if !pexists(filepath.Join(w.Home, "notes/new/b.txt")) {
				t.Fatal("rm moved something with a broken remembered.yaml")
			}
		})
	}
}

// restore PATH/. and PATH/ name a held folder (it is not on disk
// while held); for a held file they are still refused.
func TestProcRestoreHeldFolderWithDot(t *testing.T) {
	w := newProcWorld(t)
	for _, suffix := range []string{"/.", "/", "/./"} {
		dir := filepath.Join(w.Home, "notes/dir")
		w.write("notes/dir/a.txt", "a")
		if code, out, errb := w.bb("rm", "~/notes/dir", "--yes", "--json"); code != 0 || pexists(dir) {
			t.Fatalf("rm the folder: %d\n%s\n%s", code, out, errb)
		}
		code, out, errb := w.bb("restore", "~/notes/dir"+suffix)
		if code != 0 || !pexists(filepath.Join(dir, "a.txt")) {
			t.Fatalf("restore ~/notes/dir%s for a held folder: %d\n%s\n%s", suffix, code, out, errb)
		}
	}
	f := w.write("notes/f.txt", "f")
	if code, out, errb := w.bb("rm", "~/notes/f.txt", "--yes", "--json"); code != 0 || pexists(f) {
		t.Fatalf("rm the file: %d\n%s\n%s", code, out, errb)
	}
	for _, a := range []string{"~/notes/f.txt/.", "~/notes/f.txt/"} {
		if code, out, errb := w.bb("restore", a); code != 1 || pexists(f) {
			t.Fatalf("restore %s for a held file: want exit 1, got %d\n%s\n%s", a, code, out, errb)
		}
	}
	if code, out, errb := w.bb("restore", "~/notes/f.txt"); code != 0 || !pexists(f) {
		t.Fatalf("restore the file by its path: %d\n%s\n%s", code, out, errb)
	}
}

// A process with a file open inside a folder uses
// that folder, wherever its working directory is: rm refuses it as in use
// and nothing moves. Once the process ends, the folder can move.
func TestProcOpenFileMakesFolderInUse(t *testing.T) {
	w := newProcWorld(t)
	if _, err := exec.LookPath("lsof"); err != nil {
		if _, err := os.Stat("/proc"); err != nil {
			t.Skip("no lsof and no /proc")
		}
	}
	page := w.write("notes/cache/page.pdf", strings.Repeat("p", 2000))
	// The holder works in another folder and keeps page.pdf open on fd 3.
	h := exec.Command("/bin/sh", "-c", `exec sleep 60 3<"$1"`, "sh", page)
	h.Dir = w.Root
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Process.Kill(); _, _ = h.Process.Wait() })
	time.Sleep(200 * time.Millisecond)
	code, out, errb := w.bb("rm", "~/notes/cache", "--yes", "--json")
	if code == 0 || !pexists(page) {
		t.Fatalf("rm moved a folder with a file open in it: %d\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(out, "sleep") && !strings.Contains(out, "process") {
		t.Fatalf("the refusal does not name the process:\n%s", out)
	}
	_ = h.Process.Kill()
	_, _ = h.Process.Wait()
	if code, out, errb := w.bb("rm", "~/notes/cache", "--yes", "--json"); code != 0 || pexists(page) {
		t.Fatalf("rm once the file is closed: %d\n%s\n%s", code, out, errb)
	}
}

// On a volume that ignores case, a rule written ~/notes/CACHE
// reaches the folder remembered as ~/notes/Cache. It is still a remembered
// review item: quick, clean and auto run never move it.
func TestProcRememberedMatchedByOtherSpelling(t *testing.T) {
	w := newProcWorld(t)
	if !caseInsensitiveHome(w) {
		t.Skip("the volume tells case apart")
	}
	blob := w.write("notes/Cache/blob.bin", strings.Repeat("c", 5000))
	dir := filepath.Dir(blob)
	cfgPath := filepath.Join(w.Home, ".busboy/config.yaml")
	cfg, _ := os.ReadFile(cfgPath)
	rule := "categories:\n  - id: test.notes_cache\n    labels: {en: \"Test cache\"}\n    safety_class: S1\n    verdict: removable\n    confirmed: true\n    reason: \"test\"\n    match:\n      paths: [\"~/notes/CACHE\"]\n      type: dir\n\n"
	w.write(".busboy/config.yaml", strings.Replace(string(cfg), "categories:\n", rule, 1))
	// The premise: without the entry the rule plans it.
	if code, out, _ := w.bb("quick", "--dry-run", "--json"); code != 0 || !strings.Contains(strings.ToLower(out), strings.ToLower(dir)) {
		t.Fatalf("premise: the rule should plan the folder: %d\n%s", code, out)
	}
	w.write(".busboy/remembered.yaml", "remembered:\n  - path: ~/notes/Cache\n    match: exact\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n")
	for _, args := range [][]string{{"quick", "--dry-run", "--json"}, {"clean", "--dry-run", "--json"}} {
		code, out, errb := w.bb(args...)
		var m struct {
			Plan struct {
				Items []struct {
					Path string `json:"path"`
				} `json:"items"`
			} `json:"plan"`
		}
		_ = json.Unmarshal([]byte(out), &m)
		for _, it := range m.Plan.Items {
			if strings.EqualFold(it.Path, dir) {
				t.Fatalf("%v plans a remembered path through another spelling: %d\n%s\n%s", args, code, out, errb)
			}
		}
	}
	for _, args := range [][]string{{"quick", "--yes", "--json"}, {"clean", "--yes", "--include-review", "--json"}} {
		if code, out, errb := w.bb(args...); !pexists(blob) {
			t.Fatalf("%v moved a remembered path: %d\n%s\n%s", args, code, out, errb)
		}
	}
	w.write(".busboy/settings.json", `{"update_check": false, "auto_quick": true}`)
	if code, out, errb := w.bb("auto", "run", "--json"); !pexists(blob) {
		t.Fatalf("auto run moved a remembered path: %d\n%s\n%s", code, out, errb)
	}
}

// A session an earlier build started for an outside id with a
// capital letter (saved under that id, unhashed) is found and closed by
// the end hook after the upgrade.
func TestProcLegacySessionClosedByHook(t *testing.T) {
	w := newProcWorld(t)
	w.extra = append(w.extra, "BUSBOY_HOOK=1")
	dir := filepath.Join(w.Home, ".busboy/sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := `{"id":"cc-AgentX","project":"` + filepath.Join(w.Home, "code") + `","started":"2026-12-21T10:00:00Z","free_at_start_bytes":0}`
	if err := os.WriteFile(filepath.Join(dir, "cc-AgentX.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bbIn(w.hook("AgentX"), "done", "--json")
	if code != 0 {
		t.Fatalf("done for the legacy session: %d\n%s\n%s", code, out, errb)
	}
	if files := w.sessionFiles(); len(files) != 0 {
		t.Fatalf("the legacy session is still open: %v\n%s", files, out)
	}
	// A start for the same outside id replaces a legacy record.
	if err := os.WriteFile(filepath.Join(dir, "cc-AgentX.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errb := w.bbIn(w.hook("AgentX"), "start", "--json"); code != 0 {
		t.Fatalf("start: %d\n%s\n%s", code, out, errb)
	}
	if files := w.sessionFiles(); len(files) != 1 || files[0] == "cc-AgentX.json" {
		t.Fatalf("after start: %v", files)
	}
	if code, out, errb := w.bbIn(w.hook("AgentX"), "done", "--json"); code != 0 || len(w.sessionFiles()) != 0 {
		t.Fatalf("done after start: %d\n%s\n%s", code, out, errb)
	}
}

// A blank --help= is a usage mistake reported in the command's
// JSON format with --json; a partial MCP session_status carries a top-level
// error.
func TestProcSmallContractItems(t *testing.T) {
	w := newProcWorld(t)
	for _, args := range [][]string{{"review", "--help=", "--json"}, {"stats", "--json", "--help="}, {"rm", "-h=", "--json"}} {
		code, out, errb := w.bb(args...)
		if code != 2 || errb != "" {
			t.Fatalf("%v: want exit 2 and nothing on stderr, got %d\n%s\n%s", args, code, out, errb)
		}
		if m := jsonFail(t, strings.Join(args, " "), out); !strings.Contains(m["error"].(string), "blank value") {
			t.Fatalf("%v: %s", args, out)
		}
	}
	if code, _, errb := w.bb("review", "--help="); code != 2 || !strings.Contains(errb, "blank value") {
		t.Fatalf("review --help= (text): %d %s", code, errb)
	}
	// A remembered name entry whose folder can't be searched: the scan is
	// partial.
	w.twoCaches()
	w.write("stuff/app/build/out.bin", "x")
	w.write(".busboy/remembered.yaml", "remembered:\n  - path: ~/stuff/*/build\n    match: name\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n")
	app := filepath.Join(w.Home, "stuff/app")
	if os.Geteuid() == 0 {
		t.Skip("root searches a chmod 000 folder")
	}
	if err := os.Chmod(app, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(app, 0o755) })
	r := mcpCall(t, w, "session_status", nil)
	sc, _ := r["structuredContent"].(map[string]any)
	if sc["ok"] != false || sc["incomplete"] != true || sc["error"] == nil || sc["error"] == "" {
		t.Fatalf("partial session_status: %v", sc)
	}
}

// The terminal map and tree show a partial walk while the view is
// open, not only after it closes.
func TestProcTreeShowsPartialWhileOpen(t *testing.T) {
	w := newProcWorld(t)
	w.write("notes/a.bin", strings.Repeat("a", 4000))
	w.unreadable("notes/stuck")
	for _, args := range [][]string{
		{"tree", filepath.Join(w.Home, "notes"), "--frame", "100x30"},
		{"map", filepath.Join(w.Home, "notes"), "--no-scan", "--frame", "100x30"},
	} {
		_, out, errb := w.bb(args...)
		if !strings.Contains(out, "Partial") {
			t.Fatalf("%v: the open view does not say it is partial:\n%s\n%s", args, out, errb)
		}
	}
}
