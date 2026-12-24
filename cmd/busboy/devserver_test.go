package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// A Next.js checkout with "next dev" running from the project root must not
// have its .next listed as safe to clear. A program working
// in the project keeps the folder itself (PROJECT_IN_USE), whatever the
// recent-commit protection says, and the check before each move refuses it.

// devProject builds a repository with old, gitignored build output.
func devProject(t *testing.T) (*testfix.Fix, string, string) {
	t.Helper()
	f := testfix.New(t)
	useFakeGH(t, f)
	repo := filepath.Join(f.Home, "code", "app")
	f.Write(repo, ".gitignore", ".next/\n")
	f.Git(repo, "init", "-q")
	next := filepath.Join(repo, ".next")
	f.Write(next, "server/app.js", strings.Repeat("x", 8192))
	f.Age(30, repo)
	return f, core.Canonical(repo), core.Canonical(next)
}

func useProcs(t *testing.T, pl func(core.Runner) core.ProcLister) {
	t.Helper()
	old := procLister
	procLister = pl
	t.Cleanup(func() { procLister = old })
}

func startProjectProcess(t *testing.T, project string) {
	t.Helper()
	// Keep a grandchild alive on stdin: the inventory ignores our direct children.
	// Closing the pipe lets both shells exit normally.
	cmd := exec.Command("sh", "-c", `exec 3<&0; (printf 'ready\n'; read -r line || :) <&3 & wait`)
	cmd.Dir = project
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("fixture process did not start: %q, %v", line, err)
	}
}

func TestUnscannedDependencyProcessProtection(t *testing.T) {
	f := testfix.New(t)
	t.Setenv("BUSBOY_LANG", "en")
	project := filepath.Join(f.Home, "app")
	nodeModules := filepath.Join(project, "node_modules")
	f.Write(nodeModules, "pkg/index.js", "module.exports = {}\n")
	rep := dfScan(t, f)
	if itemAt(rep, nodeModules) != nil {
		t.Fatal("fixture node_modules must be outside the scan results")
	}
	code, out, stderr := bb(t, "rm", nodeModules, "--dry-run", "--json")
	if code != 0 || !strings.Contains(out, `"tier": "reinstall"`) {
		t.Fatalf("idle dependency folder should be planned: exit %d, %s %s", code, out, stderr)
	}
	it := deps.Item(context.Background(), nodeModules, worktrees.Options{})
	plan := clean.Plan{Items: []core.Item{it}}

	t.Run("running process", func(t *testing.T) {
		startProjectProcess(t, project)
		useProcs(t, func(r core.Runner) core.ProcLister { return core.SystemProcs{R: r} })
		code, out, stderr := bb(t, "rm", nodeModules, "--reinstall-ok", "--yes", "--json")
		if code != 1 || !strings.Contains(out, `"refused":`) || !strings.Contains(out, "running in this project (likely a dev server)") {
			t.Errorf("planning should refuse the folder: exit %d, %s %s", code, out, stderr)
		}
		r := core.RealRunner{}
		res, err := clean.Execute(context.Background(), plan, clean.Options{IncludeReview: true, Procs: core.SystemProcs{R: r}})
		if err != nil || len(res.Moved) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "dev server") {
			t.Fatalf("pre-move check should refuse the folder: %+v, %v", res, err)
		}
	})
	t.Run("failed process inventory", func(t *testing.T) {
		procs := core.FakeProcs{Err: errors.New("process inventory failed")}
		useProcs(t, func(core.Runner) core.ProcLister { return procs })
		code, out, stderr := bb(t, "rm", nodeModules, "--reinstall-ok", "--yes", "--json")
		if code != 1 || !strings.Contains(out, "Could not check processes") {
			t.Errorf("planning should fail closed: exit %d, %s %s", code, out, stderr)
		}
		for _, lister := range []core.ProcLister{procs, nil} {
			res, err := clean.Execute(context.Background(), plan, clean.Options{IncludeReview: true, Procs: lister})
			if err != nil || len(res.Moved) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "could not verify which processes are running") {
				t.Fatalf("pre-move check should fail closed: %+v, %v", res, err)
			}
		}
	})
	if _, err := os.Stat(filepath.Join(nodeModules, "pkg", "index.js")); err != nil {
		t.Fatal(err)
	}
}

func TestDevServerKeepsBuildFolderAfterRecentProtectionExpired(t *testing.T) {
	_, repo, next := devProject(t)

	// Nothing running: the old build output is safe to clear, and the
	// recent-commit protection (default 14 days) no longer holds the project.
	useProcs(t, func(core.Runner) core.ProcLister { return core.FakeProcs{} })
	rep := dfScan(t, nil)
	it := itemAt(rep, next)
	if it == nil || it.Verdict != core.Removable {
		t.Fatalf("setup: idle .next should be removable: %+v", it)
	}
	if p := guard.New(guard.DefaultDays).Check(*it); p != nil {
		t.Fatalf("setup: recent-commit protection should have expired: %+v", p)
	}
	for _, args := range [][]string{{"clean", "--dry-run"}, {"quick", "--dry-run"}} {
		if _, out, _ := bb(t, args...); !strings.Contains(out, "app/.next") {
			t.Fatalf("setup: %v should plan the idle .next:\n%s", args, out)
		}
	}

	// The process works from the project root, as next dev does.
	procs := core.FakeProcs{Procs: []core.Proc{{PID: 4702, Cmd: "next-server", Cwd: repo}}}
	useProcs(t, func(core.Runner) core.ProcLister { return procs })
	rep = dfScan(t, nil)
	it = itemAt(rep, next)
	if it == nil || it.Verdict != core.Keep || !it.Has(core.ProjectInUse) {
		t.Fatalf(".next of a running dev server must be keep with PROJECT_IN_USE: %+v", it)
	}
	found := false
	for _, r := range it.Reasons {
		if r.Code == core.ProjectInUse {
			found = strings.Contains(strings.Join(r.Evidence, " "), "4702") && strings.Contains(r.Message, "dev server")
		}
	}
	if !found {
		t.Fatalf("reason should name the process and say dev server: %+v", it.Reasons)
	}
	if rep.Totals.ByVerdict["removable"] != 0 {
		t.Fatalf("nothing should be safe to clear: %+v", rep.Totals)
	}

	// The plans agree.
	for _, args := range [][]string{{"clean", "--dry-run"}, {"quick", "--dry-run"}} {
		if _, out, _ := bb(t, args...); strings.Contains(out, "app/.next") {
			t.Fatalf("%v plans the running dev server's .next:\n%s", args, out)
		}
	}
	code, out, _ := bb(t, "rm", next, "--yes", "--json")
	if code == 0 {
		t.Fatalf("rm must refuse the running dev server's .next: %s", out)
	}
	if _, err := os.Stat(next); err != nil {
		t.Fatal(".next was moved")
	}
}

// The scan saw nothing running, then the dev server started: the check right
// before the move must refuse the folder.
func TestDevServerRefusedByPreMoveCheck(t *testing.T) {
	_, repo, next := devProject(t)
	useProcs(t, func(core.Runner) core.ProcLister { return core.FakeProcs{} })
	rep := dfScan(t, nil)
	it := itemAt(rep, next)
	if it == nil || it.Verdict != core.Removable {
		t.Fatalf("setup: idle .next should be removable: %+v", it)
	}
	plan, err := clean.MakePlan([]core.Item{*it}, clean.PlanOptions{})
	if err != nil || len(plan.Items) != 1 {
		t.Fatalf("setup plan: %v %+v", err, plan)
	}

	for _, tc := range []struct {
		name, why string
		procs     core.FakeProcs
	}{
		{"running server", "dev server", core.FakeProcs{Procs: []core.Proc{{PID: 4702, Cmd: "next-server", Cwd: repo}}}},
		{"failed process inventory", "could not verify", core.FakeProcs{Err: errors.New("lsof failed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := core.RealRunner{}
			res, err := clean.Execute(context.Background(), plan, clean.Options{
				Config: config.Default(), Lang: "en", WT: worktrees.Options{Runner: r, GH: ghFor(r)}, Procs: tc.procs,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Moved) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, tc.why) {
				t.Fatalf("pre-move check must refuse: %+v", res)
			}
			if _, err := os.Stat(filepath.Join(next, "server", "app.js")); err != nil {
				t.Fatal(".next was moved")
			}
		})
	}
	t.Run("invoked from the idle project", func(t *testing.T) {
		t.Chdir(repo)
		r := core.RealRunner{}
		res, err := clean.Execute(context.Background(), plan, clean.Options{
			Config: config.Default(), Lang: "en", WT: worktrees.Options{Runner: r, GH: ghFor(r)},
			Procs: core.FakeProcs{Procs: []core.Proc{
				{PID: os.Getpid(), PPID: os.Getppid(), Cmd: "busboy", Cwd: repo},
				{PID: os.Getppid(), Cmd: "sh", Cwd: repo},
			}},
		})
		if err != nil || len(res.Moved) != 1 || len(res.Skipped) != 0 {
			t.Fatalf("busboy and its invoking shell shouldn't keep an idle build folder: %+v %v", res, err)
		}
	})

}

// A monorepo: the dev server runs from the repo root, the build folder is in
// apps/web. A program in another project doesn't count.
func TestDevServerMonorepoRootAndOtherProject(t *testing.T) {
	f := testfix.New(t)
	useFakeGH(t, f)
	repo := filepath.Join(f.Home, "code", "mono")
	f.Write(repo, ".gitignore", ".next/\n")
	f.Git(repo, "init", "-q")
	next := filepath.Join(repo, "apps", "web", ".next")
	f.Write(next, "a.js", "x")
	other := filepath.Join(f.Home, "code", "other")
	f.Write(other, "README.md", "x")
	f.Age(30, repo)

	useProcs(t, func(core.Runner) core.ProcLister {
		return core.FakeProcs{Procs: []core.Proc{{PID: 77, Cmd: "node", Cwd: core.Canonical(other)}}}
	})
	if it := itemAt(dfScan(t, nil), next); it == nil || it.Verdict != core.Removable {
		t.Fatalf("a program in another project must not hold this .next: %+v", it)
	}
	useProcs(t, func(core.Runner) core.ProcLister {
		return core.FakeProcs{Procs: []core.Proc{{PID: 78, Cmd: "turbo", Cwd: core.Canonical(repo)}}}
	})
	if it := itemAt(dfScan(t, nil), next); it == nil || it.Verdict != core.Keep || !it.Has(core.ProjectInUse) {
		t.Fatalf("a dev server at the monorepo root must hold apps/web/.next: %+v", it)
	}
	// No process list at all: never safe to clear.
	useProcs(t, func(core.Runner) core.ProcLister { return core.FakeProcs{Err: errors.New("lsof failed")} })
	if it := itemAt(dfScan(t, nil), next); it == nil || it.Verdict != core.Keep || !it.Has(core.ProbeFailed) {
		t.Fatalf("without a process list the folder must be kept: %+v", it)
	}
}
