// Package guard decides which scan items are protected ("in use"): pinned by
// the user, inside a project with an open dev session, or inside a project
// with git commits or file changes in the last N days.
package guard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// DefaultDays is the recent-activity window.
const DefaultDays = 14

// Pin is one manually protected path.
type Pin struct {
	Path  string    `json:"path"`
	Added time.Time `json:"added"`
}

func pinsPath() string { return filepath.Join(clean.Dir(), "protected.json") }

// Pins loads the manual protections (nil when there are none or the file is unreadable;
// LoadPins tells the two apart).
func Pins() []Pin {
	p, _ := LoadPins()
	return p
}

// ErrPinsUnreadable means protected.json exists but can't be read or parsed.
var ErrPinsUnreadable = errors.New("~/.busboy/protected.json can't be read; fix or remove it (nothing is removed until then)")

// LoadPins loads the manual protections. A missing file is no pins; a file that
// exists but doesn't parse is ErrPinsUnreadable, so callers fail closed.
//
// Only a file that is truly absent means "no pins". A blank file, JSON null
// or anything but a list, and a symlink that points nowhere are errors, so
// a damaged pin file never silently drops every protection (fail closed).
func LoadPins() ([]Pin, error) {
	var p []Pin
	b, err := os.ReadFile(pinsPath())
	if errors.Is(err, os.ErrNotExist) {
		if _, lerr := os.Lstat(pinsPath()); lerr == nil {
			// A dangling symlink: the file is there but its target isn't.
			return nil, fmt.Errorf("%w (it is a symlink to a file that doesn't exist)", ErrPinsUnreadable)
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrPinsUnreadable, err)
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return nil, fmt.Errorf("%w (it is blank)", ErrPinsUnreadable)
	}
	if !strings.HasPrefix(t, "[") {
		return nil, fmt.Errorf("%w (it is not a list of pins)", ErrPinsUnreadable)
	}
	if json.Unmarshal(b, &p) != nil {
		return nil, ErrPinsUnreadable
	}
	for _, x := range p {
		if strings.TrimSpace(x.Path) == "" {
			return nil, fmt.Errorf("%w (a pin has no path)", ErrPinsUnreadable)
		}
	}
	return p, nil
}

func savePins(p []Pin) error {
	if p == nil {
		p = []Pin{}
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return core.WriteFileAtomic(pinsPath(), b, 0o600)
}

// PinPath protects path (and everything inside it). The read-modify-write runs
// under the state lock, so concurrent protects never drop each other's pins.
func PinPath(path string) (string, error) {
	c, err := core.CanonicalStrict(path)
	if err != nil {
		return "", err
	}
	err = clean.WithStateLock(func() error {
		p, err := LoadPins()
		if err != nil {
			return err
		}
		for _, x := range p {
			if x.Path == c {
				return nil
			}
		}
		return savePins(append(p, Pin{c, time.Now().UTC()}))
	})
	return c, err
}

// Unpin removes a manual protection. ok=false if it wasn't pinned.
func Unpin(path string) (string, bool, error) {
	c, err := core.CanonicalStrict(path)
	if err != nil {
		return "", false, err
	}
	found := false
	err = clean.WithStateLock(func() error {
		p, err := LoadPins()
		if err != nil {
			return err
		}
		var keep []Pin
		for _, x := range p {
			if x.Path == c {
				found = true
				continue
			}
			keep = append(keep, x)
		}
		if !found {
			return nil
		}
		return savePins(keep)
	})
	return c, found, err
}

// UnpinAll removes the manual protections on every path, or on none: if any
// path is not pinned, nothing changes and notPinned names them.
func UnpinAll(paths []string) (done, notPinned []string, err error) {
	want := map[string]bool{}
	for _, a := range paths {
		// A path that can't be followed is an error, never a guess that
		// could unpin a different folder.
		c, err := core.CanonicalStrict(a)
		if err != nil {
			return nil, nil, err
		}
		if !want[c] {
			want[c] = true
			done = append(done, c)
		}
	}
	err = clean.WithStateLock(func() error {
		p, err := LoadPins()
		if err != nil {
			return err
		}
		have := map[string]bool{}
		var keep []Pin
		for _, x := range p {
			have[x.Path] = true
			if !want[x.Path] {
				keep = append(keep, x)
			}
		}
		for _, c := range done {
			if !have[c] {
				notPinned = append(notPinned, c)
			}
		}
		if len(notPinned) > 0 {
			return nil
		}
		return savePins(keep)
	})
	if err != nil || len(notPinned) > 0 {
		return nil, notPinned, err
	}
	return done, nil, nil
}

// Session is an open dev session (stored by the session package).
type Session struct {
	ID      string    `json:"id,omitempty"`
	Project string    `json:"project"`
	Label   string    `json:"label,omitempty"`
	Started time.Time `json:"started,omitempty"`
}

// Sessions lists open sessions from ~/.busboy/sessions/*.json.
func Sessions() []Session {
	ents, _ := os.ReadDir(filepath.Join(clean.Dir(), "sessions"))
	var out []Session
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(clean.Dir(), "sessions", e.Name()))
		var s Session
		if err == nil && json.Unmarshal(b, &s) == nil && s.Project != "" {
			if s.ID == "" {
				s.ID = strings.TrimSuffix(e.Name(), ".json")
			}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Project < out[j].Project })
	return out
}

// LoadSessions lists open sessions like Sessions, but a session file that
// can't be read or parsed is an error naming it: callers that are about to
// move something fail closed instead of missing a session.
func LoadSessions() ([]Session, error) {
	dir := filepath.Join(clean.Dir(), "sessions")
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("can't read %s: %w", dir, err)
	}
	var out []Session
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(p)
		var s Session
		if err != nil || json.Unmarshal(b, &s) != nil || s.Project == "" {
			return nil, fmt.Errorf("can't read the session file %s; fix or remove it (nothing moves until then)", p)
		}
		if s.ID == "" {
			s.ID = strings.TrimSuffix(e.Name(), ".json")
		}
		out = append(out, s)
	}
	return out, nil
}

// AllNowLocked re-reads the pins and the open sessions from disk and returns
// every pin and session that covers it now (none: empty). The caller holds
// the state lock (clean.WithStateLock): the move engine holds it from this
// check through the move, so a protect or start that returned before it is
// always seen, and one that starts after it waits until the move is done. A
// pin or session file that can't be read is an error.
func AllNowLocked(it core.Item) ([]Protection, error) {
	pins, err := LoadPins()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pinsPath(), err)
	}
	ss, err := LoadSessions()
	if err != nil {
		return nil, err
	}
	c := &Checker{Days: -1, pins: pins, sessions: ss, roots: map[[2]string]string{}, active: map[string]string{}}
	return c.All(it), nil
}

// AllNow is AllNowLocked under the state lock.
func AllNow(it core.Item) ([]Protection, error) {
	var out []Protection
	err := clean.WithStateLock(func() error {
		var err error
		out, err = AllNowLocked(it)
		return err
	})
	return out, err
}

// CheckNow re-reads pins and sessions under the state lock and reports the
// first one that covers it now (nil if none).
func CheckNow(it core.Item) (*Protection, error) {
	ps, err := AllNow(it)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// All lists every pin and open session that covers it (recent activity is
// not included).
func (c *Checker) All(it core.Item) []Protection {
	var out []Protection
	if c.pinsErr != nil {
		return []Protection{{Path: it.Path, Why: "protected: " + c.pinsErr.Error()}}
	}
	for _, p := range c.pins {
		if core.WithinFold(it.Path, p.Path) || core.WithinFold(p.Path, it.Path) {
			out = append(out, Protection{Path: it.Path, Why: "protected by you (bb unprotect " + shortHome(p.Path) + ")",
				Key: "pin\x00" + p.Path + "\x00" + p.Added.UTC().Format(time.RFC3339Nano)})
		}
	}
	proj := c.ProjectOf(it)
	for _, s := range c.sessions {
		holdsSession := (it.Kind == "chosen" || it.Kind == "remembered") && core.WithinFold(s.Project, it.Path)
		if holdsSession || core.WithinFold(it.Path, s.Project) || (proj != "" && (proj == s.Project || core.Within(proj, s.Project))) ||
			(it.OwnerRepo != "" && core.Canonical(it.OwnerRepo) == s.Project) {
			out = append(out, Protection{Path: it.Path, Project: s.Project, Why: "dev session open on " + shortHome(s.Project) + " (" + s.ID + ")",
				Key: "session\x00" + s.ID + "\x00" + s.Project + "\x00" + s.Started.UTC().Format(time.RFC3339Nano)})
		}
	}
	return out
}

// Protection explains why an item is protected.
type Protection struct {
	Path    string `json:"path"`
	Project string `json:"project,omitempty"`
	Why     string `json:"why"`
	// Key is the protection's identity: a pin's path and the time it was
	// added, a session's id, project and start time. An override covers
	// exactly the protections it was shown; an unpin and re-pin, or a
	// session restarted with the same id, is a new protection with the same
	// reason text but a new key.
	Key string `json:"-"`
}

// external reports paths on other mounted volumes; never touched.
func external(p string) bool {
	return p == "/Volumes" || strings.HasPrefix(p, "/Volumes/")
}

// gitRoot walks up from p to the nearest folder with .git. It stops at home or /.
func gitRoot(p string) string {
	home, _ := os.UserHomeDir()
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		p = filepath.Dir(p)
	}
	for d := p; d != "/" && d != "." && !external(d); d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == home {
			return ""
		}
	}
	return ""
}

// git goes through core.RealRunner so a hung git (a stuck hook) is killed with
// its children when ctx ends, instead of holding the scan.
// gitTimeout bounds each guard git call (a var so tests can shorten it).
var gitTimeout = 15 * time.Second

func git(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := core.RealRunner{Timeout: gitTimeout}.Run(ctx, "", append([]string{"git", "-C", dir}, args...)...)
	return strings.TrimSpace(res.Stdout), err
}

// recentActivity says why the git project at root was active since cutoff, or "".
func recentActivity(root string, cutoff time.Time) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if s, err := git(ctx, root, "log", "-1", "--all", "--format=%ct"); err == nil && s != "" {
		var sec int64
		if _, err := parseInt(s, &sec); err == nil && time.Unix(sec, 0).After(cutoff) {
			return "a branch of this project got a commit in the last " + days(cutoff) + " (any branch, not only this one)"
		}
	}
	// The git index is rewritten on most git activity (commit, checkout, add, status refresh).
	if gd, err := git(ctx, root, "rev-parse", "--path-format=absolute", "--git-dir"); err == nil {
		if fi, err := os.Stat(filepath.Join(gd, "index")); err == nil && fi.ModTime().After(cutoff) {
			return "this project's git index changed in the last " + days(cutoff) + " (commit, checkout or staging)"
		}
	}
	// File changes: look at the project's top-level source entries, skipping
	// regenerable folders whose mtime changes on every install.
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		if skipMTime[e.Name()] {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(root, e.Name())); err == nil && fi.ModTime().After(cutoff) {
			return "project files changed in the last " + days(cutoff)
		}
	}
	return ""
}

var skipMTime = map[string]bool{".git": true, "node_modules": true, ".next": true, ".turbo": true, "dist": true, "build": true,
	".cache": true, "coverage": true, ".venv": true, "venv": true, "__pycache__": true, "target": true, ".DS_Store": true}

func days(cutoff time.Time) string {
	d := int(time.Since(cutoff).Hours()/24 + 0.5)
	return itoa(d) + " days"
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func parseInt(s string, out *int64) (int64, error) {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, os.ErrInvalid
		}
		n = n*10 + int64(c-'0')
	}
	*out = n
	return n, nil
}

// Checker answers protection questions, caching per project.
type Checker struct {
	Days     int
	pins     []Pin
	pinsErr  error
	sessions []Session
	roots    map[[2]string]string // item path and owner -> project root
	active   map[string]string    // project root -> why recently active ("" = not)
	cutoff   time.Time
}

// New builds a checker. days <= 0 means DefaultDays.
func New(days int) *Checker {
	if days == 0 {
		days = DefaultDays
	}
	pins, perr := LoadPins()
	return &Checker{Days: days, pins: pins, pinsErr: perr, sessions: Sessions(), roots: map[[2]string]string{}, active: map[string]string{},
		cutoff: time.Now().Add(-time.Duration(days) * 24 * time.Hour)}
}

// Sessions returns the open sessions.
func (c *Checker) OpenSessions() []Session { return c.sessions }

// Without drops the open session with this id from the check: done asks
// what would be protected once that session is closed.
func (c *Checker) Without(id string) *Checker {
	var keep []Session
	for _, s := range c.sessions {
		if s.ID != id {
			keep = append(keep, s)
		}
	}
	c.sessions = keep
	return c
}

// ProjectOf returns the git project an item belongs to ("" if none).
func (c *Checker) ProjectOf(it core.Item) string {
	key := [2]string{it.Path, it.OwnerRepo}
	if r, ok := c.roots[key]; ok {
		return r
	}
	r := ""
	if it.OwnerRepo != "" && !external(it.OwnerRepo) {
		r = core.Canonical(it.OwnerRepo)
	}
	if r == "" && !external(it.Path) {
		r = gitRoot(it.Path)
	}
	c.roots[key] = r
	return r
}

// Check returns the protection for an item, or nil if it isn't protected.
func (c *Checker) Check(it core.Item) *Protection {
	if c.pinsErr != nil { // fail closed: a broken pin file must not silently drop protections
		return &Protection{Path: it.Path, Why: "protected: " + c.pinsErr.Error()}
	}
	for _, p := range c.pins {
		if core.WithinFold(it.Path, p.Path) || core.WithinFold(p.Path, it.Path) {
			return &Protection{Path: it.Path, Why: "protected by you (bb unprotect " + shortHome(p.Path) + ")"}
		}
	}
	proj := c.ProjectOf(it)
	for _, s := range c.sessions {
		// A folder the user chose also may not hold an open session's project.
		holdsSession := (it.Kind == "chosen" || it.Kind == "remembered") && core.WithinFold(s.Project, it.Path)
		if holdsSession || core.WithinFold(it.Path, s.Project) || (proj != "" && (proj == s.Project || core.Within(proj, s.Project))) {
			return &Protection{Path: it.Path, Project: s.Project, Why: "dev session open on " + shortHome(s.Project)}
		}
		// A linked worktree whose owner repo has an open session.
		if it.OwnerRepo != "" && core.Canonical(it.OwnerRepo) == s.Project {
			return &Protection{Path: it.Path, Project: s.Project, Why: "dev session open on " + shortHome(s.Project)}
		}
	}
	if proj == "" || external(proj) || c.Days < 0 {
		return nil
	}
	why, ok := c.active[proj]
	if !ok {
		why = recentActivity(proj, c.cutoff)
		c.active[proj] = why
	}
	if why != "" {
		return &Protection{Path: it.Path, Project: proj, Why: why}
	}
	return nil
}

// Apply returns protection by filesystem path, preferring a live item
// whenever a registration has the same path.
func (c *Checker) Apply(items []core.Item) map[string]Protection {
	out := map[string]Protection{}
	live := core.LiveItemsByPath(items)
	for _, it := range items {
		if _, hasLive := live[it.Path]; hasLive && it.Kind == "stale_registration" {
			continue
		}
		if p := c.Check(it); p != nil {
			out[it.Path] = *p
		}
	}
	return out
}

func shortHome(p string) string {
	if home, _ := os.UserHomeDir(); home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}
