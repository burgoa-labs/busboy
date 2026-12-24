package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
)

// A scan whose deadline or cancellation stops it while it is
// checking remembered paths is partial, never a complete report with only
// some remembered rows.
func TestRememberedEnumerationStoppingIsPartial(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	var rem []config.Remembered
	for _, n := range []string{"a", "b", "c"} {
		p := filepath.Join(home, "notes", n)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		rem = append(rem, config.Remembered{Path: p, Match: config.MatchExact})
	}
	cfg := &config.Config{Remembered: rem}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rememberedHook = func(i int) {
		if i == 1 {
			cancel() // the deadline arrives after the first remembered entry
		}
	}
	t.Cleanup(func() { rememberedHook = nil })
	rep, err := Run(ctx, Options{Config: cfg, Roots: []string{t.TempDir()}, Runner: core.RealRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Incomplete || rep.OK || rep.Error == "" {
		t.Fatalf("stopped remembered enumeration: incomplete %v ok %v error %q", rep.Incomplete, rep.OK, rep.Error)
	}
	// The whole list, uninterrupted, is complete.
	rememberedHook = nil
	rep, err = Run(context.Background(), Options{Config: cfg, Roots: []string{t.TempDir()}, Runner: core.RealRunner{}})
	if err != nil || rep.Incomplete {
		t.Fatalf("full run: %v incomplete %v %v", err, rep.Incomplete, rep.Warnings)
	}
	n := 0
	for _, it := range rep.Items {
		if it.Group == core.GroupRemembered {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("want 3 remembered rows, got %d", n)
	}
}

// A name entry whose parent folder can't be read marks the scan
// partial instead of silently listing nothing.
func TestRememberedNameParentUnreadableIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	parent := filepath.Join(home, "code")
	if err := os.MkdirAll(filepath.Join(parent, "app", "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o300); err != nil { // no read: can't be listed
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	cfg := &config.Config{Remembered: []config.Remembered{{Path: filepath.Join(parent, "*", "build"), Match: config.MatchName}}}
	rep, err := Run(context.Background(), Options{Config: cfg, Roots: []string{t.TempDir()}, Runner: core.RealRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Incomplete || rep.OK {
		t.Fatalf("unreadable remembered parent: incomplete %v ok %v warnings %v", rep.Incomplete, rep.OK, rep.Warnings)
	}
}
