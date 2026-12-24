// Package scan runs every scanner and merges the results into one report.
package scan

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/burgoa-labs/busboy/internal/chosen"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// SchemaVersion of the --json report.
const SchemaVersion = "busboy.scan.v1"

// Options for a full scan.
type Options struct {
	Config         *config.Config
	Roots          []string // overrides config worktree_roots when set
	Runner         core.Runner
	GH             core.GH
	Procs          core.ProcLister
	Fetch          bool
	Lang           string
	Budget         time.Duration
	Now            time.Time
	SkipCategories bool
	Progress       func(status string) // optional live status for a spinner
	RecentDays     int                 // see worktrees.Options.RecentDays
}

// Totals per verdict (top-level items only; nested items are excluded).
// ByVerdict counts verdicts. SafeToClear is what every screen calls "safe to
// clear": removable items no protection holds back. HeldBack is the removable
// items a protection holds back (core.Item.HeldBack); the two add up to the
// removable verdict count.
type Totals struct {
	Items            int              `json:"items"`
	Bytes            int64            `json:"bytes"`
	ByVerdict        map[string]int   `json:"by_verdict"`
	BytesByVerdict   map[string]int64 `json:"bytes_by_verdict"`
	SafeToClear      int              `json:"safe_to_clear_items"`
	SafeToClearBytes int64            `json:"safe_to_clear_bytes"`
	HeldBack         int              `json:"held_back_items"`
	HeldBackBytes    int64            `json:"held_back_bytes"`
}

// Report is what busboy scan prints.
type Report struct {
	Schema     string    `json:"schema"`
	Host       string    `json:"host"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int64     `json:"duration_ms"`
	// OK is false and Error says why when the scan is partial.
	OK           bool        `json:"ok"`
	Error        string      `json:"error,omitempty"`
	Incomplete   bool        `json:"incomplete"`
	ConfigSource string      `json:"config_source"`
	Roots        []string    `json:"roots"`
	Items        []core.Item `json:"items"`
	Totals       Totals      `json:"totals"`
	// Warnings are problems that made the scan see less (git missing).
	Warnings []string `json:"warnings,omitempty"`
	// Notes are things the scan skipped on purpose (temp entries other
	// users own). They never make a scan partial.
	Notes []string `json:"notes,omitempty"`
}

// gitLookPath finds git; tests swap it.
var gitLookPath = func() error { _, err := exec.LookPath("git"); return err }

// rememberedHook lets tests act before each remembered entry is checked
// (for example, reach the scan's deadline partway through the list).
var rememberedHook func(i int)

// runCtxHook lets tests see the context a scan runs under.
var runCtxHook func(context.Context)

// Run executes the scan. It never writes anything.
func Run(ctx context.Context, o Options) (*Report, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Config == nil {
		o.Config = config.Default()
	}
	// Budget 0 means no time limit; callers pass their default.
	var cancel context.CancelFunc
	if o.Budget > 0 {
		ctx, cancel = context.WithTimeout(ctx, o.Budget)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	ctx, problems := core.WithReadProblems(ctx)
	if runCtxHook != nil {
		runCtxHook(ctx)
	}
	start := time.Now()
	rep := &Report{Schema: SchemaVersion, StartedAt: o.Now.UTC(), ConfigSource: o.Config.Source}
	rep.Host, _ = os.Hostname()

	roots := o.Roots
	if len(roots) == 0 {
		roots = o.Config.WorktreeRoots
	}
	if len(roots) == 0 {
		roots = worktrees.DefaultRoots
	}
	rep.Roots = worktrees.ExpandRoots(roots)

	wo := worktrees.Options{Roots: roots, Runner: o.Runner, GH: o.GH, Fetch: o.Fetch, Now: o.Now, Progress: o.Progress, RecentDays: o.RecentDays}
	if wd, err := os.Getwd(); err == nil {
		wo.SelfCwd = core.Canonical(wd)
	}
	if o.Procs != nil {
		wo.Procs, wo.ProcErr = o.Procs.List(ctx)
		// busboy, the lsof it ran and the shell it was started from are not
		// "running processes using" the folder; SELF_CWD covers that folder.
		wo.Procs = core.SplitSelf(wo.Procs, os.Getpid(), os.Getppid(), wo.SelfCwd)
	}
	if gitLookPath() != nil {
		rep.Warnings = append(rep.Warnings, "git isn't on PATH, so worktrees and gitignored build output weren't checked (none of them is offered for cleanup)")
	}
	var fetchMu sync.Mutex
	wo.FetchFailed = func(repo string, err error) {
		fetchMu.Lock()
		defer fetchMu.Unlock()
		rep.Incomplete = true
		rep.Warnings = append(rep.Warnings, "git fetch failed in "+repo+" ("+strings.TrimSpace(err.Error())+"), so its remote branch info may be out of date")
	}
	wtItems, err := worktrees.Scan(ctx, wo)
	if err != nil {
		// A discovery error is a warning, never dropped.
		rep.Incomplete = true
		rep.Warnings = append(rep.Warnings, "worktree discovery failed: "+err.Error())
	}
	var catItems []core.Item
	if !o.SkipCategories {
		catItems, rep.Notes = categories.ScanNotes(ctx, categories.Options{Config: o.Config, Lang: o.Lang, WT: wo, Now: o.Now, Progress: o.Progress})
	}
	var rememberedPaths []string
	if !o.SkipCategories {
		var remStopped bool
		var rem []core.Item
		rem, remStopped = rememberedItems(ctx, o.Config.Remembered, wo, append(append([]core.Item{}, wtItems...), catItems...), &rememberedPaths)
		catItems = append(catItems, rem...)
		if remStopped {
			rep.Incomplete = true
			rep.Warnings = append(rep.Warnings, "the scan stopped before it checked every remembered path (~/.busboy/remembered.yaml)")
		}
	}
	// Checked after every part of the scan, remembered paths included, so
	// a deadline or read error anywhere marks it partial.
	if ctx.Err() != nil {
		rep.Incomplete = true
	}
	// A folder or registry that could not be read may hide items: the
	// scan is partial and names each one.
	for _, p := range problems.List() {
		rep.Incomplete = true
		rep.Warnings = append(rep.Warnings, "could not read "+p[0]+" ("+p[1]+"), so items inside it weren't checked")
	}
	rep.Items = Merge(append(wtItems, catItems...))
	demoteRemembered(rep.Items, rememberedPaths)
	for i := range rep.Items {
		it := &rep.Items[i]
		if it.Verdict != core.Removable {
			continue
		}
		switch {
		case it.Kind == "stale_registration":
			it.Verdict = core.ReportOnly // bookkeeping with no folder to move
		case deps.Is(it.Path):
			it.Verdict = core.Review // only rm can move a dependency folder
		}
	}
	rep.Totals = totals(rep.Items)
	rep.DurationMs = time.Since(start).Milliseconds()
	rep.OK = !rep.Incomplete
	if rep.Incomplete {
		rep.Error = "the scan is partial (it hit its time budget, was cancelled, or could not read or fetch something), so it may have missed items"
	}
	return rep, nil
}

// demoteRemembered makes every rule item at a remembered path, or holding
// one, a remembered review item: only an explicit bb rm pick moves it,
// never clean, quick or auto run. Without this a remembered path
// that ages into an automatic rule (a cache past its age threshold) would
// become safe to clear and move unattended.
//
// A rule item is matched by file identity, not only by spelling: on a volume
// that ignores case a rule written ~/notes/CACHE reaches the folder
// remembered as ~/notes/Cache, and a rule may reach it through a symlinked
// folder. The remembered path and each folder above it are recorded by
// device and inode; a rule item that is one of them (lstat, so a symlink
// item is the link, which moves only the link) is demoted.
func demoteRemembered(items []core.Item, remembered []string) {
	if len(remembered) == 0 {
		return
	}
	held := map[[2]uint64]bool{}
	for _, r := range remembered {
		for d := r; filepath.IsAbs(d) && d != "/"; d = filepath.Dir(d) {
			if fi, err := os.Lstat(d); err == nil {
				if dev, ino := core.StatID(fi); dev != 0 || ino != 0 {
					held[[2]uint64{dev, ino}] = true
				}
			}
		}
	}
	isHeld := func(p string) bool {
		for _, r := range remembered {
			if core.Within(r, p) {
				return true
			}
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return false
		}
		dev, ino := core.StatID(fi)
		return (dev != 0 || ino != 0) && held[[2]uint64{dev, ino}]
	}
	for i := range items {
		it := &items[i]
		if it.Kind == chosen.KindRemembered || it.Kind == "stale_registration" {
			continue
		}
		if it.Verdict != core.Removable && it.Verdict != core.Review {
			continue // keep and report items stay as they are
		}
		if isHeld(it.Path) {
			it.Verdict = core.Review
			it.Group = core.GroupRemembered
			it.Label = chosen.RememberLabel + " (" + it.Label + ")"
		}
	}
}

// splitErrs lists the errors joined in err (none for nil).
func splitErrs(err error) []error {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return []error{err}
}

// mergeKey is an item's identity for Merge: its path, except a stale
// registration, which is only a repo's record of a folder that is gone. It
// is keyed by owner and path, as discovery keys it, so a live folder at the
// same path never masks it and two repos' records never collapse.
func mergeKey(it core.Item) string {
	if it.Kind == "stale_registration" {
		return "stale\x00" + it.OwnerRepo + "\x00" + it.Path
	}
	return it.Path
}

// Merge collapses items with the same identity (most conservative verdict,
// union of reasons) and marks items nested inside another item.
func Merge(items []core.Item) []core.Item {
	byPath := map[string]int{}
	var out []core.Item
	for _, it := range items {
		if i, ok := byPath[mergeKey(it)]; ok {
			o := &out[i]
			o.Verdict = core.MostConservative(o.Verdict, it.Verdict)
			seen := map[string]bool{}
			for _, r := range o.Reasons {
				seen[r.Code+string(r.Severity)] = true
			}
			for _, r := range it.Reasons {
				if !seen[r.Code+string(r.Severity)] {
					o.Reasons = append(o.Reasons, r)
				}
			}
			if o.Category == "" {
				o.Category, o.Label = it.Category, it.Label
			}
			if len(it.UniqueCommits) > len(o.UniqueCommits) {
				o.UniqueCommits = it.UniqueCommits
			}
			// Two matches of one folder (a symlink to it, which is never
			// walked and sizes as 0 B, and the folder itself): keep the real
			// measurement, so scan totals match what the disk map sizes.
			if it.SizeBytes > o.SizeBytes {
				o.SizeBytes, o.SizeComplete, o.NewestMTime = it.SizeBytes, it.SizeComplete, it.NewestMTime
				o.Fingerprint.SizeBytes, o.Fingerprint.DirMTimeNs = it.Fingerprint.SizeBytes, it.Fingerprint.DirMTimeNs
				o.Fingerprint.Dev, o.Fingerprint.Ino, o.Fingerprint.ContentNs = it.Fingerprint.Dev, it.Fingerprint.Ino, it.Fingerprint.ContentNs
			}
			continue
		}
		byPath[mergeKey(it)] = len(out)
		out = append(out, it)
	}
	// By path; at one path, the folder first, then stale records by owner.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if sa, sb := a.Kind == "stale_registration", b.Kind == "stale_registration"; sa != sb {
			return sb
		}
		return a.OwnerRepo < b.OwnerRepo
	})
	for i := range out {
		for j := range out {
			if i != j && out[j].Kind != "stale_registration" && out[i].Kind != "stale_registration" && !deps.Is(out[j].Path) &&
				strings.HasPrefix(out[i].Path, out[j].Path+"/") {
				out[i].NestedIn = out[j].ID
			}
		}
	}
	return out
}

// TotalsOf counts items the way the scan report does (top-level items only,
// by verdict), so other commands can show the same numbers as bb scan.
func TotalsOf(items []core.Item) Totals { return totals(items) }

func totals(items []core.Item) Totals {
	t := Totals{ByVerdict: map[string]int{}, BytesByVerdict: map[string]int64{}}
	for _, it := range items {
		if it.NestedIn != "" {
			continue
		}
		t.Items++
		t.Bytes += it.SizeBytes
		t.ByVerdict[string(it.Verdict)]++
		t.BytesByVerdict[string(it.Verdict)] += it.SizeBytes
		if it.Verdict == core.Removable {
			if it.HeldBack != "" {
				t.HeldBack++
				t.HeldBackBytes += it.SizeBytes
			} else {
				t.SafeToClear++
				t.SafeToClearBytes += it.SizeBytes
			}
		}
	}
	return t
}

// MarkHeldBack asks why for each removable item (why returns ""
// when nothing protects it), records the answer as the item's HeldBack and
// recounts the totals, so every screen splits "safe to clear" the same way.
func MarkHeldBack(rep *Report, why func(core.Item) string) {
	for i := range rep.Items {
		it := &rep.Items[i]
		it.HeldBack = ""
		if it.Verdict == core.Removable && it.Kind != "stale_registration" {
			it.HeldBack = why(*it)
		}
	}
	rep.Totals = totals(rep.Items)
}

// rememberedItems lists what ~/.busboy/remembered.yaml names: each
// entry that exists, is not refused and no rule already lists, as a review
// item that only an explicit bb rm pick moves. A missing entry is skipped.
// stopped is true when the scan's deadline or cancellation cut the list
// short; a folder it could not read is recorded as a read problem.
func rememberedItems(ctx context.Context, entries []config.Remembered, wo worktrees.Options, have []core.Item, remembered *[]string) (out []core.Item, stopped bool) {
	if len(entries) == 0 {
		return nil, false
	}
	home := chosen.RealHome()
	listed := map[string]bool{}
	for _, it := range have {
		listed[it.Path] = true
	}
	for i, e := range entries {
		if rememberedHook != nil {
			rememberedHook(i)
		}
		if ctx.Err() != nil {
			return out, true
		}
		// Literal names only: report[1].txt never lists report1.txt.
		paths, err := e.PathsErr()
		for _, perr := range splitErrs(err) {
			where := filepath.Dir(filepath.Dir(core.ExpandHome(e.Path)))
			var pe *fs.PathError
			if errors.As(perr, &pe) {
				where = pe.Path
			}
			core.ReadProblem(ctx, where, perr)
		}
		for _, m := range paths {
			if ctx.Err() != nil {
				return out, true
			}
			p, _, err := chosen.Resolve(m)
			if err != nil {
				// Gone is skipped silently; anything else hides it.
				core.ReadProblem(ctx, m, err)
				continue
			}
			if _, err := os.Lstat(p); err != nil {
				core.ReadProblem(ctx, p, err) // gone: skipped silently
				continue
			}
			if chosen.Refusal(p, home) != "" {
				continue
			}
			// A rule item at this path, or one holding it, would move it
			// without the explicit pick remembered paths need: it becomes a
			// remembered review item (see demoteRemembered).
			*remembered = append(*remembered, p)
			if listed[p] {
				continue
			}
			listed[p] = true
			it := chosen.Item(ctx, p, wo)
			it.ID = worktrees.ID("rb_", p)
			it.Kind, it.Rule, it.Label, it.Group = chosen.KindRemembered, chosen.KindRemembered, chosen.RememberLabel, core.GroupRemembered
			out = append(out, it)
		}
	}
	if ctx.Err() != nil {
		return out, true
	}
	return out, false
}
