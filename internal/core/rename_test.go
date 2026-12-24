package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The no-clobber rename never replaces a file, folder or symlink at the
// destination, and moves when nothing is there.
func TestRenameNoClobber(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "src")
	os.MkdirAll(filepath.Join(src, "in"), 0o755)
	for _, mk := range []func(string){
		func(p string) { os.WriteFile(p, []byte("theirs"), 0o644) },
		func(p string) { os.MkdirAll(p, 0o755) },
		func(p string) { os.Symlink(filepath.Join(d, "nowhere"), p) },
	} {
		dst := filepath.Join(d, "dst")
		os.RemoveAll(dst)
		mk(dst)
		err := RenameNoClobber(src, dst)
		var ex *ErrDestExists
		if !errors.As(err, &ex) || !errors.Is(err, os.ErrExist) {
			t.Fatalf("existing destination: %v", err)
		}
		if _, err := os.Stat(filepath.Join(src, "in")); err != nil {
			t.Fatal("source moved")
		}
	}
	os.RemoveAll(filepath.Join(d, "dst"))
	if err := RenameNoClobber(src, filepath.Join(d, "dst")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "dst", "in")); err != nil {
		t.Fatal("not moved")
	}
	f := filepath.Join(d, "f")
	os.WriteFile(f, []byte("x"), 0o644)
	if err := RenameNoClobber(f, filepath.Join(d, "g")); err != nil {
		t.Fatal(err)
	}
}
