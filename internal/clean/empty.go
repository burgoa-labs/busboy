package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// emptyingPrefix marks a batch folder an empty already started deleting
// (an "interrupted delete" when that empty stopped partway).
const emptyingPrefix = ".emptying-"

// KeptItem is a held item a confirmed empty did not delete, with why.
type KeptItem struct {
	Batch string `json:"batch"`
	Path  string `json:"path"`
	Why   string `json:"why"`
}

// DeletedItem is one held item this run deleted for good.
type DeletedItem struct {
	Batch string `json:"batch"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Interrupted is a .emptying-<id> folder: a batch an empty started deleting
// and did not finish. Items and age come from its manifest. One whose
// manifest is gone is listed only when nothing is left inside it (an empty
// stopped between removing the manifest and the folder); one with files and
// no readable manifest is unreadable and never deleted.
type Interrupted struct {
	ID         string    `json:"id"`
	Dir        string    `json:"dir"`
	Created    time.Time `json:"created,omitempty"`
	AgeKnown   bool      `json:"age_known"`
	ItemsKnown bool      `json:"items_known"`
	Items      []Entry   `json:"items"`
}

// Bytes is the recorded size of the interrupted delete's items.
func (in Interrupted) Bytes() int64 {
	var n int64
	for _, e := range in.Items {
		n += e.Size
	}
	return n
}

// bookkeeping reports busboy's own files in a batch folder (the manifest and
// its half-written temp copies), which are not held items.
func bookkeeping(name string) bool {
	return name == ManifestName || name == ManifestName+".tmp" || strings.HasPrefix(name, "."+ManifestName+".tmp-")
}

// ListInterrupted lists the interrupted deletes in holding. A holding folder
// that can't be read is an error; an interrupted delete whose manifest can't
// be read or parsed while files are still inside is reported in an
// *ErrUnreadable (the readable ones are still returned).
func ListInterrupted() ([]Interrupted, error) {
	root := HoldingRoot()
	ents, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Interrupted
	var bad []Unreadable
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), emptyingPrefix) {
			continue
		}
		id := strings.TrimPrefix(e.Name(), emptyingPrefix)
		dir := filepath.Join(root, e.Name())
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			bad = append(bad, Unreadable{ID: e.Name(), Why: "not a plain folder (a symlink or a file); busboy never deletes through it"})
			continue
		}
		in := Interrupted{ID: id, Dir: dir, Items: []Entry{}}
		data, rerr := os.ReadFile(filepath.Join(dir, ManifestName))
		if rerr != nil {
			left, lerr := os.ReadDir(dir)
			if lerr != nil {
				bad = append(bad, Unreadable{ID: e.Name(), Why: lerr.Error()})
				continue
			}
			var names []string
			for _, x := range left {
				if !bookkeeping(x.Name()) {
					names = append(names, x.Name())
				}
			}
			if len(names) > 0 {
				bad = append(bad, Unreadable{ID: e.Name(), Why: fmt.Sprintf("the manifest is missing and %d %s inside can't be identified (%s); busboy never deletes what it can't identify, so check %s yourself",
					len(names), pluralItems(len(names)), strings.Join(firstN(names, 5), ", "), dir)})
				continue
			}
			out = append(out, in) // nothing left but the folder
			continue
		}
		b, perr := parseManifest(data)
		if perr != nil {
			bad = append(bad, Unreadable{ID: e.Name(), Why: "manifest is not valid (" + perr.Error() + "); busboy never deletes what it can't identify, so check " + dir + " yourself"})
			continue
		}
		in.Items, in.ItemsKnown = b.Items, true
		if in.Items == nil {
			in.Items = []Entry{}
		}
		if !b.Created.IsZero() {
			in.Created, in.AgeKnown = b.Created, true
		}
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(bad) > 0 {
		return out, &ErrUnreadable{Batches: bad}
	}
	return out, nil
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), "...")
	}
	return s
}

// EmptySelect is what empty was asked to delete.
type EmptySelect struct {
	IDs         []string      // named batch ids (held or interrupted)
	Older       time.Duration // --older; 0 = no age filter
	ExpiredDays int           // with Expired: holding_days
	Expired     bool          // --expired
	Now         time.Time
}

// EmptyPlan is the exact list empty shows and asks about. Only what is on
// it is deleted.
type EmptyPlan struct {
	Batches     []Batch       `json:"batches"`
	Interrupted []Interrupted `json:"interrupted"`
	Missing     []string      `json:"missing,omitempty"` // named ids that are neither
	// seen binds the list to what was on disk when it was built: the
	// identity (device, inode, type, size, mtime, ctime) of every batch
	// folder and held item shown. RunEmpty deletes only those objects.
	seen map[string]core.ObjID
}

// Bind records the identity of every folder and item on the plan as they
// are now (PlanEmpty does this; call it again only on a plan built by hand).
// Something missing now is never deleted later, even if it appears.
func (p *EmptyPlan) Bind() {
	p.seen = map[string]core.ObjID{}
	root := HoldingRoot()
	bind := func(name string, items []Entry) {
		dir := filepath.Join(root, name)
		id, err := core.Lident(dir)
		if err != nil || !id.IsDir() {
			return
		}
		p.seen["dir:"+name] = id
		for _, e := range items {
			base := filepath.Base(e.Held)
			if x, err := core.Lident(filepath.Join(dir, base)); err == nil {
				p.seen["item:"+e.Held] = x
			} else if x, err := core.Lident(filepath.Join(dir, deletingPrefix+base)); err == nil {
				// An empty stopped while deleting it: it is under its
				// private name, still bound to the manifest's record.
				p.seen["del:"+e.Held] = x
			}
		}
	}
	for _, b := range p.Batches {
		bind(b.ID, b.Items)
	}
	for _, in := range p.Interrupted {
		bind(emptyingPrefix+in.ID, in.Items)
	}
}

// deletingPrefix is the private name an item gets right before it is
// deleted, inside its own batch folder: the object under that name is
// checked again and is the only one deleted.
const deletingPrefix = ".del-"

// Empty reports whether the plan deletes nothing.
func (p EmptyPlan) Empty() bool { return len(p.Batches) == 0 && len(p.Interrupted) == 0 }

// Bytes is the plan's recorded size.
func (p EmptyPlan) Bytes() int64 {
	var n int64
	for _, b := range p.Batches {
		n += b.Bytes()
	}
	for _, in := range p.Interrupted {
		n += in.Bytes()
	}
	return n
}

// PlanEmpty picks what empty would delete. Named ids select only those
// ids. --older and --expired select an interrupted delete only when its
// manifest gives an age that matches; one of unknown age is selected only by
// its id or by plain empty with no filter.
func PlanEmpty(bs []Batch, ints []Interrupted, s EmptySelect) EmptyPlan {
	if s.Now.IsZero() {
		s.Now = time.Now()
	}
	p := EmptyPlan{Batches: []Batch{}, Interrupted: []Interrupted{}}
	want := map[string]bool{}
	for _, id := range s.IDs {
		want[id] = true
	}
	found := map[string]bool{}
	ageOK := func(created time.Time) bool {
		if s.Older > 0 && s.Now.Sub(created) < s.Older {
			return false
		}
		if s.Expired && (s.ExpiredDays <= 0 || s.Now.Before(created.Add(time.Duration(s.ExpiredDays)*24*time.Hour))) {
			return false
		}
		return true
	}
	filtered := s.Older > 0 || s.Expired
	for _, b := range bs {
		if len(want) > 0 {
			if !want[b.ID] {
				continue
			}
			found[b.ID] = true
		}
		if ageOK(b.Created) {
			p.Batches = append(p.Batches, b)
		}
	}
	for _, in := range ints {
		if len(want) > 0 {
			if !want[in.ID] {
				continue
			}
			found[in.ID] = true
		}
		if !in.AgeKnown {
			if len(want) > 0 || !filtered {
				p.Interrupted = append(p.Interrupted, in)
			}
			continue
		}
		if ageOK(in.Created) {
			p.Interrupted = append(p.Interrupted, in)
		}
	}
	for _, id := range s.IDs {
		if !found[id] {
			p.Missing = append(p.Missing, id)
		}
	}
	p.Bind()
	return p
}

// EmptyResult is exactly what a confirmed empty did, as it happened.
type EmptyResult struct {
	Freed    int64         `json:"bytes"`                // bytes this run deleted
	Deleted  []string      `json:"deleted"`              // batches now completely gone
	Partial  []string      `json:"partial"`              // batches with some items deleted and some kept
	Kept     []KeptItem    `json:"kept"`                 // confirmed items not deleted, with why
	Gone     []KeptItem    `json:"already_gone"`         // items already missing (not counted)
	Finished []string      `json:"finished_interrupted"` // interrupted deletes now completely gone
	Items    []DeletedItem `json:"deleted_items"`        // every item this run deleted
}

func newEmptyResult() EmptyResult {
	return EmptyResult{Deleted: []string{}, Partial: []string{}, Kept: []KeptItem{}, Gone: []KeptItem{}, Finished: []string{}, Items: []DeletedItem{}}
}

// RunEmpty permanently deletes exactly the confirmed plan. The caller holds
// the holding lock (Lock) from before the plan was built until this returns,
// so no other busboy can add to the plan after it was shown. careful (empty
// --expired) keeps a held worktree with uncommitted or untracked changes.
//
// Every folder and item is bound to the identity it had when the list was
// built (EmptyPlan.Bind) through its removal: the holding root
// and each batch folder are opened without following symlinks and checked;
// each item is checked, renamed to a private name inside its own batch
// folder, checked again under that name, and only then deleted through the
// folder's descriptor. A changed, replaced or new object is kept and
// reported; the batch stays as an interrupted delete for a later confirmed
// empty. An item another program removed first is "already gone", never
// counted. Unidentified contents are never deleted.
func RunEmpty(ctx context.Context, r core.Runner, p EmptyPlan, careful bool) (EmptyResult, error) {
	res := newEmptyResult()
	if r == nil {
		r = core.RealRunner{}
	}
	if p.seen == nil {
		p.Bind()
	}
	g := core.Git{R: r}
	root := HoldingRoot()
	rootfd, _, err := core.OpenDirNoFollow(root)
	if err != nil {
		if p.Empty() {
			return res, nil
		}
		return res, fmt.Errorf("refusing to delete: %s can't be opened as a plain folder (a symlink?): %w", root, err)
	}
	defer core.CloseFD(rootfd)
	var firstErr error
	note := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	for _, b := range p.Batches {
		if err := emptyOne(ctx, g, rootfd, &p, b.ID, b.Items, false, careful, &res); err != nil {
			note(err)
		}
	}
	for _, in := range p.Interrupted {
		if !in.ItemsKnown {
			if err := emptyBareFolder(rootfd, &p, in.ID, &res); err != nil {
				note(err)
			}
			continue
		}
		if err := emptyOne(ctx, g, rootfd, &p, in.ID, in.Items, true, careful, &res); err != nil {
			note(err)
		}
	}
	return res, firstErr
}

// emptyBareFolder removes an interrupted delete that had no manifest and
// nothing inside when the list was built. Only busboy's own bookkeeping
// files may be removed with it; anything else is kept.
func emptyBareFolder(rootfd int, p *EmptyPlan, id string, res *EmptyResult) error {
	name := emptyingPrefix + id
	want, ok := p.seen["dir:"+name]
	keepAll := func(why string) error {
		res.Kept = append(res.Kept, KeptItem{Batch: id, Why: why})
		return fmt.Errorf("interrupted delete %s: %s", id, why)
	}
	if !ok {
		return keepAll("the folder was not there when the list was shown; nothing deleted")
	}
	dfd, _, err := core.OpenDirAt(rootfd, name, &want)
	if err != nil {
		return keepAll("the folder changed since the list was shown (gone, replaced or a symlink); nothing deleted")
	}
	names, err := core.NamesAt(dfd)
	if err != nil {
		core.CloseFD(dfd)
		return keepAll("can't list the folder: " + err.Error())
	}
	for _, n := range names {
		if !bookkeeping(n) {
			core.CloseFD(dfd)
			return keepAll("files appeared in it after the list was shown (" + n + "); busboy never deletes what it can't identify")
		}
	}
	for _, n := range names {
		_ = core.UnlinkAt(dfd, n)
	}
	core.CloseFD(dfd)
	if err := core.RmdirAt(rootfd, name, want); err != nil {
		return keepAll("could not remove the folder: " + err.Error())
	}
	res.Finished = append(res.Finished, id)
	logEvent(map[string]any{"action": "empty_finish", "batch": id, "bytes": 0, "items": 0, "per_item": true, "via": Via()})
	return nil
}

// emptyOne deletes one batch on the plan: held (root/<id>) or interrupted
// (root/.emptying-<id>).
func emptyOne(ctx context.Context, g core.Git, rootfd int, p *EmptyPlan, id string, items []Entry, fromInterrupted, careful bool, res *EmptyResult) error {
	if !ValidBatchID(id) {
		return fmt.Errorf("refusing to delete %q: not a batch id", id)
	}
	name := id
	if fromInterrupted {
		name = emptyingPrefix + id
	}
	trash := emptyingPrefix + id
	keepBatch := func(why string) error {
		res.Kept = append(res.Kept, KeptItem{Batch: id, Why: why})
		return fmt.Errorf("batch %s: %s", id, why)
	}
	want, ok := p.seen["dir:"+name]
	if !ok {
		return keepBatch("the batch folder was not there when the list was shown; nothing deleted")
	}
	bfd, _, err := core.OpenDirAt(rootfd, name, &want)
	if err != nil {
		return keepBatch("the batch folder changed since the list was shown (gone, replaced or not a plain folder); nothing deleted")
	}
	if !fromInterrupted {
		if _, err := core.StatAt(rootfd, trash); err == nil {
			core.CloseFD(bfd)
			return keepBatch("an interrupted delete with the same id is in holding; nothing deleted")
		}
	}
	type todo struct {
		e       Entry
		name    string // the name it has now inside the batch folder
		id      core.ObjID
		private bool // already under its private name (an empty stopped while deleting it)
	}
	var list []todo
	var kept []Entry
	stayInterrupted := false
	keep := func(e Entry, why string, changed bool) {
		kept = append(kept, e)
		res.Kept = append(res.Kept, KeptItem{Batch: id, Path: e.Orig, Why: why})
		if changed {
			stayInterrupted = true
		}
	}
	// Check every item against the list first.
	for _, e := range items {
		base := filepath.Base(e.Held)
		if filepath.Base(filepath.Dir(e.Held)) != id || base == "." || base == ".." || base == "/" || bookkeeping(base) || strings.HasPrefix(base, ".") {
			keep(e, "the recorded held path is not inside its own batch folder; not deleting", true)
			continue
		}
		cur, err := core.StatAt(bfd, base)
		if errors.Is(err, os.ErrNotExist) {
			if sd, ok := p.seen["del:"+e.Held]; ok {
				if c2, err2 := core.StatAt(bfd, deletingPrefix+base); err2 == nil && c2.SameObject(sd) && (e.Ino == 0 || (c2.Dev == e.Dev && c2.Ino == e.Ino)) {
					list = append(list, todo{e, deletingPrefix + base, sd, true})
					continue
				}
			}
			res.Gone = append(res.Gone, KeptItem{Batch: id, Path: e.Orig, Why: "already gone"})
			logEvent(map[string]any{"action": "empty_gone", "batch": id, "path": e.Orig, "via": Via()})
			if e.Repo != "" {
				_, _ = g.Out(ctx, e.Repo, "worktree", "unlock", e.Held)
				_, _ = g.Out(ctx, e.Repo, "worktree", "prune")
			}
			continue
		}
		if err != nil {
			keep(e, "can't check it: "+err.Error(), true)
			continue
		}
		seen, ok := p.seen["item:"+e.Held]
		switch {
		case !ok:
			keep(e, "it appeared after the list was shown; not deleting", true)
			continue
		case !cur.Unchanged(seen):
			keep(e, "changed since the list was shown (not the same file or folder, or modified); not deleting", true)
			continue
		case e.Ino != 0 && (cur.Dev != e.Dev || cur.Ino != e.Ino):
			keep(e, "replaced since it was held (not the same file or folder); not deleting", true)
			continue
		case e.Ino == 0 && cur.IsSymlink():
			keep(e, "is a symlink now; not deleting", true)
			continue
		}
		list = append(list, todo{e, base, cur, false})
	}
	core.CloseFD(bfd)
	// empty --expired keeps a held worktree that has changes git would
	// lose; the batch then stays a normal batch so undo still sees it.
	var rest []todo
	for _, t := range list {
		if t.e.Repo != "" && careful && !fromInterrupted && !t.private {
			if out, err := g.Raw(ctx, t.e.Held, "status", "--porcelain"); err != nil || strings.TrimSpace(out) != "" {
				why := "worktree changed while held (uncommitted or untracked files); kept in holding"
				if err != nil {
					why = "can't check the held worktree (" + err.Error() + "); kept in holding"
				}
				keep(t.e, why, false)
				logEvent(map[string]any{"action": "warn", "batch": id, "path": t.e.Held, "why": "expired but changed while held"})
				continue
			}
		}
		rest = append(rest, t)
	}
	cur := name
	inTrash := fromInterrupted
	if len(rest) > 0 && !fromInterrupted {
		// The rest is deleted from the renamed folder, so a kill partway
		// leaves an interrupted delete (.emptying-<id>), never a batch that
		// lists items that are gone.
		core.Pause("empty.before-batch-rename", filepath.Join(HoldingRoot(), id))
		if err := core.RenameAtNoClobber(rootfd, name, rootfd, trash); err != nil {
			for _, t := range rest {
				keep(t.e, "could not start deleting: "+err.Error(), false)
			}
			return finishOne(rootfd, id, cur, want, false, fromInterrupted, kept, stayInterrupted, res, err)
		}
		if after, err := core.StatAt(rootfd, trash); err != nil || !after.SameObject(want) {
			// Something else was put in the batch's place right before the
			// rename: put it back and delete nothing.
			_ = core.RenameAtNoClobber(rootfd, trash, rootfd, name)
			return keepBatch("the batch folder was replaced while deleting started; nothing deleted")
		}
		cur, inTrash = trash, true
	}
	if len(rest) == 0 {
		return finishOne(rootfd, id, cur, want, inTrash, fromInterrupted, kept, stayInterrupted, res, nil)
	}
	tfd, _, err := core.OpenDirAt(rootfd, cur, &want)
	if err != nil {
		for _, t := range rest {
			keep(t.e, "the batch folder changed while deleting: "+err.Error(), true)
		}
		return finishOne(rootfd, id, cur, want, inTrash, fromInterrupted, kept, true, res, err)
	}
	var delErr error
	for _, t := range rest {
		if t.e.Repo != "" {
			_, _ = g.Out(ctx, t.e.Repo, "worktree", "unlock", t.e.Held)
		}
		base := filepath.Base(t.e.Held)
		priv := t.name
		if !t.private {
			core.Pause("empty.before-item", t.e.Orig)
			priv = deletingPrefix + base
			if err := core.RenameAtNoClobber(tfd, base, tfd, priv); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					// Another program removed it after the check: not ours.
					res.Gone = append(res.Gone, KeptItem{Batch: id, Path: t.e.Orig, Why: "already gone (removed by something else while deleting)"})
					logEvent(map[string]any{"action": "empty_gone", "batch": id, "path": t.e.Orig, "via": Via()})
					continue
				}
				keep(t.e, "delete failed: "+err.Error(), true)
				if delErr == nil {
					delErr = err
				}
				continue
			}
			if got, err := core.StatAt(tfd, priv); err != nil || !got.SameObject(t.id) {
				_ = core.RenameAtNoClobber(tfd, priv, tfd, base)
				keep(t.e, "replaced while deleting (not the same file or folder); not deleting", true)
				continue
			}
		}
		freed, err := core.RemoveTreeAt(tfd, priv, t.id)
		if err != nil {
			if _, serr := core.StatAt(tfd, priv); errors.Is(serr, os.ErrNotExist) && freed == 0 {
				res.Gone = append(res.Gone, KeptItem{Batch: id, Path: t.e.Orig, Why: "already gone (removed by something else while deleting)"})
				logEvent(map[string]any{"action": "empty_gone", "batch": id, "path": t.e.Orig, "via": Via()})
				continue
			}
			_ = core.RenameAtNoClobber(tfd, priv, tfd, base)
			why := "delete failed: " + err.Error()
			if freed > 0 {
				why += fmt.Sprintf(" (part of it, %d bytes, was deleted)", freed)
			}
			keep(t.e, why, true)
			if delErr == nil {
				delErr = err
			}
			continue
		}
		if t.e.Repo != "" {
			_, _ = g.Out(ctx, t.e.Repo, "worktree", "prune")
		}
		deleted(res, id, t.e, freed)
	}
	core.CloseFD(tfd)
	return finishOne(rootfd, id, cur, want, inTrash, fromInterrupted, kept, stayInterrupted, res, delErr)
}

func deleted(res *EmptyResult, batch string, e Entry, freed int64) {
	res.Freed += freed
	res.Items = append(res.Items, DeletedItem{Batch: batch, Path: e.Orig, Bytes: freed})
	logEvent(map[string]any{"action": "empty_item", "batch": batch, "path": e.Orig, "bytes": freed, "category": e.Category, "verdict": e.Verdict, "via": Via()})
}

// finishOne records what is left of one batch: gone completely, kept as a
// normal batch (only worktrees that changed while held), or left as an
// interrupted delete (an item changed, was replaced, failed to delete, or the
// folder holds files busboy did not record). The manifest is removed only
// once nothing but the manifest is left, so files busboy did not record
// never lose their record and are never deleted by a later empty.
func finishOne(rootfd int, id, cur string, want core.ObjID, inTrash, fromInterrupted bool, kept []Entry, stayInterrupted bool, res *EmptyResult, err error) error {
	var bytes int64
	n := 0
	for _, it := range res.Items {
		if it.Batch == id {
			bytes += it.Bytes
			n++
		}
	}
	dfd, _, oerr := core.OpenDirAt(rootfd, cur, &want)
	if oerr != nil {
		if n > 0 {
			res.Partial = append(res.Partial, id)
			logEvent(map[string]any{"action": "empty_partial", "batch": id, "bytes": bytes, "items": n, "per_item": true, "via": Via()})
		}
		res.Kept = append(res.Kept, KeptItem{Batch: id, Why: "the batch folder changed while deleting; its record could not be updated: " + oerr.Error()})
		if err == nil {
			err = oerr
		}
		return err
	}
	defer core.CloseFD(dfd)
	keptNames := map[string]bool{}
	for _, e := range kept {
		keptNames[filepath.Base(e.Held)] = true
	}
	names, lerr := core.NamesAt(dfd)
	var extra []string
	for _, nm := range names {
		if bookkeeping(nm) || keptNames[nm] {
			continue
		}
		extra = append(extra, nm)
	}
	if lerr != nil {
		extra = append(extra, "(the folder could not be listed: "+lerr.Error()+")")
	}
	if len(kept) == 0 && err == nil && len(extra) == 0 {
		for _, nm := range names {
			_ = core.UnlinkAt(dfd, nm)
		}
		if rerr := core.RmdirAt(rootfd, cur, want); rerr != nil {
			err = rerr
			extra = append(extra, "(the folder could not be removed: "+rerr.Error()+")")
		} else {
			if fromInterrupted {
				res.Finished = append(res.Finished, id)
				logEvent(map[string]any{"action": "empty_finish", "batch": id, "bytes": bytes, "items": n, "per_item": true, "via": Via()})
			} else {
				res.Deleted = append(res.Deleted, id)
				logEvent(map[string]any{"action": "empty", "batch": id, "bytes": bytes, "items": n, "per_item": true, "via": Via()})
			}
			return nil
		}
	}
	if len(extra) > 0 {
		stayInterrupted = true
		res.Kept = append(res.Kept, KeptItem{Batch: id, Why: "the batch folder holds files busboy did not record (" + strings.Join(firstN(extra, 5), ", ") + "); they are not deleted and stay in holding: check " + filepath.Join(HoldingRoot(), cur) + " yourself"})
		if err == nil {
			err = fmt.Errorf("batch %s: the folder holds files busboy did not record; not deleted", id)
		}
	}
	if n > 0 {
		res.Partial = append(res.Partial, id)
	}
	if n > 0 || len(kept) > 0 || len(extra) > 0 {
		logEvent(map[string]any{"action": "empty_partial", "batch": id, "bytes": bytes, "items": n, "per_item": true, "via": Via()})
	}
	b := &Batch{ID: id, Items: kept}
	if b.Items == nil {
		b.Items = []Entry{}
	}
	if data, rerr := core.ReadFileAt(dfd, ManifestName); rerr == nil {
		if old, perr := parseManifest(data); perr == nil {
			b.Created = old.Created
		}
	}
	b.Dir = filepath.Join(HoldingRoot(), id)
	if werr := writeManifestAt(dfd, b); werr != nil && err == nil {
		err = fmt.Errorf("batch %s: could not update its record: %w", id, werr)
	}
	switch {
	case stayInterrupted && !inTrash:
		// A changed or replaced item: the batch stays as an interrupted
		// delete for a later confirmed empty, never a batch that
		// undo would put back.
		_ = core.RenameAtNoClobber(rootfd, cur, rootfd, emptyingPrefix+id)
	case inTrash && !stayInterrupted && !fromInterrupted:
		// Only worktrees that changed while held are left: a normal batch
		// again, so undo and restore still see them.
		_ = core.RenameAtNoClobber(rootfd, cur, rootfd, id)
	}
	if err == nil {
		err = fmt.Errorf("%d %s in batch %s not deleted", len(kept), pluralItems(len(kept)), id)
	}
	return err
}

func pluralItems(n int) string {
	if n == 1 {
		return "item"
	}
	return "items"
}
