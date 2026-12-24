package main

// Real-process regression tests for the one strict path checker
// every path-taking command goes through, the reserved-folder gate before any
// rule match or dependency fallback, ambiguous bare operands, null entries
// in remembered.yaml, scoped clean suggestions and
// remembered paths that a rule also matches. Each runs the real bb binary
// in a throwaway HOME.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// jsonFail checks a --json failure object: ok false and an error.
func jsonFail(t *testing.T, what, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || m["ok"] != false || m["error"] == nil || m["error"] == "" {
		t.Fatalf("%s: want a JSON failure (ok false, error), got:\n%s", what, out)
	}
	return m
}

// A path ending in "/." or "/" names a folder. On a regular
// file, a dangling symlink or nothing it is refused by protect, unprotect,
// rm and restore, exit 1, and nothing changes. The suffix is never
// stripped to reach the file or the link.
func TestProcFolderSuffixOnNonFolderRefused(t *testing.T) {
	w := newProcWorld(t)
	n := filepath.Join(w.Home, "notes")
	report := w.write("notes/report.txt", "pinned file")
	if err := os.Symlink(filepath.Join(n, "gone"), filepath.Join(n, "dangling")); err != nil {
		t.Fatal(err)
	}
	if code, out, errb := w.bb("protect", "~/notes/report.txt"); code != 0 {
		t.Fatalf("protect the file: %d\n%s\n%s", code, out, errb)
	}
	pins := pinsOf(t, w)
	if !strings.Contains(pins, report) {
		t.Fatalf("the pin is missing:\n%s", pins)
	}
	for _, args := range [][]string{
		{"unprotect", "~/notes/report.txt/.", "--json"},
		{"unprotect", "~/notes/report.txt/."},
		{"unprotect", "~/notes/report.txt/"},
		{"unprotect", report + "/."},
		{"protect", "~/notes/report.txt/."},
		{"protect", "~/notes/report.txt/", "--json"},
		{"protect", "~/notes/dangling/"},
		{"protect", "~/notes/dangling/."},
		{"protect", "~/notes/missing/"},
		{"unprotect", "~/notes/dangling/", "--json"},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if args[len(args)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		} else if !strings.Contains(errb, "names a folder") {
			t.Fatalf("%v: no reason\n%s", args, errb)
		}
		if got := pinsOf(t, w); got != pins {
			t.Fatalf("%v changed the pins:\nbefore %s\nafter %s", args, pins, got)
		}
	}
	// rm: a dangling link or a file named with "/" or "/." is refused, and
	// the error is never swallowed to fall back to moving the link.
	for _, arg := range []string{"~/notes/dangling/", "~/notes/dangling/.", n + "/dangling/", "~/notes/report.txt/", "~/notes/report.txt/."} {
		for _, extra := range [][]string{{"--yes"}, {"--yes", "--json"}, {"--dry-run"}} {
			args := append([]string{"rm", arg}, extra...)
			code, out, errb := w.bb(args...)
			if code != 1 {
				t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
			}
			if extra[len(extra)-1] == "--json" {
				jsonFail(t, strings.Join(args, " "), out)
			}
			if fi, err := os.Lstat(filepath.Join(n, "dangling")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("%v moved the dangling link", args)
			}
			if !pexists(report) {
				t.Fatalf("%v moved the file", args)
			}
		}
	}
	if held := heldOrigs(t, w); len(held) != 0 {
		t.Fatalf("something was moved to holding: %v", held)
	}
	// The plain path still works: a dangling link named as itself moves.
	if code, out, errb := w.bb("rm", "~/notes/dangling", "--yes"); code != 0 {
		t.Fatalf("rm the link itself: %d\n%s\n%s", code, out, errb)
	}

	// restore: a held regular file named with "/." or "/" is refused and
	// stays held; a held folder named with "/" is restored.
	w.write("notes/held.txt", "held file")
	w.write("notes/dir/inside.txt", "held folder")
	if code, out, errb := w.bb("rm", "~/notes/held.txt", "~/notes/dir", "--yes"); code != 0 {
		t.Fatalf("rm held: %d\n%s\n%s", code, out, errb)
	}
	for _, args := range [][]string{
		{"restore", "~/notes/held.txt/."},
		{"restore", "~/notes/held.txt/"},
		{"restore", "~/notes/held.txt/.", "--json"},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if args[len(args)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		}
		if pexists(filepath.Join(n, "held.txt")) {
			t.Fatalf("%v restored the held file", args)
		}
	}
	if code, out, errb := w.bb("restore", "~/notes/dir/"); code != 0 || !pexists(filepath.Join(n, "dir/inside.txt")) {
		t.Fatalf("restore a held folder with a trailing slash: %d\n%s\n%s", code, out, errb)
	}
	if code, out, errb := w.bb("restore", "~/notes/held.txt"); code != 0 || !pexists(filepath.Join(n, "held.txt")) {
		t.Fatalf("restore the held file by its path: %d\n%s\n%s", code, out, errb)
	}
	// A pin on a future path (missing folders, no "..") still works.
	if code, out, errb := w.bb("protect", "~/notes/later/build"); code != 0 {
		t.Fatalf("protect a future path: %d\n%s\n%s", code, out, errb)
	}
}

// An export path with a missing folder before ".." is refused
// before anything is written, even with --force, by stats and map; the
// existing file is untouched and no temp file is left. A folder form is
// refused too. A ".." path that can be followed still writes.
func TestProcExportPathsCheckedBeforeWrite(t *testing.T) {
	w := newProcWorld(t)
	n := filepath.Join(w.Home, "notes")
	victim := w.write("notes/report.html", "ORIGINAL")
	w.write("notes/sub/keep.txt", "x")
	list := func() string {
		ents, _ := os.ReadDir(n)
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		return strings.Join(names, ",")
	}
	before := list()
	for _, args := range [][]string{
		{"stats", "--html", "~/notes/missing/../report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/missing/../report.html", "--force"},
		{"stats", "--html", n + "/missing/../report.html", "--force", "--json"},
		{"stats", "--png", "~/notes/missing/../report.html", "--force", "--json"},
		{"stats", "--html", "~/notes/report.html/", "--force", "--json"},
		{"stats", "--html", "~/notes/report.html/.", "--force", "--json"},
		{"stats", "--html", "~/notes/", "--json"},
		{"map", n, "--no-scan", "--no-open", "--out", "~/notes/missing/../report.html", "--force"},
		{"map", n, "--no-scan", "--html", "~/notes/missing/../report.html", "--force"},
		{"map", n, "--no-scan", "--png", "~/notes/missing/../report.html", "--force"},
		{"map", n, "--no-scan", "--no-open", "--out", "~/notes/report.html/", "--force"},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if args[len(args)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		}
		if b, _ := os.ReadFile(victim); string(b) != "ORIGINAL" {
			t.Fatalf("%v replaced ~/notes/report.html", args)
		}
		if got := list(); got != before {
			t.Fatalf("%v left files behind: %s (was %s)", args, got, before)
		}
	}
	// A ".." that can be followed writes where the system would.
	if code, out, errb := w.bb("stats", "--html", "~/notes/sub/../new.html", "--json"); code != 0 || !pexists(filepath.Join(n, "new.html")) {
		t.Fatalf("stats --html through a real folder: %d\n%s\n%s", code, out, errb)
	}
	if b, _ := os.ReadFile(victim); string(b) != "ORIGINAL" {
		t.Fatal("the original file changed")
	}
}

// Credential and system folders are refused on the real path
// before a rule match, the dependency fallback (--reinstall-ok) or the
// chosen fallback: a node_modules inside ~/.ssh, ~/.gnupg or
// ~/Library/Keychains, directly or through a symlink, never moves, exit 1.
// The engine refuses a rule item there too.
func TestProcSensitiveFoldersRefusedBeforeDependencyFallback(t *testing.T) {
	w := newProcWorld(t)
	var targets []string
	for _, d := range []string{".ssh/project", ".gnupg/p", "Library/Keychains/p", ".aws/p"} {
		w.write(d+"/package.json", "{}")
		w.write(d+"/node_modules/left-pad/index.js", "module.exports = 1")
		targets = append(targets, filepath.Join(w.Home, d, "node_modules"))
	}
	if err := os.Symlink(filepath.Join(w.Home, ".ssh/project"), filepath.Join(w.Home, "code/sshlink")); err != nil {
		t.Fatal(err)
	}
	args := []string{"~/.ssh/project/node_modules", "~/code/sshlink/node_modules", "~/code/sshlink/node_modules/", filepath.Join(w.Home, ".ssh/project/node_modules"),
		"~/.gnupg/p/node_modules", "~/Library/Keychains/p/node_modules", "~/.aws/p/node_modules", "~/code/../.ssh/project/node_modules"}
	if caseInsensitiveHome(w) {
		args = append(args, "~/.SSH/project/node_modules")
	}
	for _, a := range args {
		for _, extra := range [][]string{{"--yes", "--reinstall-ok"}, {"--yes", "--reinstall-ok", "--json"}, {"--yes"}, {"--yes", "--json"}, {"--dry-run"}} {
			full := append([]string{"rm", a}, extra...)
			code, out, errb := w.bb(full...)
			if code != 1 {
				t.Fatalf("%v: want exit 1 (reserved folder), got %d\n%s\n%s", full, code, out, errb)
			}
			if extra[len(extra)-1] == "--json" {
				jsonFail(t, strings.Join(full, " "), out)
			}
			if !strings.Contains(out+errb, "keys or credentials") && !strings.Contains(out+errb, "protected system data") {
				t.Fatalf("%v: no reserved-folder reason\n%s\n%s", full, out, errb)
			}
		}
		if code, out, errb := w.bb("clean", a, "--yes"); code != 1 {
			t.Fatalf("clean %s --yes: want exit 1, got %d\n%s\n%s", a, code, out, errb)
		}
	}
	for _, p := range targets {
		if !pexists(filepath.Join(p, "left-pad/index.js")) {
			t.Fatalf("%s moved", p)
		}
	}
	// A rule that matches inside ~/.ssh: rm refuses it before the rule
	// match, and an unnamed clean --yes never moves it (the engine gate).
	cfgPath := filepath.Join(w.Home, ".busboy/config.yaml")
	cfg, _ := os.ReadFile(cfgPath)
	rule := "categories:\n  - id: test.ssh_cache\n    labels: {en: \"Test cache\"}\n    safety_class: S1\n    verdict: removable\n    confirmed: true\n    reason: \"test\"\n    match:\n      paths: [\"~/.ssh/*/cache\"]\n      type: dir\n\n"
	w.write(".busboy/config.yaml", strings.Replace(string(cfg), "categories:\n", rule, 1))
	cache := w.write(".ssh/project/cache/blob.bin", strings.Repeat("x", 4000))
	if code, out, errb := w.bb("rm", "~/.ssh/project/cache", "--yes", "--json"); code != 1 || !strings.Contains(out, "keys or credentials") {
		t.Fatalf("rm a rule item in ~/.ssh: %d\n%s\n%s", code, out, errb)
	}
	code, out, errb := w.bb("clean", "--yes", "--json")
	if !pexists(cache) {
		t.Fatalf("clean --yes moved a rule item inside ~/.ssh: %d\n%s\n%s", code, out, errb)
	}
}

// A bare operand that is both a file or folder in the current
// folder and a review item id is refused as ambiguous, exit 1, nothing
// moves; ./NAME picks the file and --id NAME picks the item.
func TestProcAmbiguousBareOperand(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	code, out, errb := w.bb("review", "--json")
	var r struct {
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("review: %d\n%s\n%s", code, out, errb)
	}
	id := ""
	for _, it := range r.Items {
		if it.Path == yarn {
			id = it.ID
		}
	}
	if id == "" {
		t.Fatalf("no review id for %s:\n%s", yarn, out)
	}
	file := w.write(id, "a file named like the id") // the bb process runs in $HOME
	for _, extra := range [][]string{{"--yes"}, {"--yes", "--json"}, {"--dry-run"}} {
		args := append([]string{"rm", id}, extra...)
		code, out, errb := w.bb(args...)
		if code != 1 || !strings.Contains(out+errb, "./"+id) || !strings.Contains(out+errb, "--id "+id) {
			t.Fatalf("%v: want an ambiguous refusal naming ./%s and --id %s, got %d\n%s\n%s", args, id, id, code, out, errb)
		}
		if extra[len(extra)-1] == "--json" {
			jsonFail(t, strings.Join(args, " "), out)
		}
		if !pexists(file) || !pexists(yarn) {
			t.Fatalf("%v moved something", args)
		}
	}
	// --id picks the review item, never the file.
	if code, out, errb := w.bb("rm", "--id", id, "--yes", "--json"); code != 0 || !strings.Contains(out, yarn) {
		t.Fatalf("rm --id: %d\n%s\n%s", code, out, errb)
	}
	if pexists(yarn) || !pexists(file) {
		t.Fatal("--id moved the wrong thing")
	}
	// ./NAME picks the file.
	if code, out, errb := w.bb("rm", "./"+id, "--yes", "--json"); code != 0 || pexists(file) {
		t.Fatalf("rm ./%s: %d\n%s\n%s", id, code, out, errb)
	}
	// An unknown --id is refused; --id never reads a path.
	w.write("plainfile", "x")
	if code, out, errb := w.bb("rm", "--id", "plainfile", "--yes"); code != 1 || !pexists(filepath.Join(w.Home, "plainfile")) {
		t.Fatalf("rm --id plainfile: %d\n%s\n%s", code, out, errb)
	}
	// --remember is for paths only.
	if code, out, errb := w.bb("rm", "--id", id, "--remember", "--yes"); code != 2 {
		t.Fatalf("rm --id --remember: want exit 2, got %d\n%s\n%s", code, out, errb)
	}
}

// A null entry in remembered.yaml ("- ", "- null", "- ~") is a
// config error, exit 2, naming the file, and the file is never rewritten.
func TestProcRememberedNullEntryFailsLoudly(t *testing.T) {
	valid := "remembered:\n  - path: ~/notes/old-export\n    match: exact\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n"
	for name, content := range map[string]string{
		"blank": valid + "  - \n",
		"null":  valid + "  - null\n",
		"tilde": "remembered:\n  - ~\n" + strings.TrimPrefix(valid, "remembered:\n"),
	} {
		t.Run(name, func(t *testing.T) {
			w := newProcWorld(t)
			w.write("notes/old-export/a.txt", "a")
			w.write("notes/new/b.txt", "b")
			rp := w.write(".busboy/remembered.yaml", content)
			for _, args := range [][]string{
				{"review"}, {"scan", "--json"}, {"now", "--json"},
				{"rm", "~/notes/new", "--yes", "--remember"},
				{"rm", "~/notes/new", "--yes", "--remember", "--json"},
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

// bb clean PATH --dry-run suggests the same scoped command, never
// the unscoped clean --yes; the MCP inline app never puts a broad command
// in place of a suppressed one.
func TestProcScopedCleanSuggestion(t *testing.T) {
	w := newProcWorld(t)
	_, yarn := w.twoCaches()
	code, out, errb := w.bb("clean", yarn, "--dry-run")
	if code != 0 {
		t.Fatalf("clean PATH --dry-run: %d\n%s\n%s", code, out, errb)
	}
	// A path inside $HOME is suggested as ~/REST (never
	// relative, so it means the same thing wherever it is run).
	want := " clean '~/.cache/yarn' --yes"
	if !strings.Contains(out, want) {
		t.Fatalf("the dry run does not suggest %q:\n%s", want, out)
	}
	if strings.Contains(out, " clean --yes") {
		t.Fatalf("the dry run suggests the unscoped clean --yes:\n%s", out)
	}
	code, out, _ = w.bb("clean", "~/.cache/yarn", "--include-review", "--dry-run")
	if code != 0 || !strings.Contains(out, "clean '~/.cache/yarn' --include-review --yes") {
		t.Fatalf("clean ~ PATH --include-review --dry-run:\n%s", out)
	}
	html, err := os.ReadFile("mcpview.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), `d.command||"busboy clean --yes"`) || strings.Contains(string(html), `||"busboy clean`) {
		t.Fatal("the MCP inline app still falls back to busboy clean --yes")
	}
	if !strings.Contains(string(html), "d.command?") || !strings.Contains(string(html), "d.incomplete") {
		t.Fatal("the MCP inline app does not branch on a suppressed command or a partial plan")
	}
}

// A remembered path that a removable rule also matches (here
// an aged Claude Code cache entry) is a remembered review item: never in
// quick, clean or auto run plans, moved only by an explicit rm pick.
func TestProcRememberedRuleItemNeedsExplicitPick(t *testing.T) {
	w := newProcWorld(t)
	entry := w.write(".claude/cache/old/blob.bin", strings.Repeat("c", 5000))
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, p := range []string{entry, filepath.Dir(entry)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Dir(entry)
	// Without the entry the rule makes it safe to clear (the premise).
	if code, out, _ := w.bb("quick", "--dry-run", "--json"); code != 0 || !strings.Contains(out, dir) {
		t.Fatalf("premise: the aged cache entry should be in quick's plan: %d\n%s", code, out)
	}
	w.write(".busboy/remembered.yaml", "remembered:\n  - path: "+dir+"\n    match: exact\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n")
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
			if it.Path == dir {
				t.Fatalf("%v plans a remembered path: %d\n%s\n%s", args, code, out, errb)
			}
		}
	}
	if code, out, errb := w.bb("quick", "--yes", "--json"); !pexists(entry) {
		t.Fatalf("quick --yes moved a remembered path: %d\n%s\n%s", code, out, errb)
	}
	if code, out, errb := w.bb("clean", "--yes", "--include-review", "--json"); !pexists(entry) {
		t.Fatalf("clean --yes --include-review moved a remembered path: %d\n%s\n%s", code, out, errb)
	}
	code, out, _ := w.bb("review", "--json")
	var rv struct {
		Items []struct {
			Path string `json:"path"`
			Tier string `json:"tier"`
		} `json:"items"`
	}
	listed := false
	if json.Unmarshal([]byte(out), &rv) == nil {
		for _, it := range rv.Items {
			listed = listed || (it.Path == dir && it.Tier == "review")
		}
	}
	if code != 0 || !listed {
		t.Fatalf("review does not list the remembered path as a review item: %d\n%s", code, out)
	}
	if code, out, _ := w.bb("review"); code != 0 || !strings.Contains(out, "remember") {
		t.Fatalf("review text does not say the path is remembered:\n%s", out)
	}
	if code, out, errb := w.bb("rm", dir, "--yes", "--json"); code != 0 || pexists(entry) {
		t.Fatalf("an explicit rm pick should move it: %d\n%s\n%s", code, out, errb)
	}
}

// A folder inside a PARENT/*/NAME selector's parent that
// can't be searched marks the scan partial, and review keeps the saved
// snapshot.
func TestProcRememberedChildLookupErrorIsPartial(t *testing.T) {
	w := newProcWorld(t)
	w.twoCaches()
	w.write("stuff/app/build/out.bin", "x")
	w.write("stuff/other/build/out.bin", "y")
	w.write(".busboy/remembered.yaml", "remembered:\n  - path: ~/stuff/*/build\n    match: name\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n")
	if code, r, out := w.review(); code != 0 || r.Review == "" {
		t.Fatalf("complete review: %d %s", code, out)
	}
	before, _ := os.ReadFile(filepath.Join(w.Home, ".busboy", "review.json"))
	app := filepath.Join(w.Home, "stuff/app")
	if os.Geteuid() == 0 {
		t.Skip("root can search a chmod 000 folder")
	}
	if err := os.Chmod(app, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(app, 0o755) })
	for _, args := range [][]string{{"scan", "--json"}, {"review", "--json"}} {
		code, out, errb := w.bb(args...)
		var m procScan
		if code != 1 || json.Unmarshal([]byte(out), &m) != nil || !m.Incomplete || m.OK || !mentions(m.Warnings, app) {
			t.Fatalf("%v: want a partial result naming %s, got %d\n%.800s\n%s", args, app, code, out, errb)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(w.Home, ".busboy", "review.json")); string(after) != string(before) {
		t.Fatal("a partial review replaced the saved snapshot")
	}
}
