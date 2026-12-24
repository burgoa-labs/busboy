package worktrees

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/gitfile"
)

// RepoReader answers the two questions discovery asks about repositories.
// The normal scan asks git (gitRepos); the report scan reads git's own files
// (FileRepos) and never starts a program. Both feed the same discovery, so
// bb scan and bb report --scan list the same folders with the same kinds.
type RepoReader interface {
	// CommonDir returns the canonical common git dir of the linked worktree
	// at dir, whose .git file points at admin.
	CommonDir(ctx context.Context, dir, admin string) (string, error)
	// List is git worktree list for repo: the main working tree first.
	List(ctx context.Context, repo string) ([]core.WorktreeEntry, error)
}

type gitRepos struct{ g core.Git }

func (r gitRepos) CommonDir(ctx context.Context, dir, _ string) (string, error) {
	common, err := r.g.Out(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return core.Canonical(common), nil
}

func (r gitRepos) List(ctx context.Context, repo string) ([]core.WorktreeEntry, error) {
	return r.g.ListWorktrees(ctx, repo)
}

// FileRepos reads worktree registrations from git's files, the way git
// worktree list does: never a program, the network or the commit graph.
// Entries carry no HEAD object id; Branch comes from a symbolic HEAD.
type FileRepos struct{}

// CommonDir follows admin/commondir; without one the admin dir is the
// common dir (a submodule's .git file points straight at it). A dir that
// isn't a git dir is an error, as git rev-parse would fail there.
func (FileRepos) CommonDir(_ context.Context, _, admin string) (string, error) {
	common := admin
	pointer, err := ReadGitFile(filepath.Join(admin, "commondir"))
	switch {
	case err == nil:
		if pointer == "" {
			return "", errors.New("empty commondir")
		}
		common = gitfile.AbsoluteTarget(admin, pointer)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return "", err
	}
	if !isDir(filepath.Join(common, "objects")) || !isDir(filepath.Join(common, "refs")) {
		return "", errors.New("not a git directory: " + common)
	}
	return common, nil
}

// List reads common/worktrees/<id>/gitdir for every registration. Like
// git, an entry whose gitdir file can't be read is left out, and one whose
// .git file is gone is prunable unless it is locked.
func (FileRepos) List(ctx context.Context, repo string) ([]core.WorktreeEntry, error) {
	main := core.WorktreeEntry{Path: repo}
	common := CommonOfRepo(repo)
	if common == repo {
		main.Bare = true
	}
	list := []core.WorktreeEntry{main}
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return list, ctx.Err()
		}
		admin := filepath.Join(common, "worktrees", e.Name())
		if !isDir(admin) {
			continue
		}
		pointer, err := ReadGitFile(filepath.Join(admin, "gitdir"))
		if err != nil || pointer == "" {
			core.ReadProblem(ctx, filepath.Join(admin, "gitdir"), err)
			continue
		}
		pointer = gitfile.AbsoluteTarget(admin, pointer)
		path := strings.TrimSuffix(pointer, "/.git")
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		w := core.WorktreeEntry{Path: path, Admin: admin}
		_, lockErr := os.Lstat(filepath.Join(admin, "locked"))
		w.Locked = lockErr == nil
		_, statErr := os.Stat(pointer)
		w.Prunable = !w.Locked && statErr != nil
		if head, err := ReadGitFile(filepath.Join(admin, "HEAD")); err == nil {
			if ref, ok := strings.CutPrefix(head, "ref:"); ok {
				w.Branch = strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")
			} else {
				w.Detached = true
			}
		}
		list = append(list, w)
	}
	return list, nil
}

// CommonOfRepo is the common git dir of a repo discovery lists: its .git
// folder, or the repo itself when it is a git dir (bare, or a submodule's).
func CommonOfRepo(repo string) string {
	if fi, err := os.Lstat(filepath.Join(repo, ".git")); err == nil && fi.IsDir() {
		return filepath.Join(repo, ".git")
	}
	return repo
}

// ReadGitFile reads a small regular file of git's (HEAD, gitdir, commondir),
// trimmed. It never follows a symlink or opens a FIFO, and refuses a file
// larger than git ever writes there.
func ReadGitFile(path string) (string, error) { return gitfile.Read(path) }

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Found is one folder discovery found, before any verdict.
type Found struct {
	Path   string
	Kind   string // worktree, orphan_dir or stale_registration
	Owner  string // the owning repo's path ("" when unknown)
	Admin  string // the worktree's own git dir, when known
	Common string // the repository's common git dir, when known
	Branch string // stale registrations: the registered branch
	Head   string // stale registrations: the registered HEAD (git only)
	Escape bool   // registered outside every root
	// PointerErr is set when the folder's .git file couldn't be read or
	// followed: the folder is kept (never an orphan_dir).
	PointerErr string
}

// Discover finds every worktree, orphaned worktree folder and stale
// registration the normal scan would evaluate, in the same order, without
// judging any of them. With FileRepos it runs no program.
func Discover(ctx context.Context, o Options, r RepoReader) []Found {
	d := discoverWalk(ctx, o, r)
	d.list(ctx, r)
	keys := d.keys()
	out := make([]Found, 0, len(keys))
	for _, k := range keys {
		c := d.cands[k]
		out = append(out, Found{Path: c.path, Kind: c.kind, Owner: c.owner, Admin: c.admin, Common: c.common,
			Branch: c.branch, Head: c.head, Escape: c.escape, PointerErr: c.pointerErr})
	}
	return out
}

type discovery struct {
	roots []string
	repos map[string]bool
	cands map[string]*candidate
}

// discoverWalk is the reverse direction: walk the roots for .git files
// (worktrees, or orphans whose registration is gone) and .git folders
// (repos, used only for their worktree lists), plus the -worktrees rule.
func discoverWalk(ctx context.Context, o Options, r RepoReader) *discovery {
	maxDepth := o.MaxDepth
	if maxDepth == 0 {
		maxDepth = 3
	}
	d := &discovery{roots: ExpandRootsContext(ctx, o.Roots), repos: map[string]bool{}, cands: map[string]*candidate{}}
	for _, root := range d.roots {
		if ctx.Err() != nil {
			break
		}
		if o.Progress != nil {
			o.Progress("Looking for worktrees in " + root)
		}
		walkRoot(ctx, root, maxDepth, func(dir string, gitIsFile bool) {
			if !gitIsFile {
				d.repos[dir] = true
				return
			}
			c := &candidate{path: dir, kind: "worktree"}
			admin, missing, perr := resolveGitdir(dir)
			switch {
			case missing: // the pointer names a folder that is gone
				c.kind = "orphan_dir"
			case perr != nil: // unreadable or unsupported: kept, never an orphan
				c.pointerErr = perr.Error()
			default:
				c.admin = admin
				if common, err := r.CommonDir(ctx, dir, c.admin); err == nil {
					c.common = common
					c.owner = ownerFromCommon(common)
					d.repos[c.owner] = true
				}
			}
			d.cands[dir] = c
		})
	}

	// A "<name>-worktrees" root implies its sibling repo "<name>", so stale
	// registrations are found even after every worktree folder is gone.
	for _, root := range d.roots {
		if strings.HasSuffix(root, "-worktrees") {
			sib := strings.TrimSuffix(root, "-worktrees")
			if fi, err := os.Lstat(filepath.Join(sib, ".git")); err == nil && fi.IsDir() {
				d.repos[sib] = true
			}
		}
	}
	return d
}

func (d *discovery) repoList() []string {
	out := make([]string, 0, len(d.repos))
	for r := range d.repos {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// list is the forward direction: every repo's own registry. The main
// working tree is never a candidate; a registration whose folder is gone
// is stale, keyed by owner and path so two repos' entries never collapse.
func (d *discovery) list(ctx context.Context, r RepoReader) {
	for _, repo := range d.repoList() {
		if ctx.Err() != nil {
			return
		}
		entries, err := r.List(ctx, repo)
		if err != nil {
			// A registry busboy can't read leaves its worktrees unchecked:
			// the scan is partial. Without git there is nothing to
			// read it with; the scan already says so, and offers none of
			// them.
			if !core.MissingTool(err) {
				core.ReadProblem(ctx, repo+" (worktree registry)", err)
			}
			continue
		}
		for i, e := range entries {
			if i == 0 || e.Bare { // main working tree: never a candidate
				continue
			}
			p := core.Canonical(e.Path)
			_, statErr := os.Stat(p)
			if e.Prunable || statErr != nil {
				d.cands["stale\x00"+repo+"\x00"+p] = &candidate{path: p, owner: repo, kind: "stale_registration", head: e.Head, branch: e.Branch,
					admin: e.Admin, common: CommonOfRepo(repo)}
				continue
			}
			c, ok := d.cands[p]
			if !ok {
				c = &candidate{path: p, kind: "worktree", owner: repo, escape: !core.WithinAny(p, d.roots), common: CommonOfRepo(repo)}
				switch admin, missing, err := resolveGitdir(p); {
				case err != nil:
					c.pointerErr = err.Error()
				case missing:
					// Registered and on disk, but its git dir is gone:
					// not a worktree git can check, so it is kept.
					c.pointerErr = "gitdir names a folder that does not exist: " + admin
				default:
					c.admin = admin
				}
				d.cands[p] = c
			}
			if c.owner == "" {
				c.owner, c.common = repo, CommonOfRepo(repo)
			}
		}
	}
}

func (d *discovery) keys() []string {
	keys := make([]string, 0, len(d.cands))
	for k := range d.cands {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
