// Package session stores dev-session snapshots (~/.busboy/sessions), one file
// per session. Several sessions can be open on one project (two Claude Code
// sessions in one repo): each has its own id, and the project stays
// protected until every one of them is closed.
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// Snap is one scan item as recorded at start.
type Snap struct {
	Path     string       `json:"path"`
	Size     int64        `json:"size_bytes"`
	Verdict  core.Verdict `json:"verdict"`
	Category string       `json:"category,omitempty"`
	Kind     string       `json:"kind"`
	Label    string       `json:"label,omitempty"`
}

// Session is one open dev session.
type Session struct {
	Schema    string    `json:"schema"`
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Label     string    `json:"label,omitempty"`
	Started   time.Time `json:"started"`
	FreeStart int64     `json:"free_at_start_bytes"`
	// Config is the --config path start used ("" = the user config), so
	// check and done compare against the same rules.
	Config string `json:"config,omitempty"`
	Items  []Snap `json:"items"`
}

func Dir() string { return filepath.Join(clean.Dir(), "sessions") }

var idForm = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// NewID is a fresh random session id.
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("s%x", time.Now().UnixNano())
	}
	return "s" + hex.EncodeToString(b[:])
}

// IDFor makes an id from an outside session id (a Claude Code session id),
// so the same agent session always maps to the same record.
//
// Distinct outside ids never share a record: an id that is already
// short and safe is used as it is; any other id keeps a readable safe prefix
// plus a hash of the whole id, so ids that differ only in characters that
// had to be replaced, or after the cut, stay apart. An id with a capital
// letter also gets the hash: on a volume that ignores case (the macOS
// default) "ABC" and "abc" would otherwise name one file, and the second
// start would replace the first project's protection.
func IDFor(external string) string {
	safe := true
	s := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			safe = false
			return r
		}
		safe = false
		return '-'
	}, external)
	if safe && len(s) <= 70 && s != "" && s != "." && s != ".." {
		return "cc-" + s
	}
	if len(s) > 40 {
		s = s[:40]
	}
	sum := sha256.Sum256([]byte(external))
	return "cc-" + s + "-h" + hex.EncodeToString(sum[:8])
}

// LegacyIDFor is the id an earlier build gave an outside id with a capital
// letter (kept as written, no hash), or "" when IDFor gives the same id. A
// session started before the upgrade is still found, and closed, by the
// hook that ends it.
func LegacyIDFor(external string) string {
	safe := true
	s := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		safe = false
		return '-'
	}, external)
	if !safe || len(s) > 70 || s == "" || s == "." || s == ".." {
		return ""
	}
	if id := "cc-" + s; id != IDFor(external) {
		return id
	}
	return ""
}

// GetHook returns the open session for an outside (hook) id: the record
// under IDFor, or one an earlier build saved under LegacyIDFor. The legacy
// record must carry exactly that id (on a volume that ignores case, its
// file name also matches other spellings).
func GetHook(external string) (Session, bool) {
	if s, ok := Get(IDFor(external)); ok {
		return s, true
	}
	if legacy := LegacyIDFor(external); legacy != "" {
		return Get(legacy)
	}
	return Session{}, false
}

func file(id string) string { return filepath.Join(Dir(), id+".json") }

// Save writes the session record atomically (temp file, rename), keyed by
// its id. A record with the same id is replaced (a restart of that session).
func Save(s Session) error {
	if !idForm.MatchString(s.ID) {
		return fmt.Errorf("bad session id %q", s.ID)
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	s.Schema = "busboy.session.v2"
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// Under the state lock, like pins: a move holds it from its last
	// protection check through the move, so a session start either is seen
	// by that check or waits until the move is done, and a start
	// never interleaves with a done closing the same record.
	return clean.WithStateLock(func() error {
		// On a volume that ignores case, an id differing only in case
		// names another session's file: never replace that record.
		if ob, err := os.ReadFile(file(s.ID)); err == nil {
			var old Session
			if json.Unmarshal(ob, &old) == nil && old.ID != "" && old.ID != s.ID {
				return fmt.Errorf("session id %q names the same file as the open session %q (ids that differ only in case are one file here); nothing was changed", s.ID, old.ID)
			}
		}
		return core.WriteFileAtomic(file(s.ID), b, 0o600)
	})
}

// List returns open sessions, oldest first. Unreadable files are skipped;
// Load tells them apart.
func List() []Session {
	ss, _ := Load()
	return ss
}

// Load returns open sessions, oldest first, and an error naming any session
// file that can't be read or parsed (the readable ones are still returned).
func Load() ([]Session, error) {
	ents, err := os.ReadDir(Dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Session
	var bad error
	for _, e := range ents {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(Dir(), e.Name())
		b, err := os.ReadFile(p)
		var s Session
		if err != nil || json.Unmarshal(b, &s) != nil || s.Project == "" {
			if bad == nil {
				bad = fmt.Errorf("can't read the session file %s", p)
			}
			continue
		}
		if s.ID == "" { // a record saved before 1.0.0: one per project
			s.ID = strings.TrimSuffix(e.Name(), ".json")
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out, bad
}

// Find returns the newest open session on a project.
func Find(project string) (Session, bool) {
	var best Session
	ok := false
	for _, s := range List() {
		if s.Project == project {
			best, ok = s, true
		}
	}
	return best, ok
}

// Get returns the open session with this id.
func Get(id string) (Session, bool) {
	for _, s := range List() {
		if s.ID == id {
			return s, true
		}
	}
	return Session{}, false
}

// ErrReplaced means the record was replaced by a newer start with the same
// id after it was read: Close leaves the newer one.
var ErrReplaced = errors.New("a newer start replaced this session")

// Close removes exactly the session record that was read: same id and same
// start time. A record a newer start put in its place is left alone
// (ErrReplaced); an already closed one is not an error.
func Close(s Session) error {
	return clean.WithStateLock(func() error {
		p := file(s.ID)
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		// A record that can't be read as a session is never removed on a
		// guess: it may be a newer start's, half understood.
		var cur Session
		if err := json.Unmarshal(b, &cur); err != nil {
			return fmt.Errorf("the session record %s can't be read (%v); left as it is", p, err)
		}
		if !cur.Started.Equal(s.Started) || (cur.ID != "" && cur.ID != s.ID) {
			return ErrReplaced
		}
		return os.Remove(p)
	})
}

// Delta is one item that is new or grew since start.
type Delta struct {
	Item   core.Item
	Before int64
	After  int64
	New    bool
}

// Diff compares the snapshot with the current scan.
func Diff(s Session, now []core.Item) []Delta {
	before := map[string]int64{}
	for _, x := range s.Items {
		if x.Kind != "stale_registration" {
			before[x.Path] = x.Size
		}
	}
	var out []Delta
	for _, it := range now {
		if it.NestedIn != "" || it.Kind == "stale_registration" {
			continue
		}
		b, had := before[it.Path]
		switch {
		case !had:
			out = append(out, Delta{Item: it, After: it.SizeBytes, New: true})
		case it.SizeBytes > b:
			out = append(out, Delta{Item: it, Before: b, After: it.SizeBytes})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].After-out[i].Before > out[j].After-out[j].Before })
	return out
}

// InProject reports whether an item is inside the project folder. The report
// is limited to that folder, so a linked worktree of the project's
// repository that lives elsewhere is not counted as the session's.
func InProject(it core.Item, project string) bool {
	if project == "" {
		return true
	}
	return core.Within(it.Path, project)
}

// Snaps records the current scan.
func Snaps(items []core.Item) []Snap {
	out := []Snap{}
	for _, it := range items {
		if it.NestedIn == "" && it.Kind != "stale_registration" {
			out = append(out, Snap{it.Path, it.SizeBytes, it.Verdict, it.Category, it.Kind, it.Label})
		}
	}
	return out
}
