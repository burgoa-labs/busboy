package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Output files never overwrite, never follow symlinks (even dangling
// ones), replace a regular file only with force, and colliding default names
// get a numeric suffix.
func TestPublishFileNoClobber(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out.png")
	if err := PublishFile(p, []byte("one"), 0o644, false); err != nil {
		t.Fatal(err)
	}
	if err := PublishFile(p, []byte("two"), 0o644, false); !IsExists(err) {
		t.Fatalf("second write: %v, want exists", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "one" {
		t.Fatalf("file changed to %q", b)
	}
	if err := PublishFile(p, []byte("three"), 0o644, true); err != nil {
		t.Fatalf("force: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "three" {
		t.Fatalf("force wrote %q", b)
	}
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	link := filepath.Join(dir, "link.png")
	os.Symlink(victim, link)
	dangling := filepath.Join(dir, "dangling.png")
	os.Symlink(filepath.Join(dir, "nowhere"), dangling)
	for _, force := range []bool{false, true} {
		for _, l := range []string{link, dangling} {
			if err := PublishFile(l, []byte("x"), 0o644, force); !IsExists(err) {
				t.Fatalf("symlink %s force=%v: %v", l, force, err)
			}
		}
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("wrote through symlink: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(dir, "nowhere")); err == nil {
		t.Fatal("dangling symlink target was created")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name()[0] == '.' {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
	q, err := PublishUnique(p, []byte("u"), 0o644)
	if err != nil || q != filepath.Join(dir, "out-2.png") {
		t.Fatalf("unique: %q %v", q, err)
	}
}

// A symlinked folder on the way to the output is never followed, with
// or without force, and nothing is written where it points.
func TestPublishRefusesSymlinkedParent(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o755)
	os.Symlink(real, filepath.Join(dir, "via"))
	for _, force := range []bool{false, true} {
		err := PublishFile(filepath.Join(dir, "via", "out.png"), []byte("x"), 0o644, force)
		var se *SymlinkDirError
		if !errors.As(err, &se) || IsExists(err) || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("force=%v: %v", force, err)
		}
		os.Symlink(real, filepath.Join(dir, "via2"))
		err = PublishFile(filepath.Join(dir, "via2", "sub", "out.png"), []byte("x"), 0o644, force)
		if !errors.As(err, &se) {
			t.Fatalf("nested force=%v: %v", force, err)
		}
	}
	if ents, _ := os.ReadDir(real); len(ents) != 0 {
		t.Fatalf("wrote through the symlinked folder: %v", ents)
	}
	// Missing folders are created, as before.
	if err := PublishFile(filepath.Join(dir, "new", "deeper", "out.png"), []byte("x"), 0o644, false); err != nil {
		t.Fatal(err)
	}
}

// A symlink or folder put at the target between the check and the
// forced replace is refused and left as it was; the file it points to is
// untouched, and no temp file is left.
func TestForcedReplaceRefusesLateSubstitution(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	for _, kind := range []string{"symlink", "folder"} {
		p := filepath.Join(dir, kind+".png")
		os.WriteFile(p, []byte("old"), 0o644)
		publishBeforeReplace = func(string) {
			os.Remove(p)
			if kind == "symlink" {
				os.Symlink(victim, p)
			} else {
				os.Mkdir(p, 0o755)
			}
		}
		err := PublishFile(p, []byte("new"), 0o644, true)
		publishBeforeReplace = nil
		if err == nil {
			t.Fatalf("%s: forced replace succeeded", kind)
		}
		fi, lerr := os.Lstat(p)
		if lerr != nil || (kind == "symlink") != (fi.Mode()&os.ModeSymlink != 0) || (kind == "folder") != fi.IsDir() {
			t.Fatalf("%s: target not put back: %v %v", kind, fi, lerr)
		}
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim changed: %q", b)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
	// A target removed before the forced replace is published normally.
	p := filepath.Join(dir, "gone.png")
	os.WriteFile(p, []byte("old"), 0o644)
	publishBeforeReplace = func(string) { os.Remove(p) }
	err := PublishFile(p, []byte("new"), 0o644, true)
	publishBeforeReplace = nil
	if b, _ := os.ReadFile(p); err != nil || string(b) != "new" {
		t.Fatalf("gone target: %v %q", err, b)
	}
}
