package deps

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// The bb rm fallback for a dependency folder runs no git,
// so any git metadata it can't confirm (a .git entry at the top, one that
// can't be looked up, a repo nested inside) keeps the folder.
func TestItemKeepsGitMetadata(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, files map[string]string) string {
		dir := filepath.Join(root, name, "node_modules")
		for rel, content := range files {
			p := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	plain := mk("plain", map[string]string{"pkg/index.js": "x"})
	if it := Item(context.Background(), plain, worktrees.Options{}); it.Verdict != core.Review {
		t.Errorf("plain: %s %v", it.Verdict, it.Codes())
	}
	gitFile := mk("gitfile", map[string]string{".git": "gitdir: /nonexistent\n", "pkg/index.js": "x"})
	nested := mk("nested", map[string]string{"pkg/.git/HEAD": "ref: refs/heads/main\n"})
	for _, p := range []string{gitFile, nested} {
		if it := Item(context.Background(), p, worktrees.Options{}); it.Verdict != core.Keep || !it.Has(core.ContainsGit) {
			t.Errorf("%s: %s %v", p, it.Verdict, it.Codes())
		}
	}
	if os.Geteuid() != 0 {
		noLookup := mk("nolookup", map[string]string{"pkg/index.js": "x"})
		if err := os.Chmod(noLookup, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(noLookup, 0o755) })
		if it := Item(context.Background(), noLookup, worktrees.Options{}); it.Verdict != core.Keep || !it.Has(core.ProbeFailed) {
			t.Errorf("no lookup: %s %v", it.Verdict, it.Codes())
		}
	}
}
