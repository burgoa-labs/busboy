package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/scan/gitignore"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

const (
	verdictUnknown       = "unknown"
	reasonGitUnknown     = "GIT_STATE_UNKNOWN"
	reasonHeadUnresolved = "GIT_HEAD_UNRESOLVED"
	warningGitNotRun     = "report_scan_git_not_run"
	// warningIgnoreUnknown: a require_gitignored match whose ignore state
	// couldn't be decided from files alone was left out (bb scan would
	// have asked git check-ignore).
	warningIgnoreUnknown = "report_scan_gitignore_unknown"
	reportScanBudget     = 90 * time.Second
)

func reportScan(spOut io.Writer) (*scan.Report, error) {
	return reportScanCtx(context.Background(), spOut)
}

func reportScanCtx(ctx context.Context, spOut io.Writer) (*scan.Report, error) {
	return scanReportFilesystem(ctx, spOut, reportScanBudget, core.Measure)
}

// parallel runs fn(i) for i in [0,n) on up to workers goroutines, starting
// none once ctx is done.
func parallel(ctx context.Context, n, workers int, fn func(i int)) {
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
launch:
	for i := range n {
		select {
		case <-ctx.Done():
			break launch
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer core.RecordPanic()
			defer func() { <-sem }()
			if ctx.Err() == nil {
				fn(i)
			}
		}()
	}
	wg.Wait()
}

// scanReportFilesystem lists what bb scan lists, found the same way
// (worktrees.Discover and the same category filters) and measured with the
// same per-item budgets and worker counts, but reads only local filesystem
// metadata: it never runs a program (git, gh, ps), never asks the network
// and never walks the commit graph, so every verdict is unknown. A category
// that needs git check-ignore gets git's answer worked out from the ignore
// files and the index (package gitignore); where that can't be decided
// offline the match is left out and the report says so in a warning.
func scanReportFilesystem(ctx context.Context, spOut io.Writer, budget time.Duration, measure func(context.Context, string) core.SizeInfo) (*scan.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	start := time.Now()
	cfg, err := config.Load("")
	if err != nil {
		return nil, err
	}
	sp := startSpinner(spOut, "🔍 Scanning for the report…")
	defer sp.end()

	rep := &scan.Report{Schema: scan.SchemaVersion, StartedAt: start.UTC(), ConfigSource: cfg.Source,
		Items: []core.Item{}, Warnings: []string{warningGitNotRun}}
	roots := cfg.WorktreeRoots
	if len(roots) == 0 {
		roots = worktrees.DefaultRoots
	}
	rep.Roots = worktrees.ExpandRootsContext(ctx, roots)

	sizer := func(itemBudget time.Duration) func(*core.Item, string) core.SizeInfo {
		return func(it *core.Item, path string) core.SizeInfo {
			sctx, cancel := context.WithTimeout(ctx, itemBudget)
			defer cancel()
			si := measure(sctx, path)
			// An entry the walk couldn't read means the size is partial.
			it.SizeBytes, it.SizeComplete, it.NewestMTime = si.Bytes, si.Complete && si.Errors == 0, si.NewestMTime
			return si
		}
	}

	found := worktrees.Discover(ctx, worktrees.Options{Roots: roots}, worktrees.FileRepos{})
	refs := reportGitRefs{packed: map[string]map[string]bool{}}
	wtItems := make([]core.Item, len(found))
	done := make([]bool, len(found))
	for i, f := range found {
		if ctx.Err() != nil {
			break
		}
		wtItems[i] = refs.item(ctx, f)
	}
	sizeWT := sizer(worktrees.SizeBudget)
	parallel(ctx, len(found), worktrees.Workers, func(i int) {
		if found[i].Kind == "stale_registration" {
			wtItems[i].SizeComplete = true // only the registration remains
		} else {
			sizeWT(&wtItems[i], found[i].Path)
		}
		done[i] = true
	})

	type job struct {
		c config.Category
		p string
	}
	var jobs []job
	for _, c := range cfg.Active() {
		if ctx.Err() != nil {
			break
		}
		for _, p := range categories.EnumerateContext(ctx, c) {
			jobs = append(jobs, job{c, p})
		}
	}
	ign := gitignore.New()
	catItems := make([]core.Item, len(jobs))
	listed := make([]bool, len(jobs))
	unsure := make([]bool, len(jobs))
	sizeCat := sizer(categories.SizeBudget)
	parallel(ctx, len(jobs), categories.EvalWorkers, func(i int) {
		catItems[i], listed[i], unsure[i] = reportCategoryItem(ctx, jobs[i].c, jobs[i].p, start, sizeCat, ign)
	})

	var items []core.Item
	for i := range wtItems {
		if done[i] {
			items = append(items, wtItems[i])
		}
	}
	ignoreUnknown := false
	for i := range jobs {
		if listed[i] {
			items = append(items, catItems[i])
		}
		ignoreUnknown = ignoreUnknown || unsure[i]
	}
	if ignoreUnknown {
		rep.Warnings = append(rep.Warnings, warningIgnoreUnknown)
	}

	rep.Items = scan.Merge(items)
	if rep.Items == nil {
		rep.Items = []core.Item{}
	}
	for i := range rep.Items {
		rep.Items[i].Verdict = verdictUnknown // Merge keeps the most conservative; unknown stays unknown
	}
	rep.Totals = scan.TotalsOf(rep.Items)
	// As in bb scan: incomplete means the scan ran out of time. A folder
	// that couldn't be measured in full says so in its own size_complete.
	rep.Incomplete = ctx.Err() != nil
	rep.OK = !rep.Incomplete
	if rep.Incomplete {
		rep.Error = partialScanMsg
	}
	rep.DurationMs = time.Since(start).Milliseconds()
	return rep, nil
}

// reportCategoryItem is categories.Evaluate without git or processes: the
// same match, size, age and size filters, and require_gitignored decided
// from git's ignore files and index (gitignore.Checker) instead of git
// check-ignore. ok=false means bb scan wouldn't list it; unsure means the
// ignore state couldn't be decided offline, so it is left out.
func reportCategoryItem(ctx context.Context, c config.Category, raw string, now time.Time, size func(*core.Item, string) core.SizeInfo, ign *gitignore.Checker) (it core.Item, ok, unsure bool) {
	fi, err := os.Lstat(raw)
	if err != nil || core.Sensitive(raw) {
		return core.Item{}, false, false
	}
	path := core.Canonical(raw)
	it = core.Item{ID: worktrees.ID("ct_", path), Rule: "category." + c.ID, Kind: "category", Category: c.ID,
		Label: c.Label("en"), SafetyClass: c.SafetyClass, Path: path, Verdict: verdictUnknown,
		Reasons: []core.Reason{{Code: reasonGitUnknown, Severity: core.Info}}}
	var si core.SizeInfo
	if fi.Mode()&os.ModeSymlink != 0 {
		si = core.SizeInfo{Complete: true, NewestMTime: fi.ModTime().Unix()}
		it.SizeComplete, it.NewestMTime = true, si.NewestMTime
		it.Reasons = append(it.Reasons, core.NewReason(core.PathEscape, core.Block, nil))
	} else {
		si = size(&it, raw)
	}
	// The filter sees the walk as bb scan does (unreadable entries don't
	// stop an age or size from counting).
	if categories.TooNewOrSmall(c.Match, si, now) {
		return core.Item{}, false, false
	}
	if c.Match.RequireGitignored {
		// bb scan runs the worktree engine instead when the folder has any
		// .git entry at its top, or one it can't look up.
		_, gitErr := os.Lstat(filepath.Join(path, ".git"))
		topGit := fi.IsDir() && !errors.Is(gitErr, fs.ErrNotExist)
		if !topGit {
			repo := categories.FindRepo(path)
			if repo == "" {
				return core.Item{}, false, false
			}
			switch st, _ := ign.Check(ctx, repo, path); st {
			case gitignore.Ignored:
			case gitignore.NotIgnored:
				return core.Item{}, false, false // tracked or not ignored: bb scan drops it
			default:
				return core.Item{}, false, true
			}
		}
	}
	return it, true, false
}
