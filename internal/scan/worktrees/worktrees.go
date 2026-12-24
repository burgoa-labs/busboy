// Package worktrees discovers git worktrees in both directions (forward from
// repos, reverse from the filesystem), reconciles them, and computes a
// deny-by-default verdict for each from read-only git, gh and process probes.
package worktrees

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/gitfile"
)

var (
	RuleLinked = core.Rule{ID: "worktree.linked", Class: core.S2, ProofSets: [][]string{
		{core.ReachableFromRemote, core.CleanTree},
		{core.MergedPRContainsHead, core.CleanTree},
	}}
	RuleStale  = core.Rule{ID: "worktree.stale_registration", Class: core.S2, ProofSets: [][]string{{core.ReachableFromRemote}}}
	RuleOrphan = core.Rule{ID: "worktree.orphan_dir", Class: core.S3, ProofSets: [][]string{{}}}
)

// DefaultRoots are walked when no roots are configured.
var DefaultRoots = []string{"~/.codex/worktrees", "~/code/*-worktrees", "/tmp", "/private/tmp"}

// SizeBudget is how long one worktree folder may be measured, and Workers
// how many are checked at once. The report scan uses the same numbers so
// both measure the same sizes.
const (
	SizeBudget = 30 * time.Second
	Workers    = 4
)

// StaleAfter is how old FETCH_HEAD may be before STALE_REMOTE_REFS warns.
var StaleAfter = 14 * 24 * time.Hour

// Options configures a scan.
type Options struct {
	Roots    []string // raw roots; ~ and globs are expanded
	Runner   core.Runner
	GH       core.GH
	Procs    []core.Proc
	ProcErr  error
	Fetch    bool
	Now      time.Time
	MaxDepth int
	Progress func(status string) // optional live status
	// SelfCwd is the canonical folder busboy was started from. A folder
	// that contains it gets SELF_CWD (Keep) instead of counting busboy, its
	// shell and lsof as "running processes".
	SelfCwd string
	// RecentDays keeps anything created or changed within this many days
	// (0 means DefaultRecentDays, negative turns the check off).
	RecentDays int
	// FetchFailed, when set, hears about each repo whose --fetch failed: the
	// scan is then partial.
	FetchFailed func(repo string, err error)
}

// DefaultRecentDays: a worktree touched this recently is somebody's
// current work (an agent may have just created it), so it is never offered.
var DefaultRecentDays = 7

func (o Options) recentDays() int {
	if o.RecentDays == 0 {
		return DefaultRecentDays
	}
	return o.RecentDays
}

// RecentReason returns a RECENT_ACTIVITY block when newest (unix seconds) is
// within the recent window, judged against the wall clock and o.Now (the
// later of the two, so a test clock in the past can't make new files look
// old). ok=false when the check is off or the folder is old.
func RecentReason(o Options, newest int64) (core.Reason, bool) {
	days := o.recentDays()
	if days <= 0 || newest <= 0 {
		return core.Reason{}, false
	}
	t := time.Unix(newest, 0)
	now := time.Now()
	if o.Now.After(now) {
		now = o.Now
	}
	if now.Sub(t) >= time.Duration(days)*24*time.Hour {
		return core.Reason{}, false
	}
	return core.NewReason(core.RecentActivity, core.Block, map[string]string{"days": strconv.Itoa(days), "when": t.Local().Format("Jan 2 15:04")}, t.Format(time.RFC3339)), true
}

// SelfReason returns a SELF_CWD block when busboy runs from inside path.
func SelfReason(o Options, path string) (core.Reason, bool) {
	if o.SelfCwd == "" || !core.Within(o.SelfCwd, path) {
		return core.Reason{}, false
	}
	return core.NewReason(core.SelfCwd, core.Block, nil, o.SelfCwd), true
}

// LiveReason describes the processes working inside a folder, by name.
func LiveReason(live []core.Proc) core.Reason {
	var ev []string
	for _, p := range live {
		ev = append(ev, strconv.Itoa(p.PID)+" "+p.Cmd)
	}
	return core.NewReason(core.LiveSession, core.Block, map[string]string{"count": strconv.Itoa(len(live))}, ev...)
}

// ExpandRoots expands ~ and globs, canonicalizes, drops missing, dedupes.
func ExpandRoots(raw []string) []string {
	return ExpandRootsContext(context.Background(), raw)
}

// ExpandRootsContext stops expanding roots when ctx is done.
func ExpandRootsContext(ctx context.Context, raw []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		if ctx.Err() != nil {
			break
		}
		r = core.ExpandSystem(core.ExpandPattern(strings.TrimSpace(r)))
		if r == "" {
			continue
		}
		matches := []string{r}
		if strings.ContainsAny(r, "*?[") {
			matches, _ = filepath.Glob(r)
			// Glob skips a parent it cannot list; that is a read problem.
			if d := staticParent(r); d != "" {
				if f, err := os.Open(d); err != nil {
					core.ReadProblem(ctx, d, err)
				} else {
					f.Close()
				}
			}
		}
		for _, m := range matches {
			if ctx.Err() != nil {
				break
			}
			if fi, err := os.Stat(m); err != nil || !fi.IsDir() {
				core.ReadProblem(ctx, m, err)
				continue
			}
			c := core.Canonical(m)
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// staticParent is the folder above a glob's first wildcard segment.
func staticParent(pattern string) string {
	d := filepath.Dir(pattern)
	for strings.ContainsAny(d, "*?[") {
		next := filepath.Dir(d)
		if next == d {
			return ""
		}
		d = next
	}
	return d
}

// ID derives a stable item id from a canonical path.
func ID(prefix, path string) string {
	h := sha1.Sum([]byte(path))
	return prefix + hex.EncodeToString(h[:3])
}

// StaleID identifies one owner's registration at a path. NUL cannot occur
// in either filesystem path, so the boundary is unambiguous.
func StaleID(owner, path string) string {
	h := sha256.Sum256([]byte(owner + "\x00" + path))
	return "st_" + hex.EncodeToString(h[:])
}

type candidate struct {
	path, owner, admin, common, branch, head string
	kind                                     string
	escape                                   bool
	// pointerErr: the .git file couldn't be read or followed (unreadable,
	// not a regular file, oversized, no gitdir line, a target that can't
	// be checked). The folder is kept: only a pointer that was read and
	// names a folder that does not exist makes an orphan_dir.
	pointerErr string
}

// Scan discovers and evaluates every worktree under the roots.
func Scan(ctx context.Context, o Options) ([]core.Item, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.MaxDepth == 0 {
		o.MaxDepth = 3
	}
	g := core.Git{R: o.Runner}
	r := gitRepos{g}
	d := discoverWalk(ctx, o, r)

	// --fetch is opt-in and only updates remote-tracking refs (never prunes).
	if o.Fetch {
		for _, repo := range d.repoList() {
			if _, err := o.Runner.Run(ctx, repo, "git", "fetch", "--all", "--no-prune", "--quiet"); err != nil && o.FetchFailed != nil {
				o.FetchFailed(repo, err)
			}
		}
	}
	d.list(ctx, r)
	cands := d.cands

	keys := d.keys()
	items := make([]core.Item, len(keys))
	var wg sync.WaitGroup
	sem := make(chan struct{}, Workers)
	for i, k := range keys {
		wg.Add(1)
		go func(i int, c *candidate) {
			defer wg.Done()
			defer core.RecordPanic()
			sem <- struct{}{}
			defer func() { <-sem }()
			if o.Progress != nil {
				o.Progress("Checking git safety of " + c.path)
			}
			items[i] = evaluate(ctx, o, g, c)
		}(i, cands[k])
	}
	wg.Wait()
	if ctx.Err() != nil {
		return items, ctx.Err()
	}
	return items, nil
}

// EvaluatePath evaluates a directory that has a .git entry at its top level.
// Config-driven categories call this so engine proofs always apply. ok is
// false only when dir has no .git entry at all; a .git that can't be looked
// up or read gives a kept item.
func EvaluatePath(ctx context.Context, o Options, dir string) (core.Item, bool) {
	dir = core.Canonical(dir)
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if errors.Is(err, fs.ErrNotExist) {
		return core.Item{}, false
	}
	g := core.Git{R: o.Runner}
	if err != nil {
		// A .git entry that can't be looked up is never "no git": the
		// folder is kept with a failed check, and no git runs against it.
		return evaluate(ctx, o, g, &candidate{path: dir, kind: "worktree", pointerErr: err.Error()}), true
	}
	if fi.IsDir() && !AgentToolRepo(dir) {
		it := core.Item{ID: ID("wt_", dir), Rule: RuleLinked.ID, Kind: "main_worktree", SafetyClass: core.S0, Path: dir, OwnerRepo: dir, UniqueCommits: []string{}}
		it.Reasons = []core.Reason{core.NewReason(core.MainWorktree, core.Block, nil)}
		it.Verdict = core.Keep
		return it, true
	}
	if fi.IsDir() {
		// A clone inside an agent tool's folder: check it like a worktree.
		c := &candidate{path: dir, kind: "worktree", owner: dir, admin: filepath.Join(dir, ".git")}
		it := evaluate(ctx, o, g, c)
		it.Reasons = append(it.Reasons, core.NewReason(core.AgentStateHint, core.Info, nil, "git clone kept by an agent tool, not a project checkout"))
		return it, true
	}
	c := &candidate{path: dir, kind: "worktree"}
	admin, missing, perr := resolveGitdir(dir)
	switch {
	case missing:
		c.kind = "orphan_dir"
	case perr != nil:
		c.pointerErr = perr.Error()
	default:
		c.admin = admin
		if common, err := g.Out(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
			c.owner = ownerFromCommon(core.Canonical(common))
		}
	}
	return evaluate(ctx, o, g, c), true
}

func walkRoot(ctx context.Context, root string, maxDepth int, visit func(dir string, gitIsFile bool)) {
	base := strings.Count(root, string(filepath.Separator))
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			core.ReadProblem(ctx, p, err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (name == ".git" || name == "node_modules") {
			return filepath.SkipDir
		}
		depth := strings.Count(p, string(filepath.Separator)) - base
		// A .git folder is a repo. Any other .git entry (a file, a symlink,
		// a FIFO) or one that can't be looked up is a worktree candidate:
		// the pointer parser decides, and anything it can't confirm keeps
		// the folder instead of letting it drop out of consideration.
		fi, err := os.Lstat(filepath.Join(p, ".git"))
		switch {
		case err == nil && fi.IsDir():
			visit(p, false)
		case err == nil || !errors.Is(err, fs.ErrNotExist):
			visit(p, true)
			return filepath.SkipDir
		}
		if depth >= maxDepth {
			return filepath.SkipDir
		}
		return nil
	})
}

// resolveGitdir follows dir/.git to the worktree's git dir with the one
// strict parser every path shares (gitfile.Resolve). missing is true only
// for a well-formed pointer whose target is confirmed absent; anything else
// that stops it is err, and the caller keeps the folder.
func resolveGitdir(dir string) (admin string, missing bool, err error) {
	return gitfile.Resolve(dir)
}

func ownerFromCommon(common string) string {
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

func evaluate(ctx context.Context, o Options, g core.Git, c *candidate) core.Item {
	it := core.Item{ID: ID("wt_", c.path), Kind: c.kind, SafetyClass: core.S2, Path: c.path, OwnerRepo: c.owner, Branch: c.branch, UniqueCommits: []string{}}
	add := func(r core.Reason) { it.Reasons = append(it.Reasons, r) }
	probe := func(what string, err error) {
		add(core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": what}, err.Error()))
	}

	switch c.kind {
	case "stale_registration":
		it.ID = StaleID(c.owner, c.path)
		it.Rule = RuleStale.ID
		if c.head == "" {
			probe("HEAD", errors.New("registration has no HEAD"))
		} else if uniq, err := g.UniqueCommits(ctx, c.owner, c.head); err != nil {
			probe("rev-list", err)
		} else if len(uniq) > 0 {
			it.UniqueCommits = uniq
			add(core.NewReason(core.UniqueCommits, core.Block, map[string]string{"count": strconv.Itoa(len(uniq))}, "git rev-list "+c.head+" --not --remotes -> "+strings.Join(short(uniq), " ")))
		} else {
			add(core.NewReason(core.ReachableFromRemote, core.Proof, nil))
		}
		it.Fingerprint.Head = c.head
		it.SizeComplete = true
		it.Verdict = core.Decide(RuleStale, it.Reasons)
		return it
	case "orphan_dir":
		it.Rule = RuleOrphan.ID
		it.SafetyClass = core.S3
		add(core.NewReason(core.OrphanDir, core.Warn, nil))
	default:
		it.Rule = RuleLinked.ID
	}

	// Live processes (cwd inside), lock, size.
	if o.ProcErr != nil {
		probe("processes", o.ProcErr)
	} else if live := core.ProcsUnder(o.Procs, c.path); len(live) > 0 {
		for _, p := range live {
			it.Fingerprint.LiveProcs = append(it.Fingerprint.LiveProcs, p.PID)
		}
		add(LiveReason(live))
	}
	if r, ok := SelfReason(o, c.path); ok {
		add(r)
	}
	if c.escape {
		add(core.NewReason(core.PathEscape, core.Block, nil, c.path))
	}
	sctx, cancel := context.WithTimeout(ctx, SizeBudget)
	si := core.Measure(sctx, c.path)
	cancel()
	it.SizeBytes, it.SizeComplete, it.NewestMTime = si.Bytes, si.Complete, si.NewestMTime
	it.Fingerprint.SizeBytes = si.Bytes
	if fi, err := os.Stat(c.path); err == nil {
		it.Fingerprint.DirMTimeNs = fi.ModTime().UnixNano()
		it.Fingerprint.Dev, it.Fingerprint.Ino = core.StatID(fi)
	}
	if agentHint(c.path) {
		add(core.NewReason(core.AgentStateHint, core.Info, nil, "~/.codex/.codex-global-state.json"))
	}
	// Recent creation or use: the newest file, plus git's own bookkeeping
	// (a commit, checkout or index refresh touches these even when no
	// tracked file changed).
	newest := si.NewestMTime
	for _, f := range []string{filepath.Join(c.path, ".git"), filepath.Join(c.admin, "HEAD"), filepath.Join(c.admin, "index"), filepath.Join(c.admin, "logs", "HEAD")} {
		if c.admin == "" && !strings.HasPrefix(f, c.path) {
			continue
		}
		if fi, err := os.Lstat(f); err == nil && fi.ModTime().Unix() > newest {
			newest = fi.ModTime().Unix()
		}
	}
	if r, ok := RecentReason(o, newest); ok {
		add(r)
	} else if !si.Complete && o.recentDays() > 0 {
		probe("folder age", errors.New("size walk did not finish"))
	}
	// A repo nested inside (not a submodule's .git file at the top) is
	// somebody else's history that removing this folder would take with it.
	if si.HasNestedGit {
		add(core.NewReason(core.ContainsGit, core.Block, nil))
	}

	if c.kind == "orphan_dir" {
		it.Verdict = core.Decide(RuleOrphan, it.Reasons)
		return it
	}
	if c.pointerErr != "" {
		// Not proven orphaned and not readable as a worktree: kept, and
		// no git check runs against a git dir it couldn't confirm.
		probe(".git file", errors.New(c.pointerErr))
		it.Verdict = core.Decide(RuleLinked, it.Reasons)
		return it
	}
	if c.owner == "" {
		add(core.NewReason(core.OwnerRepoMissing, core.Warn, nil))
	}
	if c.admin != "" {
		if _, err := os.Stat(filepath.Join(c.admin, "locked")); err == nil {
			it.Fingerprint.Locked = true
			add(core.NewReason(core.Locked, core.Block, nil, filepath.Join(c.admin, "locked")))
		}
	}

	head, err := g.Out(ctx, c.path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		probe("HEAD", err)
		it.Verdict = core.Decide(RuleLinked, it.Reasons)
		return it
	}
	it.Fingerprint.Head = head
	if b, err := g.Out(ctx, c.path, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		it.Branch = b
	}

	uniq, err := g.UniqueCommits(ctx, c.path, head)
	if err != nil {
		probe("rev-list", err)
	}

	// Working tree state.
	if st, err := g.Raw(ctx, c.path, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching"); err != nil {
		probe("status", err)
	} else {
		dirty, untracked, notable := parseStatus(st)
		it.Fingerprint.StatusHash = hashStr(st)
		if len(dirty) > 0 {
			add(core.NewReason(core.DirtyTracked, core.Block, map[string]string{"count": strconv.Itoa(len(dirty))}, first(dirty, 5)...))
		}
		if len(untracked) > 0 {
			add(core.NewReason(core.UntrackedFiles, core.Block, map[string]string{"count": strconv.Itoa(len(untracked))}, first(untracked, 5)...))
		}
		real, links := splitNotable(c.path, notable)
		if len(real) > 0 {
			// .env and databases are never in git: removing the folder loses them.
			add(core.NewReason(core.NotableIgnoredFiles, core.Block, map[string]string{"count": strconv.Itoa(len(real))}, first(real, 5)...))
		}
		if len(links) > 0 {
			add(core.NewReason(core.SymlinkedIgnored, core.Info, map[string]string{"count": strconv.Itoa(len(links))}, first(links, 5)...))
		}
		if len(dirty) == 0 && len(untracked) == 0 {
			add(core.NewReason(core.CleanTree, core.Proof, nil))
		}
	}

	// Stashes are repo-wide; match by branch name in the message or base commit.
	if out, err := g.Out(ctx, c.path, "stash", "list", "--format=%gs%x1f%P"); err != nil {
		probe("stash", err)
	} else if strings.TrimSpace(out) != "" {
		it.Fingerprint.StashRefs = hashStr(out)
		var hits []string
		for _, line := range strings.Split(out, "\n") {
			parts := strings.SplitN(line, "\x1f", 2)
			subj := strings.ToLower(parts[0])
			base := ""
			if len(parts) == 2 {
				base = strings.Fields(parts[1] + " ")[0]
			}
			if (it.Branch != "" && strings.Contains(subj, "on "+strings.ToLower(it.Branch)+":")) || base == head {
				hits = append(hits, parts[0])
			}
		}
		if len(hits) > 0 {
			add(core.NewReason(core.StashMatch, core.Warn, map[string]string{"count": strconv.Itoa(len(hits))}, hits...))
		}
	}

	// GitHub PR state (always asked: an open PR keeps even fully pushed work).
	lk, err := lookupPRs(ctx, o.GH, g, c.path, it.Branch, head)
	for _, what := range lk.unchecked {
		add(core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": what}))
	}
	var pr *core.PR
	if err == nil {
		var unsure bool
		pr, unsure = pickPR(ctx, g, c.path, head, lk.prs)
		if unsure && it.Branch == "" {
			// With a detached HEAD every ancestry check must finish.
			add(core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "whether a merged PR contains this commit"}))
		}
	}
	covered := false
	if err != nil {
		probe("gh", err)
	} else if pr == nil {
		if len(uniq) > 0 {
			add(core.NewReason(core.NoPRProof, core.Block, nil))
		}
	} else {
		num := strconv.Itoa(pr.Number)
		switch pr.State {
		case "OPEN":
			add(openPRReason(*pr, lk.hosts, it.Branch == ""))
		case "MERGED":
			ok, aerr := g.IsAncestor(ctx, c.path, head, pr.HeadRefOID)
			switch {
			case aerr != nil:
				probe("merge-base", aerr)
			case ok:
				covered = true
				add(core.NewReason(core.MergedPRContainsHead, core.Proof, map[string]string{"pr": num}, pr.URL))
			default:
				add(core.NewReason(core.CommitsAfterMerge, core.Block, map[string]string{"pr": num}, pr.URL))
			}
		default:
			add(core.NewReason(core.PRClosedUnmerged, core.Warn, map[string]string{"pr": num}, pr.URL))
		}
	}
	if len(uniq) > 0 && !covered {
		// A branch that was never pushed and has its own commits: say so
		// plainly (UNIQUE_COMMITS already keeps it).
		if it.Branch != "" {
			if _, uerr := g.Out(ctx, c.path, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); uerr != nil {
				add(core.NewReason(core.NoUpstream, core.Block, map[string]string{"branch": it.Branch}))
			}
		}
		it.UniqueCommits = uniq
		add(core.NewReason(core.UniqueCommits, core.Block, map[string]string{"count": strconv.Itoa(len(uniq))}, "git rev-list HEAD --not --remotes -> "+strings.Join(short(uniq), " ")))
	} else if err == nil && len(uniq) == 0 {
		add(core.NewReason(core.ReachableFromRemote, core.Proof, nil))
	}

	if c.owner != "" {
		if fi, err := os.Stat(filepath.Join(c.owner, ".git", "FETCH_HEAD")); err == nil && o.Now.Sub(fi.ModTime()) > StaleAfter {
			add(core.NewReason(core.StaleRemoteRefs, core.Warn, map[string]string{"days": strconv.Itoa(int(o.Now.Sub(fi.ModTime()).Hours() / 24))}))
		}
	}
	it.Verdict = core.Decide(RuleLinked, it.Reasons)
	return it
}

// pickPR prefers an open PR, then a merged PR that contains HEAD, then any
// merged, then the first. unsure: an ancestry check it made failed.
func pickPR(ctx context.Context, g core.Git, dir, head string, prs []core.PR) (pr *core.PR, unsure bool) {
	if len(prs) == 0 {
		return nil, false
	}
	for i := range prs {
		if prs[i].State == "OPEN" {
			return &prs[i], false
		}
	}
	var merged *core.PR
	for i := range prs {
		if prs[i].State == "MERGED" {
			if merged == nil {
				merged = &prs[i]
			}
			ok, err := g.IsAncestor(ctx, dir, head, prs[i].HeadRefOID)
			if err == nil && ok {
				return &prs[i], unsure
			}
			unsure = unsure || err != nil
		}
	}
	if merged != nil {
		return merged, unsure
	}
	return &prs[0], unsure
}

// splitNotable separates notable ignored files that really live in dir from
// symlinks to files outside it (a worktree's .env.local linked to the main
// checkout's): removing a symlink only removes the link. A symlink that
// points inside dir, or can't be read, counts as real.
func splitNotable(dir string, notable []string) (real, links []string) {
	for _, rel := range notable {
		p := filepath.Join(dir, strings.TrimSuffix(rel, "/"))
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			real = append(real, rel)
			continue
		}
		target, err := filepath.EvalSymlinks(p)
		if err != nil || core.Within(core.Canonical(target), core.Canonical(dir)) {
			real = append(real, rel)
			continue
		}
		links = append(links, rel+" -> "+target)
	}
	return real, links
}

var notablePatterns = []string{".env", ".env.*", "*.db", "*.sqlite", "*.sqlite3", "*.pem", "*.key"}

func parseStatus(out string) (dirty, untracked, notable []string) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if f == "" {
			continue
		}
		switch f[0] {
		case '1', 'u':
			dirty = append(dirty, lastField(f))
		case '2':
			dirty = append(dirty, lastField(f))
			i++ // rename entries carry the original path in the next field
		case '?':
			untracked = append(untracked, strings.TrimPrefix(f, "? "))
		case '!':
			p := strings.TrimSuffix(strings.TrimPrefix(f, "! "), "/")
			base := filepath.Base(p)
			for _, pat := range notablePatterns {
				if ok, _ := filepath.Match(pat, base); ok {
					notable = append(notable, p)
					break
				}
			}
		}
	}
	return
}

func lastField(f string) string {
	parts := strings.Fields(f)
	return parts[len(parts)-1]
}

func agentHint(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(home, ".codex", ".codex-global-state.json"))
	return err == nil && strings.Contains(string(b), path)
}

func hashStr(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:8])
}

func short(shas []string) []string {
	out := make([]string, 0, len(shas))
	for _, s := range shas {
		if len(s) > 8 {
			s = s[:8]
		}
		out = append(out, s)
	}
	return out
}

func first(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
