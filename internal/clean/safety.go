package clean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// ---------- lock ----------

// ErrLocked means another busboy process is moving or deleting right now.
var ErrLocked = errors.New("another busboy is working (moving, deleting or restoring files); try again when it finishes")

// LockPath is ~/.busboy/lock.
func LockPath() string { return filepath.Join(Dir(), "lock") }

// Lock takes ~/.busboy/lock with flock. The kernel releases it when the
// process exits, so a crash never leaves a stale lock. Only one clean,
// restore, empty or recovery runs at a time.
func Lock() (func(), error) {
	held.Lock()
	on := held.on
	held.Unlock()
	if on { // this process already holds it for an open prompt (Hold)
		return func() {}, nil
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(LockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// held is set while Hold keeps the lock for an open prompt.
var held struct {
	sync.Mutex
	on bool
}

// Hold takes the lock for a prompt that stays open. Until release, Lock
// calls in this process share it instead of failing, so the action the prompt
// confirms runs under the same lock the prompt took, with no gap between them.
func Hold() (release func(), err error) {
	unlock, err := Lock()
	if err != nil {
		return nil, err
	}
	held.Lock()
	held.on = true
	held.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			held.Lock()
			held.on = false
			held.Unlock()
			unlock()
		})
	}, nil
}

// StateLockPath is ~/.busboy/state.lock.
func StateLockPath() string { return filepath.Join(Dir(), "state.lock") }

// WithStateLock runs f while holding ~/.busboy/state.lock (blocking flock), for
// read-modify-write of small state files (protected.json, settings.json). It is
// separate from Lock so a protect never fails because a clean is running.
func WithStateLock(f func() error) error {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	fh, err := os.OpenFile(StateLockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer fh.Close()
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(fh.Fd()), syscall.LOCK_UN)
	return f()
}

// ---------- crash injection (tests only) ----------

var errSimulatedCrash = errors.New("simulated crash")

// crashHook, when set by a test, can stop Execute at "before-move" or
// "after-move" as if the process died there.
var crashHook func(stage, path string) bool

// ---------- rescue bundles ----------

// RescueRoot is ~/.busboy/rescue. busboy never deletes anything in it.
func RescueRoot() string { return filepath.Join(Dir(), "rescue") }

func hasGitTop(p string) bool {
	_, err := os.Lstat(filepath.Join(p, ".git"))
	return err == nil
}

// rescue saves what exists only in this checkout before it moves: a verified
// git bundle of commits that are on no remote, a patch of uncommitted changes
// to tracked files, and the list of untracked files (those move with the
// folder). Any failure means the item is not moved.
func rescue(ctx context.Context, g core.Git, wt, dir, name string) ([]string, error) {
	unique, err := g.UniqueCommits(ctx, wt, "HEAD")
	if err != nil {
		if _, herr := g.Out(ctx, wt, "rev-parse", "--verify", "-q", "HEAD"); herr == nil {
			return nil, fmt.Errorf("listing unpushed commits: %w", err)
		}
		unique = nil // unborn HEAD: no commits to bundle
	}
	status, err := g.Raw(ctx, wt, "status", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	dirty := strings.TrimSpace(status) != ""
	if len(unique) == 0 && !dirty {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var files []string
	if len(unique) > 0 {
		bundle := filepath.Join(dir, name+".bundle")
		if _, err := g.Out(ctx, wt, "bundle", "create", bundle, "HEAD", "--not", "--remotes"); err != nil {
			return files, fmt.Errorf("git bundle create: %w", err)
		}
		if _, err := g.Out(ctx, wt, "bundle", "verify", bundle); err != nil {
			return files, fmt.Errorf("git bundle verify: %w", err)
		}
		files = append(files, bundle)
	}
	if dirty {
		diff, err := g.Raw(ctx, wt, "diff", "--binary", "HEAD")
		if err != nil {
			return files, fmt.Errorf("git diff: %w", err)
		}
		if diff != "" {
			p := filepath.Join(dir, name+".patch")
			if err := os.WriteFile(p, []byte(diff), 0o600); err != nil {
				return files, err
			}
			files = append(files, p)
		}
		untracked, err := g.Raw(ctx, wt, "ls-files", "--others", "--exclude-standard")
		if err != nil {
			return files, fmt.Errorf("git ls-files: %w", err)
		}
		if strings.TrimSpace(untracked) != "" {
			p := filepath.Join(dir, name+".untracked.txt")
			body := "Untracked files in " + wt + " (not in git). They moved with the folder into holding:\n" + untracked
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				return files, err
			}
			files = append(files, p)
		}
	}
	return files, nil
}

// ---------- crash recovery ----------

// Recovery is one thing Recover fixed or flagged.
type Recovery struct {
	Batch  string `json:"batch"`
	Path   string `json:"path,omitempty"`
	Action string `json:"action"` // finished, rolled_back, removed_empty_batch, cleaned_temp, needs_attention
	Why    string `json:"why"`
}

// needsRecovery is a cheap, lock-free look for leftovers of an interrupted run.
func needsRecovery(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ManifestName+".tmp")); err == nil {
		return true
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "."+ManifestName+".tmp-*")); len(m) > 0 {
		return true
	}
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return true
	}
	compact := strings.ReplaceAll(string(data), `": "`, `":"`)
	return strings.Contains(compact, `"state":"`+StateMoving+`"`) || strings.Contains(compact, `"state":"`+StateRestoring+`"`)
}

// Recover resolves holding batches left half-done by a crash or kill:
// a "moving" entry whose folder is in holding is finished (and its worktree
// locked); one whose folder never left is rolled back; a batch folder with
// no manifest and nothing inside is removed. Anything ambiguous is left alone
// and reported. It does nothing while another busboy holds the lock.
func Recover(ctx context.Context, r core.Runner) ([]Recovery, error) {
	root := HoldingRoot()
	ents, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	var out []Recovery
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), emptyingPrefix) {
			out = append(out, Recovery{Batch: strings.TrimPrefix(e.Name(), emptyingPrefix), Action: "interrupted_empty",
				Why: "an interrupted empty left this batch half deleted; run busboy empty to finish deleting it"})
			continue
		}
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && needsRecovery(filepath.Join(root, e.Name())) {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	if len(dirs) == 0 {
		return out, nil
	}
	unlock, err := Lock()
	if errors.Is(err, ErrLocked) {
		return nil, nil // a clean is running; its journal is live
	}
	if err != nil {
		return nil, err
	}
	defer unlock()
	if r == nil {
		r = core.RealRunner{}
	}
	g := core.Git{R: r}
	failed := false
	for _, dir := range dirs {
		id := filepath.Base(dir)
		tmps, _ := filepath.Glob(filepath.Join(dir, "."+ManifestName+".tmp-*"))
		for _, tmp := range tmps {
			if rerr := os.Remove(tmp); rerr != nil {
				failed = true
				out = append(out, Recovery{Batch: id, Action: "failed", Why: "could not remove a half-written manifest: " + rerr.Error()})
			} else {
				out = append(out, Recovery{Batch: id, Action: "cleaned_temp", Why: "removed a half-written manifest; the last complete one is kept"})
			}
		}
		tmp := filepath.Join(dir, ManifestName+".tmp")
		if _, err := os.Lstat(tmp); err == nil {
			if rerr := os.Remove(tmp); rerr != nil {
				failed = true
				out = append(out, Recovery{Batch: id, Action: "failed", Why: "could not remove a half-written manifest: " + rerr.Error()})
			} else {
				out = append(out, Recovery{Batch: id, Action: "cleaned_temp", Why: "removed a half-written manifest; the last complete one is kept"})
			}
		}
		data, err := os.ReadFile(filepath.Join(dir, ManifestName))
		if err != nil {
			left, lerr := os.ReadDir(dir)
			switch {
			case lerr != nil:
				failed = true
				out = append(out, Recovery{Batch: id, Action: "failed", Why: "can't read the holding folder: " + lerr.Error()})
			case len(left) == 0:
				if rerr := os.Remove(dir); rerr != nil && !os.IsNotExist(rerr) {
					failed = true
					out = append(out, Recovery{Batch: id, Action: "failed", Why: "could not remove an empty holding folder an interrupted run left: " + rerr.Error()})
				} else {
					out = append(out, Recovery{Batch: id, Action: "removed_empty_batch", Why: "an interrupted run left an empty holding folder"})
				}
			default:
				out = append(out, Recovery{Batch: id, Action: "needs_attention", Why: "holding folder has files but no manifest; left as is: " + dir})
			}
			continue
		}
		b, err := parseManifest(data)
		if err != nil {
			out = append(out, Recovery{Batch: id, Action: "needs_attention", Why: "manifest is unreadable; left as is: " + err.Error()})
			continue
		}
		b.ID, b.Dir = id, dir
		var keep []Entry
		changed := false
		for _, e := range b.Items {
			if e.State == StateRestoring {
				// A restore was interrupted. Back at its path (the same
				// object, by device and inode): drop it from the batch.
				// Still in holding: it stays held.
				_, herr := os.Lstat(e.Held)
				_, oerr := os.Lstat(e.Orig)
				switch {
				case os.IsNotExist(herr) && oerr == nil && e.Ino != 0 && !sameIdentity(e.Orig, e.Dev, e.Ino):
					keep = append(keep, e)
					failed = true
					out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "failed", Why: "the held copy is gone and something else (not the held item) is at the original path; the journal entry is kept: check " + e.Orig})
				case os.IsNotExist(herr) && oerr == nil:
					if e.Repo != "" {
						if _, err := g.Out(ctx, e.Repo, "worktree", "repair", e.Orig); err != nil {
							// The journal entry is kept so the repair is tried
							// again; the item is back at its path, so
							// holding listings never count it as held.
							keep = append(keep, e)
							failed = true
							out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "failed", Why: "it is back at its original path, but git worktree repair failed; the journal entry is kept so the next run tries again: " + err.Error()})
							continue
						}
					}
					changed = true
					out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "restore_finished", Why: "the restore had finished before the interruption; it is back at its original path"})
					logEvent(map[string]any{"action": "restore", "batch": b.ID, "path": e.Orig, "held": e.Held, "bytes": e.Size, "category": e.Category, "verdict": e.Verdict, "via": "recover"})
				case herr == nil && os.IsNotExist(oerr):
					if e.Repo != "" {
						if _, err := g.Out(ctx, e.Repo, "worktree", "lock", "--reason", "busboy holding "+b.ID, e.Held); err != nil {
							// Still held and restorable; the lock only
							// stops git from pruning it.
							logEvent(map[string]any{"action": "warn", "batch": b.ID, "path": e.Held, "why": "recovery could not lock the held worktree: " + err.Error()})
						}
					}
					e.State = ""
					keep = append(keep, e)
					changed = true
					out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "restore_rolled_back", Why: "the restore never happened; it is still in holding"})
				case herr == nil && oerr == nil:
					keep = append(keep, e)
					out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "needs_attention", Why: "something exists both at the original path and in holding (" + e.Held + "); nothing changed, check both"})
				default:
					keep = append(keep, e)
					out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "needs_attention", Why: "missing from both the original path and holding; the manifest entry is kept"})
				}
				continue
			}
			if e.State != StateMoving {
				keep = append(keep, e)
				continue
			}
			_, herr := os.Lstat(e.Held)
			_, oerr := os.Lstat(e.Orig)
			fp := e.Fingerprint
			switch {
			case herr == nil && os.IsNotExist(oerr) && fp.Ino != 0 && !sameIdentity(e.Held, fp.Dev, fp.Ino):
				keep = append(keep, e)
				failed = true
				out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "failed", Why: "what is in holding at " + e.Held + " is not the item that was moving; the journal entry is kept"})
			case herr == nil && os.IsNotExist(oerr):
				if e.Repo != "" {
					if _, err := g.Out(ctx, e.Repo, "worktree", "repair", e.Held); err != nil {
						keep = append(keep, e)
						failed = true
						out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "failed", Why: "the move finished but git worktree repair failed; the journal entry is kept: " + err.Error()})
						continue
					}
					if _, err := g.Out(ctx, e.Repo, "worktree", "lock", "--reason", "busboy holding "+b.ID, e.Held); err != nil {
						logEvent(map[string]any{"action": "warn", "batch": b.ID, "path": e.Held, "why": "recovery could not lock the held worktree: " + err.Error()})
					}
				}
				e.Dev, e.Ino, _ = Identity(e.Held)
				e.State = ""
				keep = append(keep, e)
				changed = true
				out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "finished", Why: "the move had finished before the interruption; it is in holding now (undo with bb undo)"})
				logEvent(map[string]any{"action": "move", "batch": b.ID, "path": e.Orig, "held": e.Held, "bytes": e.Size, "kind": e.Kind, "category": e.Category, "verdict": e.Verdict, "via": "recover"})
			case os.IsNotExist(herr) && oerr == nil:
				if e.Repo != "" {
					if _, err := g.Out(ctx, e.Repo, "worktree", "repair", e.Orig); err != nil {
						keep = append(keep, e)
						failed = true
						out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "failed", Why: "the move never happened but git worktree repair failed; the journal entry is kept: " + err.Error()})
						continue
					}
				}
				changed = true
				out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "rolled_back", Why: "the move never happened; it is still at its original path"})
				logEvent(map[string]any{"action": "recover_rollback", "batch": b.ID, "path": e.Orig})
			case herr == nil && oerr == nil:
				keep = append(keep, e)
				out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "needs_attention", Why: "something exists both at the original path and in holding (" + e.Held + "); nothing changed, check both"})
			default:
				keep = append(keep, e)
				out = append(out, Recovery{Batch: id, Path: e.Orig, Action: "needs_attention", Why: "missing from both the original path and holding; the manifest entry is kept"})
			}
		}
		if !changed {
			continue
		}
		b.Items = keep
		if len(keep) == 0 {
			if err := os.Remove(filepath.Join(dir, ManifestName)); err != nil && !os.IsNotExist(err) {
				failed = true
				out = append(out, Recovery{Batch: id, Action: "failed", Why: "could not remove the finished batch record: " + err.Error()})
				continue
			}
			_ = os.Remove(dir) // only succeeds when empty; a folder with other files stays
			continue
		}
		if err := writeManifest(&b); err != nil {
			// The repairs above are not recorded: say so, never claim them.
			for i := range out {
				if out[i].Batch == id && out[i].Action != "failed" && out[i].Action != "needs_attention" && out[i].Action != "cleaned_temp" {
					out[i].Action, out[i].Why = "failed", "could not record the repair ("+err.Error()+"): "+out[i].Why
				}
			}
			failed = true
			continue
		}
	}
	for _, rc := range out {
		logEvent(map[string]any{"action": "recover", "batch": rc.Batch, "path": rc.Path, "result": rc.Action, "why": rc.Why})
	}
	if failed {
		return out, ErrRecoveryFailed
	}
	return out, nil
}

// sameIdentity reports whether path is the object dev/ino (never following
// a final symlink).
func sameIdentity(path string, dev, ino uint64) bool {
	d, i, ok := Identity(path)
	return ok && d == dev && i == ino
}

// ErrRecoveryFailed: a repair step failed; its journal entry is kept.
var ErrRecoveryFailed = errors.New("a crash-recovery step failed; its journal entry is kept")

// ---------- holding expiry ----------

// DefaultHoldingDays is how long a batch stays in holding before it counts as expired.
const DefaultHoldingDays = 14

// ExpiresAt is when the batch expires; zero when days <= 0 (never).
func (b Batch) ExpiresAt(days int) time.Time {
	if days <= 0 {
		return time.Time{}
	}
	return b.Created.Add(time.Duration(days) * 24 * time.Hour)
}

// Expired returns the batches at least days old. days <= 0 means nothing expires.
func Expired(bs []Batch, days int, now time.Time) []Batch {
	if days <= 0 {
		return nil
	}
	var out []Batch
	for _, b := range bs {
		if !now.Before(b.ExpiresAt(days)) {
			out = append(out, b)
		}
	}
	return out
}
