// Package clean moves removable items into a holding folder, restores them,
// and empties holding. It is the only part of busboy that changes files.
//
// Rules: plan by default; only removable items unless review items are named
// or opted in; every item is re-evaluated right before its move and skipped
// if anything changed; moves are same-volume renames (never copies); git
// worktrees move with "git worktree move" and are locked while held, so they
// stay registered and restorable. Only Empty deletes, and only inside holding.
package clean

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/chosen"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// ManifestName is the file in each batch that records what moved.
const ManifestName = "manifest.json"

// Dir is ~/.busboy.
func Dir() string { return core.ExpandHome("~/.busboy") }

// HoldingRoot is ~/.busboy/holding.
func HoldingRoot() string { return filepath.Join(Dir(), "holding") }

// Entry is one held item.
type Entry struct {
	Orig        string           `json:"orig"`
	Held        string           `json:"held"`
	Size        int64            `json:"size"`
	Kind        string           `json:"kind"`
	Verdict     core.Verdict     `json:"verdict"`
	Category    string           `json:"category,omitempty"`
	Label       string           `json:"label,omitempty"`
	Group       string           `json:"group,omitempty"` // temp or app_data (core.Item.Group)
	Branch      string           `json:"branch,omitempty"`
	Repo        string           `json:"worktree_repo,omitempty"`
	Fingerprint core.Fingerprint `json:"fingerprint"`
	MovedAt     time.Time        `json:"moved_at"`
	// Rescue lists git bundles and patches saved in ~/.busboy/rescue before
	// the move (unpushed commits, uncommitted changes). Never auto-deleted.
	Rescue []string `json:"rescue,omitempty"`
	// Chosen marks a path the user named that no rule flagged:
	// status and history show it as "chosen by you".
	Chosen bool `json:"chosen,omitempty"`
	// State is "moving" while the move is in flight (journal). Recover
	// resolves leftovers after a crash. Empty once the move finished.
	State string `json:"state,omitempty"`
	// Dev and Ino are the held object's identity, recorded after the move:
	// empty deletes only that object, never something put in its place.
	Dev uint64 `json:"dev,omitempty"`
	Ino uint64 `json:"ino,omitempty"`
	// ParentDev and ParentIno are the identity of the original path's
	// folder when the item was held: restore refuses a folder that changed.
	ParentDev uint64 `json:"parent_dev,omitempty"`
	ParentIno uint64 `json:"parent_ino,omitempty"`
	// Ancestry is the device and inode of every folder from / down to the
	// original path's folder when the item was held: restore refuses to put
	// it back under a folder that was replaced since.
	Ancestry [][2]uint64 `json:"ancestry,omitempty"`
}

// StateMoving marks a journaled entry whose move has not been confirmed.
const StateMoving = "moving"

// StateRestoring marks a journaled entry being put back.
const StateRestoring = "restoring"

// Batch is one clean run's holding folder.
type Batch struct {
	ID      string    `json:"id"`
	Dir     string    `json:"dir"`
	Created time.Time `json:"created"`
	Items   []Entry   `json:"items"`
	// The holding root's and the batch folder's identity when the batch was
	// made: restore takes items back only from these same folders.
	RootDev uint64 `json:"root_dev,omitempty"`
	RootIno uint64 `json:"root_ino,omitempty"`
	DirDev  uint64 `json:"dir_dev,omitempty"`
	DirIno  uint64 `json:"dir_ino,omitempty"`
}

// Bytes is the batch's recorded size.
func (b Batch) Bytes() int64 {
	var n int64
	for _, e := range b.Items {
		n += e.Size
	}
	return n
}

// Skip is an item left in place, with why.
type Skip struct {
	Item core.Item `json:"item"`
	Why  string    `json:"why"`
}

// Plan is what clean would move.
type Plan struct {
	Items   []core.Item `json:"items"`
	Skipped []Skip      `json:"skipped"`
	Bytes   int64       `json:"bytes"`
}

// PlanOptions picks what goes in the plan.
type PlanOptions struct {
	IncludeReview bool
	Paths         []string // named items; review allowed for these
}

// MakePlan picks removable items (plus review when named or opted in).
// Keep and report-only items never enter a plan. Nested items are covered by
// their parent and never planned on their own.
func MakePlan(items []core.Item, o PlanOptions) (Plan, error) {
	var p Plan
	live := core.LiveItemsByPath(items)
	named := map[string]bool{}
	for _, raw := range o.Paths {
		named[core.Canonical(core.ExpandHome(raw))] = false
	}
	for _, it := range items {
		_, isNamed := named[it.Path]
		if _, hasLive := live[it.Path]; hasLive && isNamed && it.Kind == "stale_registration" {
			continue
		}
		if len(named) > 0 && !isNamed {
			continue
		}
		if isNamed {
			named[it.Path] = true
		}
		if it.NestedIn != "" {
			if isNamed {
				p.Skipped = append(p.Skipped, Skip{it, "inside " + it.NestedIn + "; clean that instead"})
			}
			continue
		}
		if deps.Is(it.Path) {
			why := "reinstall needed (on purpose only); remove it by name with busboy rm " + it.Path
			if isNamed {
				why += " --reinstall-ok"
			}
			p.Skipped = append(p.Skipped, Skip{it, why})
			continue
		}
		if it.Kind == "stale_registration" {
			if isNamed || it.Verdict == core.Removable {
				p.Skipped = append(p.Skipped, Skip{it, "nothing on disk to move (run git worktree prune in " + it.OwnerRepo + ")"})
			}
			continue
		}
		if it.HeldBack != "" {
			p.Skipped = append(p.Skipped, Skip{it, "held back as protected: " + strings.TrimPrefix(it.HeldBack, "protected: ")})
			continue
		}
		// App data moves only by an explicit rm pick, never in a plan, even with --include-review or named on clean.
		if it.Group == core.GroupAppData || it.Group == core.GroupRemembered {
			if isNamed {
				p.Skipped = append(p.Skipped, Skip{it, "app data: only an explicit pick moves it (busboy rm " + it.Path + ")"})
			}
			continue
		}
		switch it.Verdict {
		case core.Removable:
		case core.Review:
			if !o.IncludeReview && !isNamed {
				continue
			}
		default:
			if isNamed {
				p.Skipped = append(p.Skipped, Skip{it, "verdict is " + string(it.Verdict) + "; busboy never cleans these"})
			}
			continue
		}
		p.Items = append(p.Items, it)
		p.Bytes += it.SizeBytes
	}
	sort.SliceStable(p.Items, func(i, j int) bool { return p.Items[i].SizeBytes > p.Items[j].SizeBytes })
	for path, found := range named {
		if !found {
			return p, fmt.Errorf("%s is not in the scan results (scan it first, or check the path)", path)
		}
	}
	return p, nil
}

// Options run a clean.
type Options struct {
	Config        *config.Config
	Lang          string
	WT            worktrees.Options // runner, gh and roots for re-evaluation
	Procs         core.ProcLister   // fresh process list right before moves
	IncludeReview bool
	Named         []string
	Now           time.Time
	// Reevaluate re-runs the scan checks for one item. Defaults to the real
	// engine; tests may swap it.
	Reevaluate func(ctx context.Context, it core.Item) (core.Item, error)
	// Progress, when set, gets a line per item.
	Progress func(status string)
	// ProtectedNow, when set, is asked right before each move whether a pin
	// or an open session covers the item now (re-read from disk). A reason
	// skips the item ("protected since the plan"); an error (a pin or session
	// file that can't be read) stops the run before anything else moves.
	ProtectedNow func(it core.Item) (why string, err error)
	// Locked: the caller already holds Lock (taken before the plan).
	Locked bool
}

// ErrProtectionUnreadable wraps a pin or session file that couldn't be read
// right before a move: the run stops there.
type ErrProtectionUnreadable struct{ Err error }

func (e *ErrProtectionUnreadable) Error() string {
	return "stopped before moving anything else: " + e.Err.Error()
}
func (e *ErrProtectionUnreadable) Unwrap() error { return e.Err }

// Result is the outcome of Execute.
type Result struct {
	Batch   *Batch  `json:"batch,omitempty"`
	Moved   []Entry `json:"moved"`
	Skipped []Skip  `json:"skipped"`
	Bytes   int64   `json:"bytes"`
}

func (o *Options) reeval(ctx context.Context, it core.Item) (core.Item, error) {
	if o.Reevaluate != nil {
		return o.Reevaluate(ctx, it)
	}
	wo := o.WT
	wo.Procs, wo.ProcErr = nil, nil
	if wd, err := os.Getwd(); err == nil {
		wo.SelfCwd = core.Canonical(wd)
	}
	if o.Procs != nil {
		wo.Procs, wo.ProcErr = o.Procs.List(ctx)
		wo.Procs = core.SplitSelf(wo.Procs, os.Getpid(), os.Getppid(), wo.SelfCwd)
	} else if it.Category != "" {
		wo.ProcErr = errors.New("no process inventory")
	}
	if !wo.Now.IsZero() || !o.Now.IsZero() {
		wo.Now = o.Now
	}
	if wo.Now.IsZero() {
		wo.Now = time.Now()
	}
	if it.Category == deps.Category {
		return deps.Item(ctx, it.Path, wo), nil
	}
	if chosen.Is(it) {
		// A path the user named (or remembered): re-measured as given, a
		// symlink as the link itself.
		fresh := chosen.Item(ctx, it.Path, wo)
		fresh.Kind, fresh.Label, fresh.Group, fresh.ID = it.Kind, it.Label, it.Group, it.ID
		if _, err := os.Lstat(it.Path); err != nil {
			return fresh, errors.New("it is gone")
		}
		return fresh, nil
	}
	if it.Category != "" {
		cfg := o.Config
		if cfg == nil {
			cfg = config.Default()
		}
		for _, c := range cfg.Categories {
			if c.ID == it.Category {
				fresh, ok := categories.Evaluate(ctx, categories.Options{Config: cfg, Lang: o.Lang, WT: wo, Now: wo.Now}, c, it.Path)
				if !ok {
					return fresh, errors.New("no longer matches category " + c.ID)
				}
				return fresh, nil
			}
		}
		return core.Item{}, errors.New("category " + it.Category + " is gone from the config")
	}
	fresh, ok := worktrees.EvaluatePath(ctx, wo, it.Path)
	if !ok {
		return fresh, errors.New("no longer a git worktree")
	}
	return fresh, nil
}

// Changed says why fresh differs from the scanned item, or "" if it matches.
func Changed(old, fresh core.Item, allowReview bool) string {
	a, b := old.Fingerprint, fresh.Fingerprint
	for _, r := range fresh.Reasons {
		if r.Code == core.ProjectInUse {
			who := ""
			if len(r.Evidence) > 0 {
				who = " (pid " + r.Evidence[0] + ")"
			}
			return "a dev server or other program is running in its project" + who
		}
		if r.Code == core.ProbeFailed && r.Args["what"] == "processes" {
			return "could not verify which processes are running"
		}
	}
	switch {
	case len(b.LiveProcs) > 0:
		return fmt.Sprintf("a process is running inside it (pid %d)", b.LiveProcs[0])
	case a.Ino != 0 && b.Ino != 0 && (a.Dev != b.Dev || a.Ino != b.Ino):
		return "replaced since the scan (not the same folder or file)"
	case a.Head != b.Head:
		return "HEAD moved since the scan"
	case a.StatusHash != b.StatusHash:
		return "files changed since the scan (git status differs)"
	case a.StashRefs != b.StashRefs:
		return "stashes changed since the scan"
	case a.Locked != b.Locked || b.Locked:
		return "worktree is locked"
	case a.DirMTimeNs != b.DirMTimeNs:
		return "folder was modified since the scan"
	case a.SizeBytes != b.SizeBytes:
		return fmt.Sprintf("size changed since the scan (%d -> %d bytes)", a.SizeBytes, b.SizeBytes)
	case a.ContentNs != 0 && b.ContentNs != 0 && a.ContentNs != b.ContentNs:
		return "content changed since the scan (a file inside was edited)"
	}
	switch fresh.Verdict {
	case core.Removable:
	case core.Review:
		if !allowReview {
			return "now needs review"
		}
	default:
		return "verdict is now " + string(fresh.Verdict)
	}
	return ""
}

// devOf is swappable so tests can fake a second volume.
var devOf = dev

// DevOf is the device a path (not following a final symlink) is on.
func DevOf(p string) (uint64, error) { return devOf(p) }

func dev(p string) (uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Lstat(p, &st); err != nil {
		return 0, err
	}
	return uint64(st.Dev), nil
}

// isLinkedWorktree reports a .git file (not dir) at the top of p.
func isLinkedWorktree(p string) bool {
	fi, err := os.Lstat(filepath.Join(p, ".git"))
	return err == nil && fi.Mode().IsRegular()
}

func ownerRepo(ctx context.Context, g core.Git, p string) (string, error) {
	common, err := g.Out(ctx, p, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common = core.Canonical(common)
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common), nil
	}
	return common, nil
}

func safeName(i int, p string) string {
	base := filepath.Base(p)
	base = strings.Map(func(r rune) rune {
		if r == '/' || r == 0 {
			return '_'
		}
		return r
	}, base)
	return fmt.Sprintf("%03d-%s", i, base)
}

// Execute moves the plan's items into a new holding batch. Every item is
// re-checked right before its move; any change or error keeps it in place.
func Execute(ctx context.Context, p Plan, o Options) (Result, error) {
	var res Result
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	named := map[string]bool{}
	for _, raw := range o.Named {
		named[core.Canonical(core.ExpandHome(raw))] = true
		// A chosen symlink is named as the link itself. A path with
		// "." or ".." parts or a trailing slash names what the system
		// reaches through it, which Canonical already has.
		if !core.HasDotParts(core.ExpandHome(raw)) {
			named[filepath.Clean(core.ExpandHome(raw))] = true
		}
	}
	if len(p.Items) == 0 {
		return res, nil
	}
	if !o.Locked {
		unlock, err := Lock()
		if err != nil {
			return res, err
		}
		defer unlock()
	}
	root := HoldingRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return res, err
	}
	id := o.Now.UTC().Format("20060102T150405Z")
	dir := filepath.Join(root, id)
	for n := 2; ; n++ {
		if err := os.Mkdir(dir, 0o700); err == nil {
			break
		} else if !os.IsExist(err) {
			return res, err
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", id, n))
	}
	b := &Batch{ID: filepath.Base(dir), Dir: dir, Created: o.Now.UTC()}
	b.RootDev, b.RootIno, _ = Identity(root)
	b.DirDev, b.DirIno, _ = Identity(dir)
	if err := writeManifest(b); err != nil {
		return res, err
	}
	holdDev, err := devOf(dir)
	if err != nil {
		return res, err
	}
	g := core.Git{R: o.WT.Runner}
	if g.R == nil {
		g.R = core.RealRunner{}
	}
	skip := func(it core.Item, why string) {
		res.Skipped = append(res.Skipped, Skip{it, why})
		logEvent(map[string]any{"action": "skip", "batch": b.ID, "path": it.Path, "why": why})
	}
	for i, it := range p.Items {
		if o.Progress != nil {
			o.Progress("checking " + it.Path)
		}
		allowReview := o.IncludeReview || named[it.Path]
		if (it.Group == core.GroupAppData || it.Group == core.GroupRemembered || it.Kind == chosen.Kind) && !named[it.Path] {
			skip(it, "only an explicit pick moves it")
			continue
		}
		if it.Verdict == core.Review && !allowReview {
			skip(it, "needs review; name it or pass --include-review")
			continue
		}
		if it.Verdict != core.Removable && it.Verdict != core.Review {
			skip(it, "verdict is "+string(it.Verdict))
			continue
		}
		// Credentials, busboy's own folder and system data never move,
		// whatever picked the item: the last gate before a move.
		if why := chosen.SensitiveRefusal(it.Path, chosen.RealHome()); why != "" {
			skip(it, why)
			continue
		}
		fresh, err := o.reeval(ctx, it)
		if err != nil {
			skip(it, "re-check failed: "+err.Error())
			continue
		}
		if why := Changed(it, fresh, allowReview); why != "" {
			skip(it, why)
			continue
		}
		// A first look (the final one is under the state lock, right at the
		// move): a protected item costs no rescue work.
		if o.ProtectedNow != nil {
			var why string
			err := WithStateLock(func() error {
				var err error
				why, err = o.ProtectedNow(it)
				return err
			})
			if err != nil {
				res.Batch = finishBatch(b, dir)
				return res, &ErrProtectionUnreadable{err}
			}
			if why != "" {
				skip(it, "protected since the plan: "+why)
				continue
			}
		}
		parent := filepath.Dir(it.Path)
		d, err := devOf(parent)
		if err != nil {
			skip(it, "can't stat parent: "+err.Error())
			continue
		}
		if d != holdDev {
			skip(it, "on another volume than ~/.busboy; busboy never copies")
			continue
		}
		if d2, err := devOf(it.Path); err != nil || d2 != holdDev {
			skip(it, "is a mount point or on another volume")
			continue
		}
		held := filepath.Join(dir, safeName(i+1, it.Path))
		e := Entry{Orig: it.Path, Held: held, Size: it.SizeBytes, Kind: it.Kind, Verdict: it.Verdict,
			Category: it.Category, Label: it.Label, Group: it.Group, Branch: it.Branch, Fingerprint: it.Fingerprint, MovedAt: time.Now().UTC()}
		e.ParentDev, e.ParentIno, _ = Identity(filepath.Dir(it.Path))
		e.Ancestry = ancestry(filepath.Dir(it.Path))
		e.Chosen = chosen.Is(it)
		isLink := false
		if fi, err := os.Lstat(it.Path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			isLink = true // a symlink moves as the link; nothing behind it is touched
		}
		linked := !isLink && isLinkedWorktree(it.Path)
		if linked {
			repo, err := ownerRepo(ctx, g, it.Path)
			if err != nil {
				skip(it, "can't find the worktree's repo: "+err.Error())
				continue
			}
			e.Repo = repo
		}
		if chosen.Is(it) && !isLink {
			// A chosen folder may be a repo or hold several: each gets the
			// same rescue as clean before anything moves.
			var rerr error
			for n, repo := range chosen.GitRepos(ctx, it.Path) {
				name := safeName(i+1, it.Path)
				if repo != it.Path {
					name = fmt.Sprintf("%s-%d-%s", name, n, filepath.Base(repo))
				}
				files, err := rescue(ctx, g, repo, filepath.Join(RescueRoot(), b.ID), name)
				if err != nil {
					rerr = fmt.Errorf("%s: %w", repo, err)
					break
				}
				e.Rescue = append(e.Rescue, files...)
			}
			if rerr != nil {
				skip(it, "rescue bundle failed, so nothing moved: "+rerr.Error())
				continue
			}
		} else if !isLink && hasGitTop(it.Path) {
			files, err := rescue(ctx, g, it.Path, filepath.Join(RescueRoot(), b.ID), safeName(i+1, it.Path))
			if err != nil {
				skip(it, "rescue bundle failed, so nothing moved: "+err.Error())
				continue
			}
			e.Rescue = files
		}
		// The final protection check and the move happen under the state
		// lock, held through the rename: a protect or start either
		// finished before this check and is seen, or waits until the move
		// is done. Nothing can add a protection in between.
		var stop, crashed error
		var why string
		core.Pause("move.before-lock", it.Path)
		lockErr := WithStateLock(func() error {
			core.Pause("move.before-final-check", it.Path)
			if o.ProtectedNow != nil {
				w, err := o.ProtectedNow(it)
				if err != nil {
					stop = &ErrProtectionUnreadable{err}
					return nil
				}
				if w != "" {
					why = "protected since the plan: " + w
					return nil
				}
			}
			// Still the object that was scanned and checked.
			fp := it.Fingerprint
			if fp.Ino != 0 {
				if d, ino, ok := Identity(it.Path); !ok || d != fp.Dev || ino != fp.Ino {
					why = "replaced since the scan (not the same folder or file)"
					return nil
				}
			}
			// Journal first: the entry is written as "moving" before the move,
			// so a crash in between is resolved by Recover on the next run.
			e.State = StateMoving
			b.Items = append(b.Items, e)
			if err := writeManifest(b); err != nil {
				b.Items = b.Items[:len(b.Items)-1]
				stop = fmt.Errorf("could not write the holding journal before moving %s: %w", it.Path, err)
				return nil
			}
			if crashHook != nil && crashHook("before-move", it.Path) {
				crashed = errSimulatedCrash
				return nil
			}
			core.Pause("move.before-rename", it.Path)
			var moveErr error
			if linked {
				if _, err := g.Out(ctx, e.Repo, "worktree", "move", it.Path, held); err != nil {
					moveErr = errors.New("git worktree move failed: " + err.Error())
				}
			} else if err := core.RenameNoClobber(it.Path, held); err != nil {
				moveErr = errors.New("move failed: " + err.Error())
			}
			if moveErr == nil && !linked && fp.Ino != 0 {
				// What moved must be what was checked; anything else goes back.
				if d, ino, ok := Identity(held); !ok || d != fp.Dev || ino != fp.Ino {
					if core.RenameNoClobber(held, it.Path) == nil {
						moveErr = errors.New("replaced right before the move (not the same folder or file); put back")
					} else {
						stop = fmt.Errorf("%s was replaced right before the move and what took its place is now in holding at %s", it.Path, held)
						return nil
					}
				}
			}
			if moveErr != nil {
				b.Items = b.Items[:len(b.Items)-1]
				if err := writeManifest(b); err != nil {
					stop = err
					return nil
				}
				why = moveErr.Error()
			}
			return nil
		})
		if lockErr != nil {
			// The state lock could not be taken, so the callback never ran:
			// this item has no journal entry and did not move. Stop before
			// touching any record.
			res.Batch = finishBatch(b, dir)
			return res, fmt.Errorf("could not take the state lock before moving %s, so it and the items after it stayed in place: %w", it.Path, lockErr)
		}
		if crashed != nil {
			return res, crashed
		}
		if stop != nil {
			var pu *ErrProtectionUnreadable
			if errors.As(stop, &pu) {
				res.Batch = finishBatch(b, dir)
				return res, stop
			}
			return movedSoFar(res, b), stop
		}
		if why != "" {
			skip(it, why)
			continue
		}
		if crashHook != nil && crashHook("after-move", it.Path) {
			return res, errSimulatedCrash
		}
		if linked {
			if _, err := g.Out(ctx, e.Repo, "worktree", "lock", "--reason", "busboy holding "+b.ID, held); err != nil {
				// Still restorable; note it in the log.
				logEvent(map[string]any{"action": "warn", "batch": b.ID, "path": held, "why": "lock failed: " + err.Error()})
			}
		}
		e.State = ""
		e.Dev, e.Ino, _ = Identity(held)
		b.Items[len(b.Items)-1] = e
		res.Moved = append(res.Moved, e)
		res.Bytes += e.Size
		if err := writeManifest(b); err != nil {
			return movedSoFar(res, b), fmt.Errorf("moved %s but could not write the batch record: %w", it.Path, err)
		}
		logEvent(map[string]any{"action": "move", "batch": b.ID, "path": e.Orig, "held": e.Held, "bytes": e.Size, "kind": e.Kind, "category": e.Category, "group": e.Group, "verdict": e.Verdict, "via": Via()})
	}
	res.Batch = finishBatch(b, dir)
	return res, nil
}

// ancestry is the device and inode of every folder from / down to dir
// (nil if one can't be read).
func ancestry(dir string) [][2]uint64 {
	var out [][2]uint64
	for _, p := range pathPrefixes(dir) {
		d, i, ok := Identity(p)
		if !ok {
			return nil
		}
		out = append(out, [2]uint64{d, i})
	}
	return out
}

// pathPrefixes is "/", "/a", "/a/b" ... for an absolute dir.
func pathPrefixes(dir string) []string {
	dir = filepath.Clean(dir)
	out := []string{"/"}
	if dir == "/" {
		return out
	}
	cur := ""
	for _, c := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		cur += "/" + c
		out = append(out, cur)
	}
	return out
}

// movedSoFar names the batch in a result that stops with an error after
// items moved, so the output can still say where they went.
func movedSoFar(res Result, b *Batch) Result {
	if len(res.Moved) > 0 {
		res.Batch = b
	}
	return res
}

// finishBatch removes a batch folder nothing moved into and returns nil, or
// returns the batch.
func finishBatch(b *Batch, dir string) *Batch {
	if len(b.Items) == 0 {
		_ = os.Remove(filepath.Join(dir, ManifestName))
		_ = os.Remove(dir)
		return nil
	}
	return b
}

var jsonUnmarshal = json.Unmarshal

// ManifestWriteHook, when a test sets it, runs before each batch record write;
// an error it returns is that write's error.
var ManifestWriteHook func(b *Batch) error

// parseManifest decodes a batch record. Anything but a JSON object (null,
// a list, a string) is not a manifest.
func parseManifest(data []byte) (Batch, error) {
	var b Batch
	t := strings.TrimSpace(string(data))
	if !strings.HasPrefix(t, "{") {
		return b, errors.New("not a JSON object")
	}
	if err := jsonUnmarshal(data, &b); err != nil {
		return b, err
	}
	return b, nil
}

// writeManifestAt writes the batch record inside the open batch folder dfd
// (never through a symlink).
func writeManifestAt(dfd int, b *Batch) error {
	if ManifestWriteHook != nil {
		if err := ManifestWriteHook(b); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return core.WriteFileAt(dfd, ManifestName, data, 0o600)
}

func writeManifest(b *Batch) error {
	if ManifestWriteHook != nil {
		if err := ManifestWriteHook(b); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	// Synced temp file and rename: the journal survives a crash or power loss.
	return core.WriteFileAtomic(filepath.Join(b.Dir, ManifestName), data, 0o600)
}

// Batches lists holding batches, oldest first.
func Batches() ([]Batch, error) { return batches(true) }

// batches lists holding; dropBack leaves out entries already back at their
// path (see below). Code that rewrites manifests reads them unfiltered.
func batches(dropBack bool) ([]Batch, error) {
	root := HoldingRoot()
	// A holding folder that is a symlink (even a dangling one) is never
	// "nothing held": busboy doesn't follow it.
	if fi, lerr := os.Lstat(root); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("the holding folder %s is a symlink; busboy doesn't follow it, so it can't tell what is held", root)
	}
	ents, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Batch
	var bad []Unreadable
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") { // .emptying-* is being deleted
			continue
		}
		if !e.IsDir() {
			// Holding holds only batch folders: a symlink or a file there
			// is something busboy can't vouch for.
			bad = append(bad, Unreadable{ID: e.Name(), Why: "not a plain batch folder (a symlink or a file)"})
			continue
		}
		dir := filepath.Join(root, e.Name())
		if fi, lerr := os.Lstat(filepath.Join(dir, ManifestName)); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			bad = append(bad, Unreadable{ID: e.Name(), Why: "its manifest is a symlink; busboy doesn't follow it"})
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, ManifestName))
		if err != nil {
			// An empty folder is an interrupted start, not a batch; one
			// with files and no readable manifest is held data that can't
			// be listed.
			if left, lerr := os.ReadDir(dir); lerr == nil && len(left) == 0 {
				continue
			}
			bad = append(bad, Unreadable{ID: e.Name(), Why: err.Error()})
			continue
		}
		b, err := parseManifest(data)
		if err != nil {
			bad = append(bad, Unreadable{ID: e.Name(), Why: "manifest is not valid: " + err.Error()})
			continue
		}
		b.ID, b.Dir = e.Name(), dir
		// An interrupted restore whose item is already back at its path
		// (only its repair failed) is no longer held; its journal
		// entry stays for recovery, which reads the manifest itself.
		n := len(b.Items)
		var held []Entry
		for _, it := range b.Items {
			if dropBack && it.State == StateRestoring {
				if _, herr := os.Lstat(it.Held); os.IsNotExist(herr) {
					if _, oerr := os.Lstat(it.Orig); oerr == nil {
						continue
					}
				}
			}
			held = append(held, it)
		}
		b.Items = held
		if n > 0 && len(b.Items) == 0 {
			continue
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	// An interrupted delete that can't be identified is held data too.
	if _, ierr := ListInterrupted(); ierr != nil {
		var ue *ErrUnreadable
		if !errors.As(ierr, &ue) {
			return out, ierr
		}
		bad = append(bad, ue.Batches...)
	}
	if len(bad) > 0 {
		return out, &ErrUnreadable{Batches: bad}
	}
	return out, nil
}

// Unreadable is a holding batch whose manifest can't be read or parsed.
type Unreadable struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// ErrUnreadable: some holding batches can't be read. Batches still
// returns the readable ones, so listings can show both.
type ErrUnreadable struct{ Batches []Unreadable }

func (e *ErrUnreadable) Error() string {
	ids := make([]string, len(e.Batches))
	for i, b := range e.Batches {
		ids[i] = b.ID
	}
	return "holding batch " + strings.Join(ids, ", ") + " could not be read (" + e.Batches[0].Why + "); nothing in it is shown as held or deleted"
}

// Restored is one restore outcome.
// EmptyOptions pick which batches Empty deletes.
type EmptyOptions struct {
	Older time.Duration // 0 = all
	Now   time.Time
	IDs   []string // optional: only these batches
}

// Select returns the batches Empty would delete.
func Select(bs []Batch, o EmptyOptions) []Batch {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	want := map[string]bool{}
	for _, id := range o.IDs {
		want[id] = true
	}
	var out []Batch
	for _, b := range bs {
		if len(want) > 0 && !want[b.ID] {
			continue
		}
		if o.Older > 0 && o.Now.Sub(b.Created) < o.Older {
			continue
		}
		out = append(out, b)
	}
	return out
}

// batchIDForm is how batch ids are made: the UTC start second, and "-2" and
// up when two batches start in the same second.
var batchIDForm = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z(-[0-9]+)?$`)

// ValidBatchID reports whether id has the form of a batch id
// ("20260105T100000Z" or "20260105T100000Z-2"). It says nothing about
// whether that batch is in holding.
func ValidBatchID(id string) bool { return batchIDForm.MatchString(id) }

// ParseAge parses 7d, 12h, 30m, 2w. "" is no age (0). Anything else must
// be a whole age of more than 0: trailing junk ("0oopsd"), NaN, infinite,
// negative and zero ages are errors, never 0, since an age of 0 is "no age
// filter" and would pick every batch.
func ParseAge(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	bad := fmt.Errorf("bad age %q (try 7d, 12h, 2w)", s)
	mult := map[byte]time.Duration{'d': 24 * time.Hour, 'w': 7 * 24 * time.Hour}
	if m, ok := mult[s[len(s)-1]]; ok {
		num := s[:len(s)-1]
		if !ageNumber.MatchString(num) {
			return 0, bad
		}
		n, err := strconv.ParseFloat(num, 64)
		if err != nil || n <= 0 || n*float64(m) >= math.MaxInt64 {
			return 0, bad
		}
		d := time.Duration(n * float64(m))
		if d <= 0 {
			return 0, bad
		}
		return d, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, bad
	}
	return d, nil
}

// ageNumber is the number in "7d" or "1.5w": digits, with an optional
// fraction; no sign, exponent, spaces or words.
var ageNumber = regexp.MustCompile(`^([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)

// LogPath is the clean log.
func LogPath() string { return filepath.Join(Dir(), "clean.log") }

// Command records which command is running, for the stats event log.
var Command string

// Via names the running command for event logs.
func Via() string {
	if Command == "undo" {
		return "undo"
	}
	return Command
}

func logEvent(ev map[string]any) {
	ev["time"] = time.Now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_ = os.MkdirAll(Dir(), 0o700)
	f, err := os.OpenFile(LogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		noteLogErr(err)
		return
	}
	if _, err := f.Write(append(data, 10)); err != nil {
		noteLogErr(err)
	}
	if err := f.Close(); err != nil {
		noteLogErr(err)
	}
}

var (
	logErrMu sync.Mutex
	logErr   error
)

func noteLogErr(err error) {
	logErrMu.Lock()
	if logErr == nil {
		logErr = err
	}
	logErrMu.Unlock()
}

// TakeLogError returns the first failure to append to the cleanup log since
// the last call, and clears it, so the command can report it.
func TakeLogError() error {
	logErrMu.Lock()
	defer logErrMu.Unlock()
	err := logErr
	logErr = nil
	return err
}
