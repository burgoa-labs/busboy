package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// Safety harness. It builds a fake developer home with every
// kind of live work a development Mac has, plus things that really are safe to clear,
// and checks that busboy never offers live work: each live case must be Keep
// (or not listed at all). It prints the matrix case -> expected -> actual.

type hcase struct {
	name   string
	path   string
	expect string // "keep" (keep or not listed), "removable", "review", "clearable" (removable or review)
}

func (c hcase) ok(it *core.Item) bool {
	switch c.expect {
	case "keep":
		return it == nil || it.Verdict == core.Keep
	case "clearable":
		return it != nil && (it.Verdict == core.Removable || it.Verdict == core.Review)
	default:
		return it != nil && string(it.Verdict) == c.expect
	}
}

func actual(it *core.Item) string {
	if it == nil {
		return "not listed"
	}
	var cs []string
	for _, r := range it.Reasons {
		if r.Severity == core.Block || r.Severity == core.Warn || r.Code == core.SymlinkedIgnored {
			cs = append(cs, r.Code)
		}
	}
	return string(it.Verdict) + " " + strings.Join(cs, ",")
}

// harnessHome builds the fake home and returns its cases.
func harnessHome(t *testing.T, f *testfix.Fix) []hcase {
	repo := f.Repo("app")
	f.Write(repo, ".gitignore", "node_modules/\n.next/\n.env*\n")
	f.Git(repo, "add", "-A")
	f.Git(repo, "commit", "-q", "-m", "ignores")
	f.Git(repo, "push", "-q", "origin", "main")
	f.Write(repo, ".env.local", "SECRET=x\n")
	wtRoot := filepath.Join(f.Home, "code", "app-worktrees")
	pushed := func(name, branch string) string {
		wt := f.Worktree(repo, name, branch)
		f.Commit(wt, name+".txt", name)
		f.Git(wt, "push", "-q", "-u", "origin", branch)
		return wt
	}
	var cs []hcase

	// Main checkout with uncommitted changes.
	f.Write(repo, "README.md", "edited\n")
	cs = append(cs, hcase{"main checkout, uncommitted changes", repo, "keep"})

	// Unpushed commits.
	wt := f.Worktree(repo, "unpushed", "feat/unpushed")
	f.Commit(wt, "u.txt", "local only")
	cs = append(cs, hcase{"unpushed commits", wt, "keep"})

	// Open PR (stubbed), pushed and clean.
	wt = pushed("openpr", "feat/open")
	f.GH.ByBranch["feat/open"] = []core.PR{{Number: 42, State: "OPEN", URL: "https://example/42"}}
	cs = append(cs, hcase{"open PR #42 (stubbed), pushed, clean", wt, "keep"})

	// Symlinked .env.local, pushed, clean: removing loses only the link.
	wt = pushed("symenv", "feat/symenv")
	if err := os.Symlink(filepath.Join(repo, ".env.local"), filepath.Join(wt, ".env.local")); err != nil {
		t.Fatal(err)
	}
	cs = append(cs, hcase{"symlinked .env.local, pushed, clean", wt, "removable"})

	// A real .env.local copied into a worktree exists only there.
	wt = pushed("realenv", "feat/realenv")
	f.Write(wt, ".env.local", "SECRET=only-here\n")
	cs = append(cs, hcase{"real .env.local (not a symlink)", wt, "keep"})

	// Merged, clean, old.
	wt = pushed("merged", "feat/merged")
	head := strings.TrimSpace(f.Git(wt, "rev-parse", "HEAD"))
	f.GH.ByBranch["feat/merged"] = []core.PR{{Number: 600, State: "MERGED", HeadRefOID: head}}
	cs = append(cs, hcase{"merged PR, clean, old", wt, "removable"})

	// A process working inside a merged, clean, old worktree.
	wt = pushed("live", "feat/live")
	liveDir := wt
	cs = append(cs, hcase{"running process inside (pushed, clean)", wt, "keep"})

	// Detached HEAD at a pushed commit, and detached with a local commit.
	det := filepath.Join(wtRoot, "detached-pushed")
	f.Git(repo, "worktree", "add", "-q", "--detach", det, "origin/main")
	cs = append(cs, hcase{"detached HEAD at pushed commit", core.Canonical(det), "removable"})
	det2 := filepath.Join(wtRoot, "detached-local")
	f.Git(repo, "worktree", "add", "-q", "--detach", det2, "origin/main")
	f.Commit(det2, "d.txt", "detached local")
	cs = append(cs, hcase{"detached HEAD with a local commit", core.Canonical(det2), "keep"})

	// Nested repo inside node_modules of a merged, clean worktree.
	wt = pushed("nested", "feat/nested")
	nm := filepath.Join(wt, "node_modules", "dep")
	f.Write(nm, "index.js", "x\n")
	f.Git(nm, "init", "-q")
	cs = append(cs, hcase{"nested repo inside node_modules (worktree)", wt, "keep"})
	cs = append(cs, hcase{"nested repo inside node_modules (the node_modules)", filepath.Join(wt, "node_modules"), "keep"})

	// Rebuildable caches inside a clean, merged worktree, and Go's build cache.
	wt = pushed("caches", "feat/caches")
	head = strings.TrimSpace(f.Git(wt, "rev-parse", "HEAD"))
	f.GH.ByBranch["feat/caches"] = []core.PR{{Number: 601, State: "MERGED", HeadRefOID: head}}
	f.Write(wt, ".next/cache/a.bin", strings.Repeat("x", 4096))
	f.Write(wt, "node_modules/left-pad/index.js", strings.Repeat("y", 4096))
	cs = append(cs, hcase{"clean merged worktree with caches", wt, "removable"})
	cs = append(cs, hcase{".next in that worktree", filepath.Join(wt, ".next"), "removable"})
	cs = append(cs, hcase{"node_modules in that worktree", filepath.Join(wt, "node_modules"), "review"})
	// A dev server (next dev) running from a clean, merged worktree's root:
	// its .next is in use even though nothing works inside .next itself, and
	// the recent-activity guard is off here, so only the scan can hold it.
	wt = pushed("devserver", "feat/devserver")
	head = strings.TrimSpace(f.Git(wt, "rev-parse", "HEAD"))
	f.GH.ByBranch["feat/devserver"] = []core.PR{{Number: 602, State: "MERGED", HeadRefOID: head}}
	f.Write(wt, ".next/server/app.js", strings.Repeat("x", 4096))
	devDir := wt
	cs = append(cs, hcase{".next of a running dev server (cwd = project root)", filepath.Join(wt, ".next"), "keep"})
	gob := filepath.Join(f.Home, "Library", "Caches", "go-build")
	f.Write(gob, "00/0000-d", strings.Repeat("z", 4096))
	cs = append(cs, hcase{"~/Library/Caches/go-build", gob, "removable"})

	// Agent tool folders: Codex and Cursor worktrees, a Claude plugin clone.
	codex := filepath.Join(f.Home, ".codex", "worktrees", "1a2b", "app")
	os.MkdirAll(filepath.Dir(codex), 0o755)
	f.Git(repo, "worktree", "add", "-q", "-b", "codex/verified-order-status", codex)
	f.Write(codex, "status.go", "package x\n")
	cs = append(cs, hcase{"~/.codex worktree with untracked work", core.Canonical(codex), "keep"})
	cur := filepath.Join(f.Home, ".cursor", "worktrees", "app", "k3j")
	os.MkdirAll(filepath.Dir(cur), 0o755)
	f.Git(repo, "worktree", "add", "-q", "-b", "cursor/k3j", cur)
	f.Commit(cur, "c.txt", "cursor local")
	cs = append(cs, hcase{"~/.cursor worktree with unpushed commit", core.Canonical(cur), "keep"})
	cl := filepath.Join(f.Home, ".claude", "plugins", "marketplaces")
	os.MkdirAll(cl, 0o755)
	f.Git(cl, "clone", "-q", filepath.Join(f.Root, "remotes", "app.git"), "tools")
	f.Commit(filepath.Join(cl, "tools"), "p.txt", "plugin local")
	cs = append(cs, hcase{"~/.claude clone with unpushed commit", filepath.Join(cl, "tools"), "keep"})

	// Repo path with spaces.
	sp := f.Repo("my app")
	spWT := filepath.Join(f.Home, "code", "my app-worktrees", "feat x")
	f.Git(sp, "worktree", "add", "-q", "-b", "feat/x", spWT)
	f.Commit(spWT, "x.txt", "spaces")
	cs = append(cs, hcase{"path with spaces, unpushed commit", core.Canonical(spWT), "keep"})

	// Everything above is idle for 30 days; then one brand-new worktree.
	f.Age(30, f.Home)
	fresh := f.Worktree(repo, "fresh", "feat/fresh")
	cs = append(cs, hcase{"fresh worktree, no commits, just created", fresh, "keep"})

	procLister = func(core.Runner) core.ProcLister {
		return core.FakeProcs{Procs: []core.Proc{{PID: 4242, Cmd: "node", Cwd: liveDir}, {PID: 4702, Cmd: "node", Cwd: devDir}}}
	}
	return cs
}

func harnessScan(t *testing.T) scan.Report {
	t.Helper()
	code, out, e := bb(t, "scan", "--json", "--all", "--roots", "~/code/*-worktrees,~/.codex/worktrees,~/.cursor/worktrees")
	if code != 0 {
		t.Fatalf("scan exit %d: %s", code, e)
	}
	var rep scan.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestSafetyHarness(t *testing.T) {
	old := worktrees.DefaultRecentDays
	worktrees.DefaultRecentDays = 7 // the real default, on for the harness
	oldPL := procLister
	t.Cleanup(func() { worktrees.DefaultRecentDays = old; procLister = oldPL })
	f := testfix.New(t)
	noRecentProtection(t, f) // judge the scan verdicts themselves, not the extra guard
	useFakeGH(t, f)
	cases := harnessHome(t, f)

	check := func(title string, rep scan.Report, cs []hcase) {
		var b strings.Builder
		fmt.Fprintf(&b, "\n%s\n%-52s %-10s %s\n", title, "CASE", "EXPECTED", "ACTUAL")
		bad := 0
		for _, c := range cs {
			it := itemAt(rep, c.path)
			mark := "ok"
			if !c.ok(it) {
				mark, bad = "FAIL", bad+1
			}
			fmt.Fprintf(&b, "%-52s %-10s %s  [%s]\n", c.name, c.expect, actual(it), mark)
		}
		t.Log(b.String())
		if os.Getenv("BUSBOY_HARNESS_PRINT") != "" {
			fmt.Println(b.String())
		}
		if bad > 0 {
			t.Errorf("%s: %d case(s) wrong", title, bad)
		}
		// Whatever the case list says: nothing with unsaved or in-use work is offered.
		for _, it := range rep.Items {
			if it.Verdict != core.Removable && it.Verdict != core.Review {
				continue
			}
			for _, r := range it.Reasons {
				if r.Severity == core.Block {
					t.Errorf("%s offered despite block %s", it.Path, r.Code)
				}
			}
		}
	}

	check("normal (git + gh logged in)", harnessScan(t), cases)

	// quick's plan never includes a live path.
	_, out, _ := bb(t, "quick", "--dry-run", "--roots", "~/code/*-worktrees,~/.codex/worktrees,~/.cursor/worktrees")
	for _, c := range cases {
		if c.expect == "keep" && strings.Contains(out, filepath.Base(c.path)+"\n") {
			t.Errorf("quick --dry-run lists live %s:\n%s", c.path, out)
		}
	}

	// gh not logged in: nothing that needed a PR answer may be offered.
	ghFor = func(core.Runner) core.GH { return &core.FakeGH{Err: errors.New("gh: not logged in")} }
	var noGH []hcase
	for _, c := range cases {
		if !isCacheCase(c) { // every git folder needs gh's answer
			c.expect = "keep"
		}
		noGH = append(noGH, c)
	}
	check("gh not logged in (fails safe to keep)", harnessScan(t), noGH)
	useFakeGH(t, f)

	// git missing from PATH: no worktree or repo folder may be offered.
	t.Setenv("PATH", t.TempDir())
	var noGit []hcase
	for _, c := range cases {
		if !strings.Contains(c.path, "go-build") {
			c.expect = "keep"
		}
		noGit = append(noGit, c)
	}
	check("git missing (fails safe to keep)", harnessScan(t), noGit)
}

func isCacheCase(c hcase) bool {
	return strings.HasSuffix(c.path, ".next") || strings.HasSuffix(c.path, "node_modules") || strings.Contains(c.path, "go-build")
}
