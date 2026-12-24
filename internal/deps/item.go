package deps

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

const Category = "deps.on_purpose"

// Item describes a dependency folder that the scan didn't list (for example a
// node_modules younger than the category's minimum age), so "bb rm <path>"
// can still name it on purpose. A folder with git metadata at its top (a
// .git entry of any kind, or one that can't be looked up) or a repo nested
// inside is kept: this fallback runs no git, so it can't confirm that
// removing it loses nothing.
func Item(ctx context.Context, path string, wo worktrees.Options) core.Item {
	path = core.Canonical(path)
	fi, _ := os.Lstat(path)
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	si := core.Measure(sctx, path)
	cancel()
	it := core.Item{ID: worktrees.ID("dp_", path), Rule: Category, Kind: "category", Category: Category,
		Label: "Reinstall needed (on purpose only)", SafetyClass: core.S1, Path: path, Verdict: core.Review,
		SizeBytes: si.Bytes, SizeComplete: si.Complete, NewestMTime: si.NewestMTime, UniqueCommits: []string{}, Reasons: []core.Reason{}}
	it.Fingerprint.SizeBytes = si.Bytes
	if fi != nil {
		it.Fingerprint.DirMTimeNs = fi.ModTime().UnixNano()
		it.Fingerprint.Dev, it.Fingerprint.Ino = core.StatID(fi)
	}
	if si.Complete {
		it.Fingerprint.ContentNs = si.ContentNs
	}
	switch _, err := os.Lstat(filepath.Join(path, ".git")); {
	case err == nil:
		it.Reasons = append(it.Reasons, core.NewReason(core.ContainsGit, core.Block, nil, filepath.Join(path, ".git")))
	case !errors.Is(err, fs.ErrNotExist):
		it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": ".git file"}, err.Error()))
	}
	if si.HasNestedGit {
		it.Reasons = append(it.Reasons, core.NewReason(core.ContainsGit, core.Block, nil))
	}
	if !si.Complete || si.Errors != 0 {
		it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "dependency folder contents"}))
	}
	if r, ok := worktrees.SelfReason(wo, path); ok {
		it.Reasons = append(it.Reasons, r)
	}
	if wo.ProcErr != nil {
		it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "processes"}, wo.ProcErr.Error()))
	} else {
		if live := core.ProcsUnder(wo.Procs, path); len(live) > 0 {
			it.Reasons = append(it.Reasons, worktrees.LiveReason(live))
			for _, p := range live {
				it.Fingerprint.LiveProcs = append(it.Fingerprint.LiveProcs, p.PID)
			}
		}
		if r, ok := categories.ProjectInUseReason(wo.Procs, path, nil); ok {
			it.Reasons = append(it.Reasons, r)
		}
	}
	for _, r := range it.Reasons {
		if r.Severity == core.Block {
			it.Verdict = core.Keep
			break
		}
	}
	return it
}
