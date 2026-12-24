package main

// Real-process regression tests for ~ paths with ".", ".." and
// trailing slashes through symlinks, paths that can't be followed or
// match more than one record, top-level home folders,
// a malformed remembered.yaml, incomplete scans and
// confirmation plans that keep paths apart. Each runs the real bb binary in
// a throwaway HOME.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rmPlanPath runs rm ARG --dry-run --json and returns the one planned path.
func rmPlanPath(t *testing.T, w *procWorld, arg string) string {
	t.Helper()
	code, out, errb := w.bb("rm", arg, "--dry-run", "--json")
	var m struct {
		OK    bool `json:"ok"`
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &m) != nil || !m.OK || len(m.Items) != 1 {
		t.Fatalf("rm %s --dry-run --json: exit %d\n%s\n%s", arg, code, out, errb)
	}
	return m.Items[0].Path
}

// linkWorld: ~/notes/link -> ~/notes/target, ~/notes/link2 -> ~/notes/real/sub,
// with ~/notes/other and ~/notes/real/other as decoys and targets.
func linkWorld(t *testing.T) *procWorld {
	w := newProcWorld(t)
	w.write("notes/target/data.txt", "the folder the link points to")
	w.write("notes/real/sub/keep.txt", "sub")
	w.write("notes/real/other/target.txt", "the real other")
	w.write("notes/other/innocent.txt", "the lexical other")
	if err := os.Symlink(filepath.Join(w.Home, "notes/target"), filepath.Join(w.Home, "notes/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.Home, "notes/real/sub"), filepath.Join(w.Home, "notes/link2")); err != nil {
		t.Fatal(err)
	}
	return w
}

// A path starting with ~ names exactly what the same path written in
// full names, for ".", "..", trailing slashes and symlinks. A symlink named
// as the last part, with no "/." or trailing slash, is the link itself.
func TestProcTildeNamesWhatTheFullPathNames(t *testing.T) {
	w := linkWorld(t)
	n := filepath.Join(w.Home, "notes")
	cases := []struct{ rel, want string }{
		{"link/.", n + "/target"},
		{"link/./", n + "/target"},
		{"link/", n + "/target"},
		{"link", n + "/link"},
		{"./link", n + "/link"},
		{"link2/../other/.", n + "/real/other"},
		{"link2/../other", n + "/real/other"},
		{"link2/../other/", n + "/real/other"},
		{"link/../other", n + "/other"}, // link's real parent is ~/notes
	}
	for _, c := range cases {
		tilde := rmPlanPath(t, w, "~/notes/"+c.rel)
		abs := rmPlanPath(t, w, n+"/"+c.rel)
		if tilde != abs {
			t.Errorf("~/notes/%s plans %s but %s/%s plans %s", c.rel, tilde, n, c.rel, abs)
		}
		if tilde != c.want {
			t.Errorf("~/notes/%s plans %s, want %s", c.rel, tilde, c.want)
		}
	}
	// The real-world case: the folder moves, the link stays.
	if code, out, errb := w.bb("rm", "~/notes/link/.", "--yes"); code != 0 {
		t.Fatalf("rm ~/notes/link/. --yes: %d\n%s\n%s", code, out, errb)
	}
	if pexists(filepath.Join(n, "target")) {
		t.Fatal("~/notes/link/. did not move the folder the link points to")
	}
	if fi, err := os.Lstat(filepath.Join(n, "link")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("~/notes/link/. moved the symlink itself")
	}
	// A file named with "/." or a trailing slash is not a folder: refused.
	w.write("notes/afile", "x")
	for _, arg := range []string{"~/notes/afile/.", "~/notes/afile/", n + "/afile/."} {
		if code, out, errb := w.bb("rm", arg, "--dry-run"); code != 1 {
			t.Errorf("rm %s: want exit 1, got %d\n%s\n%s", arg, code, out, errb)
		}
	}
}

// pinsOf reads the pins file of the fixture.
func pinsOf(t *testing.T, w *procWorld) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.Home, ".busboy", "protected.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

// protect and unprotect follow ~, "." and ".." like the system, and
// refuse a path that can't be followed instead of pinning or unpinning a
// lexical guess.
func TestProcProtectUnprotectNeverGuess(t *testing.T) {
	w := linkWorld(t)
	n := filepath.Join(w.Home, "notes")
	// ~/notes/link/. pins the folder, like the full path.
	if code, out, errb := w.bb("protect", "~/notes/link/.", "--json"); code != 0 || !strings.Contains(out, n+"/target") {
		t.Fatalf("protect ~/notes/link/.: %d\n%s\n%s", code, out, errb)
	}
	if code, out, errb := w.bb("unprotect", n+"/link/."); code != 0 {
		t.Fatalf("unprotect full path: %d\n%s\n%s", code, out, errb)
	}
	if code, _, _ := w.bb("protect", "~/notes/other"); code != 0 {
		t.Fatal("protect ~/notes/other")
	}
	before := pinsOf(t, w)
	for _, args := range [][]string{
		{"unprotect", "~/notes/nope/../other"},
		{"unprotect", "~/notes/nope/../other", "--json"},
		{"unprotect", n + "/nope/../other"},
		{"unprotect", "~/notes/innocent-file/../other"},
		{"protect", "~/notes/nope/../real/other"},
		{"protect", "~/notes/nope/../real/other", "--json"},
	} {
		if args[1] == "~/notes/innocent-file/../other" {
			w.write("notes/innocent-file", "x")
		}
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
		}
		if strings.Contains(strings.Join(args, " "), "--json") {
			var m map[string]any
			if json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false || m["error"] == "" {
				t.Fatalf("%v: JSON\n%s", args, out)
			}
		} else if !strings.Contains(errb, "does not exist") {
			t.Fatalf("%v: no reason\n%s", args, errb)
		}
		if got := pinsOf(t, w); got != before {
			t.Fatalf("%v changed the pins:\nbefore %s\nafter %s", args, before, got)
		}
	}
}

// heldOrigs lists the original paths of every item in holding (status --json).
func heldOrigs(t *testing.T, w *procWorld) []string {
	t.Helper()
	code, out, errb := w.bb("status", "--json")
	if code != 0 {
		t.Fatalf("status: %d\n%s\n%s", code, out, errb)
	}
	var m struct {
		Batches []struct {
			Items []struct {
				Orig string `json:"orig"`
				Path string `json:"path"`
			} `json:"items"`
		} `json:"batches"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, out)
	}
	var list []string
	for _, b := range m.Batches {
		for _, it := range b.Items {
			list = append(list, it.Orig+it.Path)
		}
	}
	return list
}

// restore with ~/notes/link2/../other, when ~/notes/real/other
// and ~/notes/other are held in one batch, restores only the resolved item.
// A path that can't be followed restores nothing.
func TestProcRestoreDotDotPicksOnlyTheResolvedItem(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		w := linkWorld(t)
		n := filepath.Join(w.Home, "notes")
		if code, out, errb := w.bb("rm", "~/notes/real/other", "~/notes/other", "--yes"); code != 0 {
			t.Fatalf("rm both: %d\n%s\n%s", code, out, errb)
		}
		if code, out, errb := w.bb("restore", "~/notes/nope/../other"); code != 1 || !strings.Contains(errb, "does not exist") {
			t.Fatalf("restore through a missing folder: %d\n%s\n%s", code, out, errb)
		}
		if pexists(filepath.Join(n, "other")) || pexists(filepath.Join(n, "real/other")) {
			t.Fatal("a path that can't be followed restored something")
		}
		args := []string{"restore", "~/notes/link2/../other"}
		if asJSON {
			args = append(args, "--json")
		}
		code, out, errb := w.bb(args...)
		if code != 0 {
			t.Fatalf("%v: %d\n%s\n%s", args, code, out, errb)
		}
		if asJSON {
			var m struct {
				OK       bool `json:"ok"`
				Restored []any
			}
			if json.Unmarshal([]byte(out), &m) != nil || !m.OK || len(m.Restored) != 1 {
				t.Fatalf("restore JSON: want one restored item\n%s", out)
			}
		}
		if !pexists(filepath.Join(n, "real/other/target.txt")) {
			t.Fatal("the resolved item ~/notes/real/other was not restored")
		}
		if pexists(filepath.Join(n, "other")) {
			t.Fatal("~/notes/other was restored too: one operand restored two items")
		}
		held := strings.Join(heldOrigs(t, w), "\n")
		if !strings.Contains(held, n+"/other") {
			t.Fatalf("~/notes/other is no longer held:\n%s", held)
		}
	}
}

// One restore operand that matches two held items (as written and as
// resolved, after a folder on the way became a symlink) restores nothing.
func TestProcRestoreAmbiguousOperandRestoresNothing(t *testing.T) {
	w := newProcWorld(t)
	w.write("notes/a/x/one.txt", "a")
	w.write("notes/b/x/two.txt", "b")
	if code, out, errb := w.bb("rm", "~/notes/a/x", "~/notes/b/x", "--yes"); code != 0 {
		t.Fatalf("rm: %d\n%s\n%s", code, out, errb)
	}
	a := filepath.Join(w.Home, "notes/a")
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.Home, "notes/b"), a); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bb("restore", "~/notes/a/x", "--json")
	var m map[string]any
	if code != 1 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false || !strings.Contains(out, "more than one held item") {
		t.Fatalf("ambiguous restore: %d\n%s\n%s", code, out, errb)
	}
	if pexists(filepath.Join(w.Home, "notes/b/x")) {
		t.Fatal("an ambiguous operand restored an item")
	}
	if len(heldOrigs(t, w)) != 2 {
		t.Fatal("both items must stay held")
	}
}

// Every folder directly inside $HOME is refused by rm, including a
// dependency folder such as ~/node_modules, with or without --reinstall-ok,
// in text and JSON, exit 1, and nothing moves. A node_modules inside a
// project keeps its existing behavior.
func TestProcRmTopLevelNodeModulesRefused(t *testing.T) {
	w := newProcWorld(t)
	w.write("node_modules/left-pad/index.js", "module.exports = 1")
	w.write("code/app/package.json", "{}")
	w.write("code/app/node_modules/left-pad/index.js", "module.exports = 1")
	top := filepath.Join(w.Home, "node_modules")
	spellings := []string{top, "~/node_modules", "~/node_modules/", "~/code/../node_modules"}
	if caseInsensitiveHome(w) {
		spellings = append(spellings, filepath.Join(w.Home, "NODE_MODULES"), "~/Node_Modules")
	}
	for _, arg := range spellings {
		for _, extra := range [][]string{{"--yes", "--reinstall-ok"}, {"--yes"}, {"--dry-run"}, {"--yes", "--reinstall-ok", "--json"}, {"--yes", "--json"}} {
			args := append([]string{"rm", arg}, extra...)
			code, out, errb := w.bb(args...)
			if code != 1 {
				t.Fatalf("%v: want exit 1, got %d\n%s\n%s", args, code, out, errb)
			}
			if strings.Contains(strings.Join(extra, " "), "--json") {
				var m map[string]any
				if json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false || !strings.Contains(out, "top-level folder") {
					t.Fatalf("%v: JSON\n%s", args, out)
				}
			} else if !strings.Contains(errb, "top-level folder") {
				t.Fatalf("%v: no reason\n%s\n%s", args, out, errb)
			}
			if !pexists(filepath.Join(top, "left-pad/index.js")) {
				t.Fatalf("%v moved ~/node_modules", args)
			}
		}
	}
	if code, out, errb := w.bb("clean", "~/node_modules", "--yes"); code != 1 || !strings.Contains(out+errb, "top-level folder") {
		t.Fatalf("clean ~/node_modules: %d\n%s\n%s", code, out, errb)
	}
	// Inside a top-level folder: unchanged, it moves with --reinstall-ok.
	if code, out, errb := w.bb("rm", "~/code/app/node_modules", "--yes", "--reinstall-ok"); code != 0 {
		t.Fatalf("nested node_modules: %d\n%s\n%s", code, out, errb)
	}
	if pexists(filepath.Join(w.Home, "code/app/node_modules")) {
		t.Fatal("the nested node_modules did not move")
	}
	if !pexists(filepath.Join(top, "left-pad/index.js")) {
		t.Fatal("~/node_modules moved")
	}
}

// A remembered.yaml that can't be fully parsed (a malformed
// document after a valid one, or a second document) is a config error,
// exit 2, naming the file, for every command that reads it; a later
// --remember refuses and the file stays byte for byte the same.
func TestProcRememberedTrailingDocumentFailsLoudly(t *testing.T) {
	valid := "remembered:\n  - path: ~/notes/old-export\n    match: exact\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n"
	for name, content := range map[string]string{
		"malformed-tail": valid + "---\nremembered: [\n  - path: \"unterminated\n",
		"second-doc":     valid + "---\nremembered:\n  - path: ~/notes/other\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n",
		"unknown-key":    valid + "extra: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			w := newProcWorld(t)
			w.write("notes/old-export/a.txt", "a")
			w.write("notes/new/b.txt", "b")
			rp := w.write(".busboy/remembered.yaml", content)
			for _, args := range [][]string{
				{"review"}, {"review", "--json"}, {"scan"}, {"scan", "--json"}, {"now", "--json"},
				{"rm", "~/notes/new", "--yes", "--remember"},
				{"rm", "~/notes/new", "--yes", "--remember", "--json"},
			} {
				code, out, errb := w.bb(args...)
				if code != 2 || !strings.Contains(out+errb, "remembered.yaml") {
					t.Fatalf("%v: want exit 2 naming remembered.yaml, got %d\n%s\n%s", args, code, out, errb)
				}
				if args[len(args)-1] == "--json" {
					var m map[string]any
					if json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false {
						t.Fatalf("%v: JSON\n%s", args, out)
					}
				} else if strings.Contains(out+errb, "config.yaml") {
					t.Fatalf("%v: the error names the rule file, not remembered.yaml\n%s%s", args, out, errb)
				}
				if b, _ := os.ReadFile(rp); string(b) != content {
					t.Fatalf("%v changed remembered.yaml:\n%s", args, b)
				}
			}
			if !pexists(filepath.Join(w.Home, "notes/new/b.txt")) {
				t.Fatal("rm --remember moved an item while remembered.yaml was broken")
			}
		})
	}
	// A valid single document, including an older entry without match,
	// keeps working.
	w := newProcWorld(t)
	w.write("notes/old-export/a.txt", "a")
	w.write(".busboy/remembered.yaml", "# saved earlier\nremembered:\n  - path: ~/notes/old-export\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0-dev\n")
	if code, out, errb := w.bb("review"); code != 0 || !strings.Contains(out, "notes/old-export") {
		t.Fatalf("valid remembered.yaml: %d\n%s\n%s", code, out, errb)
	}
}

// mcpCall runs the real "bb mcp" server over stdio, calls one tool and
// returns its result object (structuredContent, isError and text).
func mcpCall(t *testing.T, w *procWorld, tool string, args map[string]any) map[string]any {
	t.Helper()
	c := w.cmd("", "mcp")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outp, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); _ = c.Wait() }()
	dec := json.NewDecoder(outp)
	send := func(m map[string]any) {
		b, _ := json.Marshal(m)
		if _, err := in.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(id float64) map[string]any {
		for {
			var m map[string]any
			if err := dec.Decode(&m); err != nil {
				t.Fatalf("mcp %s: %v", tool, err)
			}
			if m["id"] == id {
				if e, ok := m["error"]; ok {
					t.Fatalf("mcp %s: protocol error %v", tool, e)
				}
				r, _ := m["result"].(map[string]any)
				return r
			}
		}
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}}})
	wait(1)
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if args == nil {
		args = map[string]any{}
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	return wait(2)
}

// A scan that could not check every remembered path (here a
// name entry whose parent folder can't be listed) is partial on every
// surface: text and JSON of scan, review, now, clean, quick, rm and map,
// and the MCP scan and clean_plan tools. review publishes no snapshot.
func TestProcPartialScanFlaggedOnEverySurface(t *testing.T) {
	w := newProcWorld(t)
	bun, yarn := w.twoCaches()
	w.write("stuff/app/build/out.bin", "x")
	w.write(".busboy/remembered.yaml", "remembered:\n  - path: ~/stuff/*/build\n    match: name\n    added: 2026-12-21T00:00:00Z\n    version: 1.0.0\n")
	// A complete review first, so a partial one replacing it would show.
	code, r, out := w.review()
	if code != 0 || r.Review == "" {
		t.Fatalf("complete review: %d %s", code, out)
	}
	before, _ := os.ReadFile(filepath.Join(w.Home, ".busboy", "review.json"))
	w.unreadable("stuff")

	partialJSON := func(name, out string) {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%s JSON: %v\n%.600s", name, err, out)
		}
		if m["incomplete"] != true || m["ok"] != false || m["error"] == nil || m["error"] == "" {
			t.Fatalf("%s JSON is not flagged partial (incomplete, ok false, error):\n%.800s", name, out)
		}
	}
	for _, args := range [][]string{
		{"scan", "--json"}, {"review", "--json"}, {"now", "--json"},
		{"clean", "--dry-run", "--json"}, {"quick", "--dry-run", "--json"},
		{"rm", yarn, "--dry-run", "--json"}, {"map", "--json", filepath.Join(w.Home, ".cache")},
	} {
		code, out, errb := w.bb(args...)
		if code != 1 {
			t.Fatalf("%v: want exit 1, got %d\n%.600s\n%s", args, code, out, errb)
		}
		partialJSON(strings.Join(args, " "), out)
	}
	for _, args := range [][]string{{"scan"}, {"review"}, {"now"}, {"clean", "--dry-run"}, {"quick", "--dry-run"}} {
		code, out, errb := w.bb(args...)
		if code != 1 || !strings.Contains(strings.ToLower(out+errb), "partial") {
			t.Fatalf("%v text: want exit 1 saying partial, got %d\n%.600s\n%s", args, code, out, errb)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(w.Home, ".busboy", "review.json")); string(after) != string(before) {
		t.Fatal("a partial review replaced the saved snapshot")
	}
	if !pexists(bun) || !pexists(yarn) {
		t.Fatal("something moved from a partial scan")
	}
	for _, tool := range []string{"scan", "clean_plan"} {
		res := mcpCall(t, w, tool, nil)
		sc, _ := res["structuredContent"].(map[string]any)
		if sc["incomplete"] != true || sc["ok"] != false {
			b, _ := json.Marshal(res)
			t.Fatalf("MCP %s not flagged partial:\n%.800s", tool, b)
		}
	}
	// A tiny time budget is partial too, in text and JSON.
	if code, out, errb := w.bb("scan", "--budget", "1ns"); code != 1 || !strings.Contains(strings.ToLower(out+errb), "partial") {
		t.Fatalf("scan --budget 1ns: %d\n%.400s\n%s", code, out, errb)
	}
}

// rm's text plan for flagged items and review's
// listing show each path in full, so two long paths that differ only in a
// middle folder can be told apart before anything moves.
func TestProcPlanShowsFullPathsThatDifferInTheMiddle(t *testing.T) {
	w := newProcWorld(t)
	long := strings.Repeat("a-very-long-project-folder-name-", 2)
	tail := strings.Repeat("deeper-", 6)
	var paths []string
	for _, mid := range []string{"alpha", "bravo"} {
		rel := "code/" + long + "/" + mid + "/" + tail + "/app"
		w.write(rel+"/package.json", "{}")
		w.write(rel+"/node_modules/x/index.js", "x")
		paths = append(paths, filepath.Join(w.Home, rel, "node_modules"))
	}
	code, out, errb := w.bb("rm", paths[0], paths[1], "--dry-run")
	if code != 0 {
		t.Fatalf("rm --dry-run: %d\n%s\n%s", code, out, errb)
	}
	for _, p := range paths {
		short := "~/" + strings.TrimPrefix(p, w.Home+"/")
		if !strings.Contains(out, short) {
			t.Fatalf("the rm plan doesn't show %s in full:\n%s", short, out)
		}
	}
}
