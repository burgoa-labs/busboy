package categories_test

import (
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// A build folder found by name belongs to the project above it (above
// node_modules for node_modules/.cache) and to that project's git repo.
func TestProjectDirsAndProcs(t *testing.T) {
	f := testfix.New(t)
	repo := filepath.Join(f.Home, "code", "mono")
	f.Write(repo, ".git/HEAD", "ref: refs/heads/main\n")
	web := filepath.Join(repo, "apps", "web")
	cache := filepath.Join(web, "node_modules", ".cache")
	f.Write(cache, "x", "x")
	names := []string{".next", "node_modules/.cache"}

	got := categories.ProjectDirs(core.Canonical(cache), names)
	want := []string{core.Canonical(web), core.Canonical(repo)}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("dirs %v, want %v", got, want)
	}
	procs := []core.Proc{
		{PID: 1, Cmd: "node", Cwd: core.Canonical(web)},                // dev server in the project
		{PID: 2, Cmd: "turbo", Cwd: core.Canonical(repo)},              // monorepo root
		{PID: 3, Cmd: "vim", Cwd: core.Canonical(cache)},               // inside: LIVE_SESSION's job
		{PID: 4, Cmd: "node", Cwd: filepath.Join(f.Home, "code")},      // above the project
		{PID: 5, Cmd: "node", Cwd: filepath.Join(f.Home, "code", "x")}, // another project
	}
	var pids []int
	for _, p := range categories.ProjectProcs(procs, core.Canonical(cache), names) {
		pids = append(pids, p.PID)
	}
	if len(pids) != 2 || pids[0] != 1 || pids[1] != 2 {
		t.Fatalf("project procs %v, want [1 2]", pids)
	}
}
