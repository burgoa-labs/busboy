package main

// Real-process regression tests for path resolution through
// symlinks and "..", case spellings and folders that hold protected
// data, literal remembered names and JSON consent. Each runs the real bb binary in a throwaway HOME.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// "~/notes/link/../other" names what the same path written in full
// names: ".." applies to the link's real location, never lexically.
func TestProcRmTildeDotDotThroughSymlink(t *testing.T) {
	for _, spelling := range []string{"tilde", "absolute", "tilde-json"} {
		t.Run(spelling, func(t *testing.T) {
			w := newProcWorld(t)
			w.write("notes/real/sub/keep.txt", "sub")
			w.write("notes/real/other/target.txt", "the real target")
			w.write("notes/other/innocent.txt", "must stay")
			if err := os.Symlink(filepath.Join(w.Home, "notes/real/sub"), filepath.Join(w.Home, "notes/link")); err != nil {
				t.Fatal(err)
			}
			arg := "~/notes/link/../other"
			if spelling == "absolute" {
				arg = filepath.Join(w.Home, "notes") + "/link/../other"
			}
			args := []string{"rm", arg, "--yes"}
			if spelling == "tilde-json" {
				args = append(args, "--json")
			}
			code, out, errb := w.bb(args...)
			if code != 0 {
				t.Fatalf("rm %s: %d\n%s\n%s", arg, code, out, errb)
			}
			if !pexists(filepath.Join(w.Home, "notes/other/innocent.txt")) {
				t.Fatal("~/notes/other moved: \"..\" was applied before the symlink")
			}
			if pexists(filepath.Join(w.Home, "notes/real/other")) {
				t.Fatal("the real target ~/notes/real/other did not move")
			}
			if spelling == "tilde-json" {
				var m map[string]any
				if err := json.Unmarshal([]byte(out), &m); err != nil || m["ok"] != true {
					t.Fatalf("JSON: %v\n%s", err, out)
				}
				if !strings.Contains(out, "notes/real/other") {
					t.Fatalf("JSON does not name the real target:\n%s", out)
				}
			}
		})
	}
}

// A missing folder followed by ".." is refused (exit 1), never
// collapsed to an existing sibling, in text and JSON, for rm and clean.
func TestProcRmMissingComponentThenDotDotRefused(t *testing.T) {
	w := newProcWorld(t)
	w.write("notes/other/innocent.txt", "must stay")
	for _, arg := range []string{"~/notes/missing/../other", filepath.Join(w.Home, "notes") + "/missing/../other"} {
		code, out, errb := w.bb("rm", arg, "--yes")
		if code != 1 || !strings.Contains(out+errb, "does not exist") {
			t.Fatalf("rm %s: want exit 1 and does not exist, got %d\n%s\n%s", arg, code, out, errb)
		}
		code, out, _ = w.bb("rm", arg, "--yes", "--json")
		var m map[string]any
		if code != 1 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false {
			t.Fatalf("rm --json %s: %d\n%s", arg, code, out)
		}
		code, out, errb = w.bb("clean", arg, "--yes")
		if code != 1 || !strings.Contains(out+errb, "does not exist") {
			t.Fatalf("clean %s: want exit 1, got %d\n%s\n%s", arg, code, out, errb)
		}
	}
	// A file where a folder should be, then "..", is refused too.
	w.write("notes/afile", "x")
	if code, out, errb := w.bb("rm", "~/notes/afile/../other", "--yes"); code != 1 {
		t.Fatalf("file then ..: %d\n%s\n%s", code, out, errb)
	}
	if !pexists(filepath.Join(w.Home, "notes/other/innocent.txt")) {
		t.Fatal("a sibling moved through an unresolvable path")
	}
}

// A symlink loop on the way is refused with a reason.
func TestProcRmSymlinkLoopRefused(t *testing.T) {
	w := newProcWorld(t)
	w.write("notes/other/innocent.txt", "must stay")
	a, b := filepath.Join(w.Home, "notes/loopa"), filepath.Join(w.Home, "notes/loopb")
	if err := os.Symlink(b, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}
	code, out, errb := w.bb("rm", "~/notes/loopa/x/../../other", "--yes")
	if code != 1 || !strings.Contains(out+errb, "symlinks") {
		t.Fatalf("loop: %d\n%s\n%s", code, out, errb)
	}
	if !pexists(filepath.Join(w.Home, "notes/other/innocent.txt")) {
		t.Fatal("moved through a symlink loop")
	}
}

// caseInsensitiveHome reports whether the fixture HOME's volume ignores case.
func caseInsensitiveHome(w *procWorld) bool {
	a, err1 := os.Lstat(filepath.Join(w.Home, ".busboy"))
	b, err2 := os.Lstat(filepath.Join(w.Home, ".BUSBOY"))
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// Another spelling of a refused location is refused on a volume
// that ignores case (the macOS default), with exit 1, and nothing moves.
func TestProcRmCaseVariantsOfRefusedPaths(t *testing.T) {
	w := newProcWorld(t)
	keep := []string{
		w.write("Library/Keychains/login.keychain-db", "secret"),
		w.write(".ssh/id_test", "key"),
		w.write("Library/Preferences/com.example.plist", "prefs"),
		w.write("Library/Application Support/com.apple.TCC/TCC.db", "tcc"),
	}
	if !caseInsensitiveHome(w) {
		t.Skip("the fixture's volume is case-sensitive: another spelling is another path")
	}
	for _, arg := range []string{"~/Library/keychains", "~/library/KEYCHAINS/login.keychain-db", "~/.SSH", "~/.SSH/id_test", "~/.BUSBOY",
		"~/.Busboy/config.yaml", "~/LIBRARY/Preferences/com.example.plist", "~/Library/application support/COM.APPLE.TCC"} {
		for _, extra := range [][]string{nil, {"--json"}} {
			code, out, errb := w.bb(append([]string{"rm", arg, "--yes"}, extra...)...)
			if code != 1 || !strings.Contains(out+errb, "never moves") {
				t.Fatalf("rm %s %v: want exit 1 and a refusal, got %d\n%s\n%s", arg, extra, code, out, errb)
			}
		}
	}
	for _, p := range keep {
		if !pexists(p) {
			t.Fatalf("%s moved", p)
		}
	}
	if code, out, _ := w.bb("status"); code != 0 || strings.Contains(out, "keychain") {
		t.Fatalf("status after refusals: %d\n%s", code, out)
	}
}

// A folder that holds a refused location or a pinned folder is
// refused with the reason, and what it holds stays.
func TestProcRmFolderHoldingProtectedDataRefused(t *testing.T) {
	w := newProcWorld(t)
	tcc := w.write("Library/Application Support/com.apple.TCC/TCC.db", "tcc")
	app := w.write("Library/Application Support/SomeApp/data.bin", "app")
	args := [][]string{{"rm", filepath.Join(w.Home, "Library/Application Support"), "--yes"}}
	if caseInsensitiveHome(w) {
		args = append(args, []string{"rm", "~/library/application SUPPORT", "--yes"})
	}
	for _, a := range args {
		code, out, errb := w.bb(a...)
		if code != 1 || !strings.Contains(out+errb, "holds ~/Library/Application Support/com.apple.TCC") {
			t.Fatalf("%v: want exit 1 naming the protected contents, got %d\n%s\n%s", a, code, out, errb)
		}
	}
	if !pexists(tcc) || !pexists(app) {
		t.Fatal("Application Support contents moved")
	}
	// A folder holding a pinned folder.
	pinned := filepath.Dir(w.write("notes/area/proj/README", "pinned"))
	if code, out, errb := w.bb("protect", pinned); code != 0 {
		t.Fatalf("protect: %d %s %s", code, out, errb)
	}
	code, out, errb := w.bb("rm", "~/notes/area", "--yes")
	if code != 1 || !strings.Contains(out+errb, "protected by you") {
		t.Fatalf("folder holding a pin: %d\n%s\n%s", code, out, errb)
	}
	if !pexists(pinned) {
		t.Fatal("the pinned folder moved")
	}
	// The pin holds under another spelling of the folder too.
	if caseInsensitiveHome(w) {
		code, out, errb = w.bb("rm", "~/notes/AREA/Proj", "--yes")
		if code != 1 || !pexists(pinned) {
			t.Fatalf("pin bypassed by case: %d\n%s\n%s", code, out, errb)
		}
	}
}

// rm --remember of a name with [1], * or ? saves the exact path, and
// the next review lists only that literal item, never a look-alike.
func TestProcRememberLiteralNames(t *testing.T) {
	w := newProcWorld(t)
	cases := []struct{ arg, literal, lookalike string }{
		{"report[1].txt", "report[1].txt", "report1.txt"},
		{"./notes/a*b.txt", "notes/a*b.txt", "notes/aXb.txt"},
		{"~/notes/q?.txt", "notes/q?.txt", "notes/qz.txt"},
	}
	for _, c := range cases {
		w.write(c.literal, "first")
		code, out, errb := w.bb("rm", c.arg, "--yes", "--remember")
		if code != 0 || !strings.Contains(out, "Remembered") {
			t.Fatalf("rm %s --remember: %d\n%s\n%s", c.arg, code, out, errb)
		}
		w.write(c.literal, "recreated")
		w.write(c.lookalike, "look-alike")
	}
	rem, err := os.ReadFile(filepath.Join(w.Home, ".busboy", "remembered.yaml"))
	if err != nil || strings.Count(string(rem), "match: exact") != 3 {
		t.Fatalf("remembered.yaml should hold three exact entries:\n%s", rem)
	}
	code, out, errb := w.bb("review")
	if code != 0 {
		t.Fatalf("review: %d\n%s\n%s", code, out, errb)
	}
	for _, c := range cases {
		if !strings.Contains(out, filepath.Base(c.literal)) {
			t.Fatalf("review does not list %s:\n%s", c.literal, out)
		}
		if strings.Contains(out, filepath.Base(c.lookalike)) {
			t.Fatalf("review lists the look-alike %s:\n%s", c.lookalike, out)
		}
	}
	code, out, _ = w.bb("review", "--json")
	if code != 0 || strings.Contains(out, "report1.txt") || strings.Contains(out, "aXb.txt") || strings.Contains(out, "qz.txt") {
		t.Fatalf("review --json lists a look-alike: %d\n%s", code, out)
	}
}

// history marks every move of a path the user chose, including a
// later move of the same path as a remembered item.
func TestProcHistoryMarksRememberedMoves(t *testing.T) {
	w := newProcWorld(t)
	dir := filepath.Dir(w.write("notes/old-export/a.txt", "hello"))
	if code, out, errb := w.bb("rm", dir, "--yes", "--remember"); code != 0 {
		t.Fatalf("rm --remember: %d\n%s\n%s", code, out, errb)
	}
	if code, out, errb := w.bb("undo"); code != 0 {
		t.Fatalf("undo: %d\n%s\n%s", code, out, errb)
	}
	if code, out, errb := w.bb("rm", dir, "--yes"); code != 0 || pexists(dir) {
		t.Fatalf("second rm: %d\n%s\n%s", code, out, errb)
	}
	code, out, _ := w.bb("history")
	if code != 0 || strings.Count(out, "chosen by you") != 2 {
		t.Fatalf("history should mark both moves \"chosen by you\": %d\n%s", code, out)
	}
	code, out, _ = w.bb("history", "--json")
	if code != 0 || strings.Count(out, `"chosen": true`) != 2 {
		t.Fatalf("history --json should mark both moves chosen: %d\n%s", code, out)
	}
}
