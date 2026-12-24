package core

import (
	"context"
	"errors"
	"strings"
)

// Git runs read-only git commands through a Runner.
type Git struct{ R Runner }

// Out returns trimmed stdout or an error.
func (g Git) Out(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := g.R.Run(ctx, dir, append([]string{"git"}, args...)...)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(res.Stdout, "\n"), nil
}

// Raw returns stdout untrimmed.
func (g Git) Raw(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := g.R.Run(ctx, dir, append([]string{"git"}, args...)...)
	return res.Stdout, err
}

// UniqueCommits lists commits reachable from tip that exist in NO
// remote-tracking ref. Anything it returns exists only on this Mac.
func (g Git) UniqueCommits(ctx context.Context, dir, tip string) ([]string, error) {
	out, err := g.Out(ctx, dir, "rev-list", tip, "--not", "--remotes")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// IsAncestor reports whether a is an ancestor of (or equal to) b.
// Exit 1 means "no"; any other failure is an error (fail closed upstream).
func (g Git) IsAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	_, err := g.R.Run(ctx, dir, "git", "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var ee *ErrExit
	if errors.As(err, &ee) && ee.Res.ExitCode == 1 {
		return false, nil
	}
	return false, err
}

// WorktreeEntry is one block of git worktree list --porcelain.
type WorktreeEntry struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	Bare     bool
	Locked   bool
	Prunable bool
	// Admin is the worktree's own git dir ($GIT_COMMON_DIR/worktrees/<id>)
	// when the list was read from git's files; empty from git itself.
	Admin string
}

// ListWorktrees parses git worktree list --porcelain for a repo.
func (g Git) ListWorktrees(ctx context.Context, repo string) ([]WorktreeEntry, error) {
	out, err := g.Raw(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []WorktreeEntry
	var cur *WorktreeEntry
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			list = append(list, WorktreeEntry{Path: strings.TrimPrefix(line, "worktree ")})
			cur = &list[len(list)-1]
		case cur == nil:
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "detached":
			cur.Detached = true
		case line == "bare":
			cur.Bare = true
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.Locked = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		}
	}
	return list, nil
}
