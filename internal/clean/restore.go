package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
)

// Restored is one item restore tried to put back.
type Restored struct {
	Entry Entry  `json:"entry"`
	Batch string `json:"batch"`
	Err   string `json:"error,omitempty"` // kept in holding, with why
	// RecordErr: the item is back at its original path, but the batch
	// record could not be updated (recovery fixes it on the next run).
	RecordErr string `json:"record_error,omitempty"`
	// Displaced: the item left holding but could not be put back there after
	// a failed restore; it is at this path now, neither held nor restored. Never reported as kept.
	Displaced string `json:"displaced,omitempty"`
}

// ErrRollbackFailed: the item was moved out of holding, a check after the
// move failed, and it could not be moved back. It is at Where now.
type ErrRollbackFailed struct {
	Where string
	Msg   string
}

func (e *ErrRollbackFailed) Error() string { return e.Msg }

// RestoreResult is what one restore or undo did.
type RestoreResult struct {
	// Batch is the batch restored from when there was exactly one.
	Batch string
	Items []Restored
}

// RecordErrors counts the items that came back but whose record update failed.
func (r RestoreResult) RecordErrors() int {
	n := 0
	for _, it := range r.Items {
		if it.RecordErr != "" {
			n++
		}
	}
	return n
}

// Kept counts the items that stayed in holding.
func (r RestoreResult) Kept() int {
	n := 0
	for _, it := range r.Items {
		if it.Err != "" && it.Displaced == "" {
			n++
		}
	}
	return n
}

// DisplacedN counts items that left holding and could not go back.
func (r RestoreResult) DisplacedN() int {
	n := 0
	for _, it := range r.Items {
		if it.Displaced != "" {
			n++
		}
	}
	return n
}

// AmbiguousError: an original path is held in more than one batch.
type AmbiguousError struct {
	Path  string
	IDs   []string
	Items []string // original paths of every held item the operand matched
}

func (e *AmbiguousError) Error() string {
	if len(e.IDs) <= 1 {
		return fmt.Sprintf("%s matches more than one held item (%s); nothing restored", e.Path, strings.Join(e.Items, ", "))
	}
	return fmt.Sprintf("%s is held in more than one batch (%s); nothing restored", e.Path, strings.Join(e.IDs, ", "))
}

// ErrUnfollowable: a restore path that can't be followed (a missing folder
// or a file before "..", a symlink loop, a folder that can't be read). It
// is refused, never cleaned up lexically.
type ErrUnfollowable struct {
	Target string
	Err    error
}

func (e *ErrUnfollowable) Error() string {
	var ue *core.UserPathError
	if errors.As(e.Err, &ue) {
		return ue.Why + "; nothing restored"
	}
	return e.Target + " can't be followed (" + e.Err.Error() + "); nothing restored"
}

func (e *ErrUnfollowable) Unwrap() error { return e.Err }

// ErrBatchGone: the batch named is no longer in holding.
type ErrBatchGone struct{ ID string }

func (e *ErrBatchGone) Error() string {
	return "batch " + e.ID + " is no longer in holding (emptied or already put back)"
}

// ErrNothingHeld: holding is empty.
var ErrNothingHeld = errors.New("holding is empty; nothing to restore")

// RestoreOptions say what to put back.
type RestoreOptions struct {
	// Target is a batch id, a held path or an original path; "" is the
	// newest batch, picked under the lock.
	Target string
	// BatchOnly: Target is only a batch id (undo).
	BatchOnly bool
}

// Restore puts items back. target is a batch ID, a held or original path, or
// "" for the newest batch. It never overwrites and never prompts.
func Restore(ctx context.Context, r core.Runner, target string) ([]Restored, error) {
	res, err := RestoreRun(ctx, r, RestoreOptions{Target: target})
	return res.Items, err
}

// RestoreRun puts the chosen items back under the holding lock:
// each item is journaled as "restoring", moved with a no-clobber rename, and
// then dropped from the manifest. An item whose destination exists, or whose
// paths changed since it was held, stays in holding and is reported.
func RestoreRun(ctx context.Context, r core.Runner, o RestoreOptions) (RestoreResult, error) {
	var res RestoreResult
	if r == nil {
		r = core.RealRunner{}
	}
	g := core.Git{R: r}
	unlock, err := Lock()
	if err != nil {
		return res, err
	}
	defer unlock()
	if err := realDir(HoldingRoot()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	bs, err := batches(false) // manifests are rewritten from these: nothing filtered
	if err != nil {
		return res, err
	}
	if len(bs) == 0 {
		if o.BatchOnly && o.Target != "" {
			return res, &ErrBatchGone{o.Target}
		}
		return res, ErrNothingHeld
	}
	type pick struct {
		b    *Batch
		held string
	}
	var picks []pick
	var notDir []string // held items a folder-form operand matched that are not folders
	all := func(b *Batch) {
		for _, e := range b.Items {
			picks = append(picks, pick{b, e.Held})
		}
	}
	switch {
	case o.Target == "":
		all(&bs[len(bs)-1])
	default:
		for bi := range bs {
			if bs[bi].ID == o.Target {
				all(&bs[bi])
			}
		}
		if len(picks) == 0 && o.BatchOnly {
			return res, &ErrBatchGone{o.Target}
		}
		if len(picks) == 0 {
			// The path as the system resolves it (".." after symlinks);
			// one that can't be followed is refused, never guessed. A path
			// with no ".", ".." or trailing slash is also matched as
			// written, so a record whose parent folder is now a symlink is
			// still found (restore then refuses it).
			// Through the resolver every command uses: a path written as a
			// folder ("/" or "/.") may name a held folder that is not at its
			// original place now, but it never matches a held file or link.
			u, rerr := core.ResolveUserPath(o.Target, core.PathMode{MissingParents: true, MissingDir: true})
			if rerr != nil {
				return res, &ErrUnfollowable{Target: o.Target, Err: rerr}
			}
			want := u.Path
			forms := []string{want}
			if raw := core.ExpandHome(o.Target); !core.HasDotParts(raw) {
				if given, err := filepath.Abs(raw); err == nil && given != want {
					forms = append(forms, given)
				}
			}
			heldDir := func(e Entry) bool {
				fi, err := os.Lstat(e.Held)
				return err == nil && fi.IsDir()
			}
			ids := map[string]bool{}
			var origs []string
			for bi := range bs {
				for _, e := range bs[bi].Items {
					for _, f := range forms {
						if (e.Orig == f || e.Held == f) && u.DirForm && !heldDir(e) {
							notDir = append(notDir, e.Orig)
							break
						}
						if e.Orig == f || e.Held == f {
							picks = append(picks, pick{&bs[bi], e.Held})
							ids[bs[bi].ID] = true
							origs = append(origs, e.Orig)
							break
						}
					}
				}
			}
			if len(ids) > 1 || len(picks) > 1 {
				// One operand, more than one held item: restore nothing and
				// say which.
				var list []string
				for id := range ids {
					list = append(list, id)
				}
				sort.Strings(list)
				sort.Strings(origs)
				return res, &AmbiguousError{Path: want, IDs: list, Items: origs}
			}
		}
		if len(picks) == 0 && len(notDir) > 0 {
			return res, &ErrUnfollowable{Target: o.Target, Err: &core.UserPathError{Arg: o.Target, Err: core.ErrNotAFolder,
				Why: o.Target + " names a folder (it ends in / or /.), but the held item " + notDir[0] + " is not a folder"}}
		}
		if len(picks) == 0 {
			return res, fmt.Errorf("%s is not a batch or a held item (see busboy status)", o.Target)
		}
	}
	batches := map[string]bool{}
	for _, pk := range picks {
		batches[pk.b.ID] = true
		idx := -1
		for i, e := range pk.b.Items {
			if e.Held == pk.held {
				idx = i
			}
		}
		if idx < 0 {
			continue
		}
		e := pk.b.Items[idx]
		rs := Restored{Entry: e, Batch: pk.b.ID}
		var rec *ErrRecordAfterRestore
		var rb *ErrRollbackFailed
		if err := restoreItem(ctx, g, pk.b, idx); errors.As(err, &rec) {
			// Back at its path; only the bookkeeping failed.
			rs.RecordErr = err.Error()
			logEvent(map[string]any{"action": "restore", "batch": pk.b.ID, "path": e.Orig, "held": e.Held, "bytes": e.Size, "category": e.Category, "verdict": e.Verdict, "via": Via(), "record_error": rec.Err.Error()})
		} else if errors.As(err, &rb) {
			rs.Err = err.Error()
			rs.Displaced = rb.Where
			logEvent(map[string]any{"action": "restore_failed", "batch": pk.b.ID, "path": e.Orig, "why": rs.Err, "displaced": rb.Where})
		} else if err != nil {
			rs.Err = err.Error()
			logEvent(map[string]any{"action": "restore_failed", "batch": pk.b.ID, "path": e.Orig, "why": rs.Err})
		} else {
			logEvent(map[string]any{"action": "restore", "batch": pk.b.ID, "path": e.Orig, "held": e.Held, "bytes": e.Size, "category": e.Category, "verdict": e.Verdict, "via": Via()})
		}
		res.Items = append(res.Items, rs)
	}
	if len(batches) == 1 {
		for id := range batches {
			res.Batch = id
		}
	}
	return res, nil
}

// realDir checks that path is a folder and not a symlink.
func realDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; busboy doesn't follow it", path)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", path)
	}
	return nil
}

// restoreCrashHook lets tests stop restore between its steps.
var restoreCrashHook func(step, path string) bool

// restoreDestHook lets tests act right before the no-clobber rename (a
// destination created after every check).
var restoreDestHook func(orig string)

// ErrRecordAfterRestore: the item is back at its original path, but the
// batch record could not be updated. The restore journal still marks it, so
// the next run's recovery drops it from the record; it is never
// reported as kept.
type ErrRecordAfterRestore struct{ Err error }

func (e *ErrRecordAfterRestore) Error() string {
	return "restored, but the batch record could not be updated (" + e.Err.Error() + "); the next busboy run fixes the record"
}
func (e *ErrRecordAfterRestore) Unwrap() error { return e.Err }

// restoreItem puts b.Items[idx] back and drops it from the manifest.
//
// Both sides are bound through the exclusive rename: the holding
// root and the batch folder are opened without following symlinks and
// compared with the identities recorded when the batch was made; the held
// object is checked by device and inode; the destination folder is opened
// one component at a time from / without following symlinks, each checked
// against the ancestry recorded when the item was held. The rename goes
// from the batch folder's descriptor to the destination folder's
// descriptor, so a path swapped after the checks is never followed. After
// the rename the destination path is walked again: if a folder on the way
// was moved or replaced meanwhile, the item goes back to holding.
func restoreItem(ctx context.Context, g core.Git, b *Batch, idx int) error {
	e := b.Items[idx]
	root := HoldingRoot()
	if err := realDir(root); err != nil {
		return err
	}
	if b.Dir != filepath.Join(root, b.ID) {
		return fmt.Errorf("batch folder %s is not in holding; not restoring", b.Dir)
	}
	base := filepath.Base(e.Held)
	if filepath.Dir(e.Held) != b.Dir || base == ManifestName || bookkeeping(base) {
		return fmt.Errorf("held copy %s is not inside its batch folder; not restoring", e.Held)
	}
	rootfd, rootID, err := core.OpenDirNoFollow(root)
	if err != nil {
		return fmt.Errorf("%s is a symlink or not a folder; busboy doesn't follow it", root)
	}
	defer core.CloseFD(rootfd)
	if b.RootIno != 0 && (rootID.Dev != b.RootDev || rootID.Ino != b.RootIno) {
		return fmt.Errorf("the holding folder %s was replaced since the item was held; not restoring", root)
	}
	var wantDir *core.ObjID
	if b.DirIno != 0 {
		d := core.DirObj(b.DirDev, b.DirIno)
		wantDir = &d
	}
	bfd, _, err := core.OpenDirAt(rootfd, b.ID, wantDir)
	if err != nil {
		if errors.Is(err, core.ErrObjectChanged) {
			return fmt.Errorf("batch folder %s was replaced since the item was held; not restoring", b.Dir)
		}
		if core.IsSymlinkErr(err) {
			return fmt.Errorf("%s is a symlink; busboy doesn't follow it", b.Dir)
		}
		return err
	}
	defer core.CloseFD(bfd)
	bID, _ := core.Fident(bfd)
	// The opened batch folder must still be the one at its holding path: a batch moved away or replaced meanwhile is refused.
	batchInPlace := func() bool {
		cur, err := core.StatAt(rootfd, b.ID)
		if err != nil || !cur.SameObject(bID) {
			return false
		}
		r, err := os.Lstat(root)
		if err != nil || r.Mode()&os.ModeSymlink != 0 {
			return false
		}
		rd, ri := core.StatID(r)
		return rd == rootID.Dev && ri == rootID.Ino
	}
	src, err := core.StatAt(bfd, base)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("held copy is missing: " + e.Held)
	} else if err != nil {
		return err
	}
	if e.Dev != 0 || e.Ino != 0 {
		if src.Dev != e.Dev || src.Ino != e.Ino {
			return fmt.Errorf("held copy %s was replaced since it was held; not restoring", e.Held)
		}
	}
	name := filepath.Base(e.Orig)
	pfd, err := openDestParent(e)
	if err != nil {
		return err
	}
	defer core.CloseFD(pfd)
	pID, _ := core.Fident(pfd)
	if _, err := core.StatAt(pfd, name); err == nil {
		return &core.ErrDestExists{Path: e.Orig}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Journal first: a crash between the move and the manifest update is
	// resolved by Recover.
	b.Items[idx].State = StateRestoring
	if err := writeManifestAt(bfd, b); err != nil {
		b.Items[idx].State = e.State
		return fmt.Errorf("could not write the restore journal: %w", err)
	}
	clearJournal := func() {
		b.Items[idx].State = e.State
		_ = writeManifestAt(bfd, b)
	}
	relock := func() {
		if e.Repo != "" {
			_, _ = g.Out(ctx, e.Repo, "worktree", "lock", "--reason", "busboy holding "+b.ID, e.Held)
		}
	}
	if restoreDestHook != nil {
		restoreDestHook(e.Orig)
	}
	if e.Repo != "" {
		_, _ = g.Out(ctx, e.Repo, "worktree", "unlock", e.Held)
	}
	core.Pause("restore.before-rename", e.Orig)
	if !batchInPlace() {
		relock()
		clearJournal()
		return fmt.Errorf("batch folder %s was moved or replaced while restoring; not restoring", b.Dir)
	}
	if err := core.RenameAtNoClobber(bfd, base, pfd, name); err != nil {
		relock()
		clearJournal()
		if errors.Is(err, os.ErrExist) {
			return &core.ErrDestExists{Path: e.Orig}
		}
		return err
	}
	core.Pause("restore.moved", e.Orig)
	// What arrived must be the held object, at the path it came from.
	back := func(why string) error {
		if err := core.RenameAtNoClobber(pfd, name, bfd, base); err != nil {
			// It could not go back: say exactly where it is.
			b.Items = append(b.Items[:idx:idx], b.Items[idx+1:]...)
			_ = writeManifestAt(bfd, b)
			where := e.Orig
			return &ErrRollbackFailed{Where: where, Msg: fmt.Sprintf("%s, and it could not be moved back to holding (%v); it is neither held nor restored: it is in the folder that was at %s", why, err, filepath.Dir(e.Orig))}
		}
		relock()
		clearJournal()
		return errors.New(why + "; kept in holding")
	}
	if got, err := core.StatAt(pfd, name); err != nil || !got.SameObject(src) {
		return back("the held copy was replaced right before it was put back")
	}
	if !batchInPlace() {
		return back("batch folder " + b.Dir + " was moved or replaced while restoring")
	}
	if again, err := openDestParentNoCreate(filepath.Dir(e.Orig)); err != nil {
		return back("a folder on the way to " + e.Orig + " changed while restoring")
	} else {
		now, _ := core.Fident(again)
		core.CloseFD(again)
		if !now.SameObject(pID) {
			return back("a folder on the way to " + e.Orig + " was moved or replaced while restoring")
		}
	}
	core.Pause("restore.after-rename", e.Orig)
	if restoreCrashHook != nil && restoreCrashHook("after-move", e.Orig) {
		return errSimulatedCrash
	}
	if e.Repo != "" {
		// The folder moved by itself; git learns its new place.
		if _, err := g.Out(ctx, e.Repo, "worktree", "repair", e.Orig); err != nil {
			if mv := core.RenameAtNoClobber(pfd, name, bfd, base); mv == nil {
				relock()
				clearJournal()
				return fmt.Errorf("git worktree repair failed, so it stays in holding: %w", err)
			}
			logEvent(map[string]any{"action": "warn", "batch": b.ID, "path": e.Orig, "why": "restored, but git worktree repair failed: " + err.Error()})
		}
	}
	b.Items = append(b.Items[:idx:idx], b.Items[idx+1:]...)
	if len(b.Items) == 0 {
		if err := core.UnlinkAt(bfd, ManifestName); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &ErrRecordAfterRestore{err}
		}
		if wantDir != nil {
			_ = core.RmdirAt(rootfd, b.ID, *wantDir) // only succeeds when empty
		} else if id, err := core.StatAt(rootfd, b.ID); err == nil {
			_ = core.RmdirAt(rootfd, b.ID, id)
		}
		return nil
	}
	if err := writeManifestAt(bfd, b); err != nil {
		return &ErrRecordAfterRestore{err}
	}
	return nil
}

// openDestParent opens the folder an item goes back into, from / down,
// never through a symlink, and checks each folder against the ancestry
// recorded when the item was held. A folder that is gone is made again by
// busboy itself, below the nearest one that is still the same folder.
func openDestParent(e Entry) (int, error) {
	parent := filepath.Dir(e.Orig)
	comps := pathPrefixes(parent)
	fd, rootID, err := core.OpenDirNoFollow("/")
	if err != nil {
		return -1, err
	}
	check := func(i int, id core.ObjID, p string) error {
		if len(e.Ancestry) == len(comps) && (e.Ancestry[i][0] != id.Dev || e.Ancestry[i][1] != id.Ino) {
			return fmt.Errorf("%s was replaced since the item was held; not restoring into it", p)
		}
		return nil
	}
	if err := check(0, rootID, "/"); err != nil {
		core.CloseFD(fd)
		return -1, err
	}
	for i := 1; i < len(comps); i++ {
		c := filepath.Base(comps[i])
		nfd, id, err := core.OpenDirAt(fd, c, nil)
		if errors.Is(err, os.ErrNotExist) {
			// Gone: make the rest, each a new folder of busboy's own.
			for j := i; j < len(comps); j++ {
				c := filepath.Base(comps[j])
				if err := core.MkdirAt(fd, c, 0o755); err != nil {
					core.CloseFD(fd)
					return -1, fmt.Errorf("%s changed while it was made; not restoring", comps[j])
				}
				nfd, _, err := core.OpenDirAt(fd, c, nil)
				core.CloseFD(fd)
				if err != nil {
					return -1, fmt.Errorf("%s changed while it was made; not restoring", comps[j])
				}
				fd = nfd
			}
			return fd, nil
		}
		core.CloseFD(fd)
		if err != nil {
			if core.IsSymlinkErr(err) {
				if comps[i] == parent {
					return -1, fmt.Errorf("%s is now a symlink (or not a folder); not restoring through it", parent)
				}
				return -1, fmt.Errorf("a folder above %s (%s) is now a symlink or not a folder; not restoring through it", e.Orig, comps[i])
			}
			return -1, err
		}
		if err := check(i, id, comps[i]); err != nil {
			core.CloseFD(nfd)
			return -1, err
		}
		fd = nfd
	}
	if e.ParentDev != 0 || e.ParentIno != 0 {
		if id, _ := core.Fident(fd); id.Dev != e.ParentDev || id.Ino != e.ParentIno {
			core.CloseFD(fd)
			return -1, fmt.Errorf("%s was replaced since the item was held; not restoring into it", parent)
		}
	}
	return fd, nil
}

// openDestParentNoCreate opens dir from / down without following symlinks.
func openDestParentNoCreate(dir string) (int, error) {
	fd, _, err := core.OpenDirNoFollow("/")
	if err != nil {
		return -1, err
	}
	for _, p := range pathPrefixes(dir)[1:] {
		nfd, _, err := core.OpenDirAt(fd, filepath.Base(p), nil)
		core.CloseFD(fd)
		if err != nil {
			return -1, err
		}
		fd = nfd
	}
	return fd, nil
}
