package main

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/gitfile"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

func openReportGitFile(path string) (*os.File, error) {
	return gitfile.OpenRegular(path, false, math.MaxInt64)
}

func readReportGitFile(path string) (string, error) { return gitfile.Read(path) }

type reportGitRefs struct {
	packed map[string]map[string]bool
}

// item is the report's view of one discovered folder: bb scan's kind, rule,
// class and id, an unknown verdict, and the branch read from HEAD.
func (r *reportGitRefs) item(ctx context.Context, f worktrees.Found) core.Item {
	it := core.Item{ID: worktrees.ID("wt_", f.Path), Rule: worktrees.RuleLinked.ID, Kind: f.Kind, Path: f.Path,
		OwnerRepo: f.Owner, SafetyClass: worktrees.RuleLinked.Class, Verdict: verdictUnknown,
		Reasons: []core.Reason{{Code: reasonGitUnknown, Severity: core.Info}}}
	switch f.Kind {
	case "stale_registration":
		it.ID, it.Rule, it.SafetyClass = worktrees.StaleID(f.Owner, f.Path), worktrees.RuleStale.ID, worktrees.RuleStale.Class
	case "orphan_dir":
		it.Rule, it.SafetyClass = worktrees.RuleOrphan.ID, worktrees.RuleOrphan.Class
		it.Reasons = append(it.Reasons, core.NewReason(core.OrphanDir, core.Warn, nil))
		return it // no registration: nothing to read HEAD from
	}
	if f.Escape {
		it.Reasons = append(it.Reasons, core.NewReason(core.PathEscape, core.Block, nil))
	}
	if f.PointerErr != "" {
		// As bb scan: a .git file it couldn't read keeps the folder, never an orphan.
		it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": ".git file"}, f.PointerErr))
		return it
	}
	if f.Kind == "worktree" && f.Owner == "" {
		it.Reasons = append(it.Reasons, core.NewReason(core.OwnerRepoMissing, core.Warn, nil))
	}
	branch, resolved := "", false
	if f.Admin != "" && f.Common != "" {
		branch, resolved = r.head(ctx, f.Admin, f.Common)
	}
	it.Branch = branch
	if !resolved {
		it.Reasons = append(it.Reasons, core.Reason{Code: reasonHeadUnresolved, Severity: core.Info})
	}
	return it
}

// head resolves HEAD through loose refs first, then the common packed-refs.
// It uses object IDs only to recognize valid ref values.
func (r *reportGitRefs) head(ctx context.Context, gitDir, common string) (branch string, resolved bool) {
	value, err := readReportGitFile(filepath.Join(gitDir, "HEAD"))
	for range 5 {
		if err != nil || ctx.Err() != nil {
			break
		}
		ref, symbolic := strings.CutPrefix(value, "ref:")
		if !symbolic {
			return branch, reportObjectID(value)
		}
		ref = strings.TrimSpace(ref)
		if !gitfile.ValidRef(ref) {
			break
		}
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); branch == "" && ok {
			branch = name
		}
		dir := common
		for _, prefix := range []string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"} {
			if strings.HasPrefix(ref, prefix) {
				dir = gitDir
				break
			}
		}
		value, err = readReportGitFile(filepath.Join(dir, ref))
		if errors.Is(err, fs.ErrNotExist) && dir == common {
			return branch, r.packedHas(ctx, common, ref)
		}
	}
	return branch, false
}

func (r *reportGitRefs) packedHas(ctx context.Context, common, ref string) bool {
	if refs, ok := r.packed[common]; ok {
		return refs[ref]
	}
	refs := map[string]bool{}
	r.packed[common] = refs
	f, err := openReportGitFile(filepath.Join(common, "packed-refs"))
	if err != nil {
		return false
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for ctx.Err() == nil && lines.Scan() {
		oid, name, ok := strings.Cut(lines.Text(), " ")
		if ok && reportObjectID(oid) {
			refs[name] = true
		}
	}
	return refs[ref]
}

func reportObjectID(value string) bool {
	return gitfile.ObjectID(value, 20) || gitfile.ObjectID(value, 32)
}
