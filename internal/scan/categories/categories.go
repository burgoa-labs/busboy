// Package categories turns data-driven config categories into scan items.
// A category can only make an item more conservative: every item also gets
// the engine's checks (git state, live processes, path safety), and the final
// verdict is the most conservative of the category verdict and the engine's.
package categories

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/docker"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// Options configures a category scan.
type Options struct {
	Config *config.Config
	Lang   string
	WT     worktrees.Options // runner, gh, procs reused for engine checks
	Now    time.Time
	// Progress, when set, gets live status for a spinner.
	Progress func(status string)
}

// RuleFor builds the decision rule for a category.
func RuleFor(c config.Category) core.Rule {
	r := core.Rule{ID: "category." + c.ID, Class: c.SafetyClass}
	switch c.Verdict {
	case core.Removable:
		r.ProofSets = [][]string{{core.RegenerableByRule}}
	case core.Review:
		r.ProofSets = [][]string{{}}
	case core.ReportOnly:
		r.ReportOnly = true
		r.ProofSets = [][]string{{}}
	}
	return r
}

type hit struct {
	path string
	cat  config.Category
}

// Enumerate lists the paths a category matches before age/size/engine checks.
func Enumerate(c config.Category) []string {
	return EnumerateContext(context.Background(), c)
}

// EnumerateContext is Enumerate with cancellation during directory discovery.
func EnumerateContext(ctx context.Context, c config.Category) []string {
	out, _ := enumerate(ctx, c)
	return out
}

// fileOwner is the owner uid of fi; tests swap it.
var fileOwner = func(fi os.FileInfo) (uint32, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Uid, true
	}
	return 0, false
}

// ownedByOther reports whether p, outside the home folder (a shared folder
// such as /private/tmp), belongs to another user. Those entries are never
// listed, only counted.
func ownedByOther(p string, fi os.FileInfo) bool {
	home, _ := os.UserHomeDir()
	if home != "" && (core.Within(p, home) || core.Within(core.Canonical(p), core.Canonical(home))) {
		return false
	}
	uid, ok := fileOwner(fi)
	return ok && int(uid) != os.Getuid()
}

// enumerate lists the paths a category matches, and how many matching
// entries in shared folders belong to other users (skipped).
func enumerate(ctx context.Context, c config.Category) (out []string, others int) {
	m := c.Match
	add := func(p string) {
		if ctx.Err() != nil {
			return
		}
		fi, err := os.Lstat(p)
		if err != nil {
			if othersPrivate(p, err) {
				others++
				return
			}
			core.ReadProblem(ctx, p, err)
			return
		}
		if ownedByOther(p, fi) {
			others++
			return
		}
		isDir := fi.IsDir()
		if (m.Type == "dir" && !isDir && fi.Mode()&os.ModeSymlink == 0) || (m.Type == "file" && isDir) {
			return
		}
		for _, ex := range m.Exclude {
			if MatchPath(core.ExpandSystem(core.ExpandPattern(ex)), p) {
				return
			}
		}
		// Config, auth and credential files are never listed, whatever a rule says.
		if core.Sensitive(p) {
			return
		}
		out = append(out, filepath.Clean(p))
	}
	for _, pat := range m.Paths {
		if ctx.Err() != nil {
			break
		}
		for _, p := range expand(ctx, core.ExpandSystem(core.ExpandPattern(pat))) {
			add(p)
		}
	}
	if len(m.Names) > 0 {
		for _, root := range worktrees.ExpandRootsContext(ctx, m.Roots) {
			base := strings.Count(root, "/")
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
				if p == root {
					return nil
				}
				name := d.Name()
				for _, n := range m.Names {
					if !strings.Contains(n, "/") && name == n {
						add(p)
						if d.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
				}
				if !d.IsDir() {
					return nil
				}
				for _, n := range m.Names {
					if i := strings.Index(n, "/"); i > 0 && name == n[:i] {
						add(filepath.Join(p, n[i+1:]))
					}
				}
				if name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				if strings.Count(p, "/")-base >= m.MaxDepth {
					return filepath.SkipDir
				}
				return nil
			})
		}
	}
	sort.Strings(out)
	return out, others
}

// Scan evaluates every configured category.
func Scan(ctx context.Context, o Options) []core.Item {
	items, _ := ScanNotes(ctx, o)
	return items
}

// overlaps reports whether p is, is inside, or holds any of paths.
func overlaps(p string, paths []string) bool {
	for _, q := range paths {
		if core.Within(p, q) || core.Within(q, p) {
			return true
		}
	}
	return false
}

// ScanNotes is Scan plus notes for the report: entries in shared temp
// folders that belong to other users are skipped and counted.
func ScanNotes(ctx context.Context, o Options) ([]core.Item, []string) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Progress != nil { // evaluations run concurrently; serialize progress calls
		var pm sync.Mutex
		p := o.Progress
		o.Progress = func(s string) { pm.Lock(); p(s); pm.Unlock() }
	}
	var items []core.Item
	// Evaluate each matched path concurrently (bounded), keeping the original
	// category order so the report is stable.
	type job struct {
		c config.Category
		p string
	}
	var jobs []job
	others := 0
	// A fallback category takes only what no other category covers:
	// the others' matches are listed first.
	var covered []string
	type found struct {
		c     config.Category
		paths []string
	}
	var all []found
	for _, c := range o.Config.Active() {
		paths, n := enumerate(ctx, c)
		others += n
		all = append(all, found{c, paths})
		if !c.Match.Fallback {
			covered = append(covered, paths...)
		}
	}
	for _, f := range all {
		for _, p := range f.paths {
			if f.c.Match.Fallback && overlaps(p, covered) {
				continue
			}
			jobs = append(jobs, job{f.c, p})
		}
	}
	type result struct {
		it core.Item
		ok bool
	}
	res := make([]result, len(jobs))
	sem := make(chan struct{}, EvalWorkers)
	var wg sync.WaitGroup
	for i, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, j job) {
			defer wg.Done()
			defer core.RecordPanic()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			if o.Progress != nil {
				o.Progress("Sizing " + j.p)
			}
			it, ok := Evaluate(ctx, o, j.c, j.p)
			res[i] = result{it, ok}
		}(i, j)
	}
	wg.Wait()
	for _, r := range res {
		if r.ok {
			items = append(items, r.it)
		}
	}
	var notes []string
	if others > 0 {
		word := "entries"
		if others == 1 {
			word = "entry"
		}
		notes = append(notes, strconv.Itoa(others)+" temp "+word+" owned by other users skipped")
	}
	return items, notes
}

// EvalWorkers bounds concurrent category evaluations, and SizeBudget is how
// long one match may be measured. The report scan uses the same numbers.
const (
	EvalWorkers = 6
	SizeBudget  = 20 * time.Second
)

func protected(path string, roots []string) bool {
	home, _ := os.UserHomeDir()
	home = core.Canonical(home)
	if path == "/" || path == home || core.Within(home, path) {
		return true
	}
	for _, p := range []string{"Library", "Documents", "Downloads", "Desktop", ".ssh", ".gnupg", "code"} {
		if path == filepath.Join(home, p) {
			return true
		}
	}
	for _, r := range roots {
		if path == r {
			return true
		}
	}
	return false
}

// TooNewOrSmall reports whether a measured path fails the category's
// min_age_days or min_size_bytes filter, so it is not a match. An age or
// size the walk couldn't finish never fails it.
func TooNewOrSmall(m config.Match, si core.SizeInfo, now time.Time) bool {
	if m.MinAgeDays > 0 && si.Complete && now.Sub(time.Unix(si.NewestMTime, 0)) < time.Duration(m.MinAgeDays)*24*time.Hour {
		return true
	}
	return m.MinSizeBytes > 0 && si.Complete && si.Bytes < m.MinSizeBytes
}

// FindRepo returns the nearest folder above dir with a .git entry, or "".
// A .git that can't be looked up counts as one: the ignore check then runs
// there and fails (a kept item), never against a repo further up.
func FindRepo(dir string) string { return findRepo(dir) }

func findRepo(dir string) string {
	for d := filepath.Dir(dir); d != "/" && d != "."; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return d
		}
	}
	return ""
}

// Evaluate checks one matched path. ok=false means the path is not a match
// after age/size/gitignore filters.
func Evaluate(ctx context.Context, o Options, c config.Category, raw string) (core.Item, bool) {
	m := c.Match
	rule := RuleFor(c)
	it := core.Item{
		Rule: rule.ID, Kind: "category", Category: c.ID, Label: c.Label(o.Lang),
		SafetyClass: c.SafetyClass, UniqueCommits: []string{}, Group: c.Group,
	}
	add := func(r core.Reason) { it.Reasons = append(it.Reasons, r) }
	probe := func(what string, err error) {
		add(core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": what}, err.Error()))
	}

	if core.Sensitive(raw) {
		return it, false
	}
	fi, err := os.Lstat(raw)
	if err != nil {
		return it, false
	}
	path := core.Canonical(raw)
	it.Path = path
	it.ID = worktrees.ID("ct_", path)
	roots := worktrees.ExpandRoots(m.Roots)
	if fi.Mode()&os.ModeSymlink != 0 {
		add(core.NewReason(core.PathEscape, core.Block, nil, raw+" -> "+path))
	} else if protected(path, roots) {
		add(core.NewReason(core.PathEscape, core.Block, nil, path))
	}

	// Size and age (age = newest mtime anywhere inside).
	var si core.SizeInfo
	if fi.Mode()&os.ModeSymlink == 0 {
		sctx, cancel := context.WithTimeout(ctx, SizeBudget)
		si = core.Measure(sctx, raw)
		cancel()
	} else {
		si = core.SizeInfo{Complete: true, NewestMTime: fi.ModTime().Unix()}
	}
	it.SizeBytes, it.SizeComplete, it.NewestMTime = si.Bytes, si.Complete, si.NewestMTime
	it.Fingerprint.SizeBytes = si.Bytes
	it.Fingerprint.DirMTimeNs = fi.ModTime().UnixNano()
	it.Fingerprint.Dev, it.Fingerprint.Ino = core.StatID(fi)
	if TooNewOrSmall(m, si, o.Now) {
		return it, false
	}
	// A fallback size rule counts only what it measured: a walk that
	// stopped early must already have reached min_size.
	if m.Fallback && m.MinSizeBytes > 0 && si.Bytes < m.MinSizeBytes {
		return it, false
	}
	if m.MinAgeDays > 0 && !si.Complete { // could not prove age: keep it visible but never removable
		add(core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "age"}))
	}
	if si.Errors > 0 {
		probe("size", errors.New(strconv.Itoa(si.Errors)+" unreadable entries"))
	}
	if !si.Complete && m.MinAgeDays == 0 {
		probe("size", errors.New("size walk timed out"))
	}

	// Git: a .git at the top runs the full worktree/repo engine.
	var engine *core.Item
	if fi.IsDir() {
		if eng, ok := worktrees.EvaluatePath(ctx, o.WT, path); ok {
			engine = &eng
		} else if si.HasNestedGit {
			add(core.NewReason(core.ContainsGit, core.Block, nil))
		}
	}
	if engine == nil {
		if repo := findRepo(path); repo != "" {
			res, err := o.WT.Runner.Run(ctx, repo, "git", "check-ignore", "-q", "--", path)
			var ee *core.ErrExit
			switch {
			case err == nil:
				// ignored by git: generated output, fine
				_ = res
			case errors.As(err, &ee) && ee.Res.ExitCode == 1:
				if m.RequireGitignored {
					return it, false
				}
				add(core.NewReason(core.NotGitignored, core.Block, nil, repo))
			default:
				probe("check-ignore", err)
			}
		} else if m.RequireGitignored {
			return it, false
		}
	}

	if r, ok := worktrees.SelfReason(o.WT, path); ok {
		it.Reasons = append(it.Reasons, r)
	}
	// Live processes: cwd inside, or a named app that uses this data.
	if o.WT.ProcErr != nil {
		probe("processes", o.WT.ProcErr)
	} else {
		// Two reasons, one block: processes working inside the path
		// (LIVE_SESSION) and processes whose name is in block_if_running,
		// wherever they run (APP_RUNNING). Both keep the item.
		var inside, named []string
		for _, p := range core.ProcsUnder(o.WT.Procs, path) {
			inside = append(inside, strconv.Itoa(p.PID)+" "+p.Cmd)
			it.Fingerprint.LiveProcs = append(it.Fingerprint.LiveProcs, p.PID)
		}
		apps := c.BlockIfRunning
		if c.Group == config.GroupAppData && len(apps) == 0 {
			apps = appNames(path) // the app the folder is named after
		}
		for _, p := range o.WT.Procs {
			for _, name := range apps {
				if strings.EqualFold(filepath.Base(p.Cmd), name) {
					named = append(named, strconv.Itoa(p.PID)+" "+p.Cmd)
					it.Fingerprint.LiveProcs = append(it.Fingerprint.LiveProcs, p.PID)
				}
			}
		}
		if len(inside) > 0 {
			add(core.NewReason(core.LiveSession, core.Block, map[string]string{"count": strconv.Itoa(len(inside))}, inside...))
		}
		if len(named) > 0 {
			add(core.NewReason(core.AppRunning, core.Block, map[string]string{"count": strconv.Itoa(len(named)), "apps": joinOr(apps)}, named...))
		}
		// Build and dependency folders found by name (.next, node_modules)
		// belong to a project. A dev server works in the project, not inside
		// the folder, so look there too: any program working in the project
		// (or its git repo) keeps the folder, whatever its age.
		if len(m.Names) > 0 {
			if r, ok := ProjectInUseReason(o.WT.Procs, path, m.Names); ok {
				add(r)
			}
		}
	}

	if docker.IsDockerData(path) {
		add(core.NewReason(core.DockerData, core.Block, nil, path))
	}
	add(core.NewReason(core.CategoryMatch, core.Info, map[string]string{"category": c.ID}))
	// Temp items and app data are review at most, whatever the category's
	// verdict says.
	switch c.Group {
	case config.GroupTemp:
		add(core.NewReason(core.TempFile, core.Warn, nil))
	case config.GroupAppData:
		add(core.NewReason(core.AppData, core.Warn, nil))
	}
	switch c.Verdict {
	case core.Removable:
		add(core.NewReason(core.RegenerableByRule, core.Proof, map[string]string{"category": c.ID}))
	case core.Review:
		add(core.NewReason(core.CategoryReview, core.Warn, map[string]string{"category": c.ID}))
	}

	all := append([]core.Reason{}, it.Reasons...)
	engineVerdict := core.Removable
	if engine != nil {
		all = append(all, engine.Reasons...)
		engineVerdict = engine.Verdict
		it.OwnerRepo, it.Branch, it.UniqueCommits = engine.OwnerRepo, engine.Branch, engine.UniqueCommits
		it.Fingerprint.Head, it.Fingerprint.StatusHash, it.Fingerprint.StashRefs, it.Fingerprint.Locked =
			engine.Fingerprint.Head, engine.Fingerprint.StatusHash, engine.Fingerprint.StashRefs, engine.Fingerprint.Locked
	}
	if engine == nil && si.Complete {
		// Same-size edits inside move this. A git folder has its own
		// content checks (HEAD, status, stashes) and an index git touches.
		it.Fingerprint.ContentNs = si.ContentNs
	}
	it.Reasons = all
	// Engine proofs always win: config can only tighten.
	it.Verdict = core.MostConservative(core.Decide(rule, all), engineVerdict)
	return it, true
}

// ProjectDirs returns the folders a name-matched folder belongs to: the
// project that holds it (the folder above .next, or above node_modules for
// node_modules/.cache) and, when different, that project's git repo, so a
// dev server started from a monorepo root counts too. A repo at the home
// folder or / is skipped: every program would be "in" it.
func ProjectDirs(path string, names []string) []string {
	project := filepath.Dir(path)
	for _, n := range names {
		if strings.Contains(n, "/") && strings.HasSuffix(path, "/"+filepath.Clean(n)) {
			project = strings.TrimSuffix(path, "/"+filepath.Clean(n))
			break
		}
	}
	dirs := []string{project}
	home, _ := os.UserHomeDir()
	home = core.Canonical(home)
	if repo := findRepo(path); repo != "" && repo != project && repo != "/" && repo != home && core.Within(project, repo) {
		dirs = append(dirs, core.Canonical(repo))
	}
	return dirs
}

// ProjectProcs returns the processes working in the project that owns path
// (see ProjectDirs) but not inside path itself (LIVE_SESSION covers those).
func ProjectProcs(procs []core.Proc, path string, names []string) []core.Proc {
	inside := map[int]bool{}
	for _, p := range core.ProcsUnder(procs, path) {
		inside[p.PID] = true
	}
	seen := map[int]bool{}
	var out []core.Proc
	for _, dir := range ProjectDirs(path, names) {
		// Working in the project (a dev server), not only a file open there.
		for _, p := range core.ProcsWorkingIn(procs, dir) {
			if inside[p.PID] || seen[p.PID] {
				continue
			}
			seen[p.PID] = true
			out = append(out, p)
		}
	}
	return out
}

// ProjectInUseReason describes the processes keeping a project folder in use.
func ProjectInUseReason(procs []core.Proc, path string, names []string) (core.Reason, bool) {
	running := ProjectProcs(procs, path, names)
	if len(running) == 0 {
		return core.Reason{}, false
	}
	var evidence []string
	for _, p := range running {
		evidence = append(evidence, strconv.Itoa(p.PID)+" "+p.Cmd)
	}
	return core.NewReason(core.ProjectInUse, core.Block, map[string]string{"count": strconv.Itoa(len(running))}, evidence...), true
}

// appNames guesses the app that owns an app-data folder from its name:
// "Slack" for .../Application Support/Slack, "Bar" and "com.foo.Bar" for
// com.foo.Bar. A running process with that name keeps the folder.
func appNames(path string) []string {
	base := filepath.Base(path)
	names := []string{base}
	if i := strings.LastIndex(base, "."); i > 0 && i < len(base)-1 {
		names = append(names, base[i+1:])
	}
	return names
}

// joinOr lists names for a sentence: "npm", "npm or node", "a, b or c".
func joinOr(names []string) string {
	switch len(names) {
	case 0:
		return "an app it belongs to"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
