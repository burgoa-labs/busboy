package clean

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// ReviewEntry is one line of the last "review" list.
type ReviewEntry struct {
	N           int              `json:"n"`
	ID          string           `json:"id"`
	ItemID      string           `json:"item_id,omitempty"`
	Kind        string           `json:"kind,omitempty"`
	Path        string           `json:"path"`
	Verdict     core.Verdict     `json:"verdict"`
	Category    string           `json:"category,omitempty"`
	SizeBytes   int64            `json:"size_bytes"`
	Fingerprint core.Fingerprint `json:"fingerprint"`
	// Dev and Ino are the filesystem object the number was given to: rm
	// refuses the number when the path now names another object.
	Dev uint64 `json:"dev,omitempty"`
	Ino uint64 `json:"ino,omitempty"`
}

// Review is the saved last review snapshot (~/.busboy/review.json). Its ID
// is printed with every listing that shows numbers ("review 7f3a2c"); rm
// takes numbers only with that ID (rm 3 --review 7f3a2c), so a number never
// silently means another item after a newer listing.
type Review struct {
	Schema  string        `json:"schema"`
	ID      string        `json:"id"`
	Source  string        `json:"source,omitempty"` // review or done
	Created time.Time     `json:"created"`
	Items   []ReviewEntry `json:"items"`
}

// NewSnapshotID is a fresh random review snapshot id (6 hex digits).
func NewSnapshotID() string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%06x", time.Now().UnixNano()&0xffffff)
	}
	return hex.EncodeToString(b[:])
}

// Identity is the device and inode at path (not following a symlink).
func Identity(path string) (dev, ino uint64, ok bool) {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}

// Snapshot numbers exactly the given entries 1..n (the rows a listing
// displayed, in display order), records each one's filesystem identity,
// and gives the snapshot a new id. Rows not given get no number.
func Snapshot(source string, shown []ReviewEntry) Review {
	r := Review{Schema: "busboy.review.v2", ID: NewSnapshotID(), Source: source, Created: time.Now().UTC(), Items: []ReviewEntry{}}
	for i, e := range shown {
		e.N = i + 1
		if e.Kind != "stale_registration" {
			e.Dev, e.Ino, _ = Identity(e.Path)
		}
		r.Items = append(r.Items, e)
	}
	return r
}

// ReviewPath is ~/.busboy/review.json.
func ReviewPath() string { return filepath.Join(Dir(), "review.json") }

// ReviewID is a short id for an item: a hash of its path plus its fingerprint,
// so the same unchanged item gets the same id on every review, and a changed
// item gets a new one.
func ReviewID(path string, fp core.Fingerprint) string {
	b, _ := json.Marshal(fp)
	h := sha256.Sum256(append(append([]byte(path), 0), b...))
	return hex.EncodeToString(h[:4])
}

// Tier names a verdict the way review --tier spells it.
func Tier(v core.Verdict) string {
	if v == core.ReportOnly {
		return "report"
	}
	return string(v)
}

var tierRank = map[core.Verdict]int{core.Removable: 0, core.Review: 1, core.ReportOnly: 2, core.Keep: 3}

// BuildReview lists the top-level scan items (nested ones are covered by
// their parent), grouped removable, review, report, keep, biggest first.
func BuildReview(items []core.Item) Review {
	r := Review{Schema: "busboy.review.v1", Created: time.Now().UTC(), Items: []ReviewEntry{}}
	var top []core.Item
	for _, it := range items {
		if it.NestedIn == "" {
			top = append(top, it)
		}
	}
	sort.SliceStable(top, func(i, j int) bool {
		if tierRank[top[i].Verdict] != tierRank[top[j].Verdict] {
			return tierRank[top[i].Verdict] < tierRank[top[j].Verdict]
		}
		if top[i].SizeBytes != top[j].SizeBytes {
			return top[i].SizeBytes > top[j].SizeBytes
		}
		return top[i].Path < top[j].Path
	})
	seen := map[string]int{}
	for _, it := range top {
		key := it.Path
		if it.Kind == "stale_registration" {
			key = it.ID
		}
		base := ReviewID(key, it.Fingerprint)
		seen[base]++
		id := base
		if seen[base] > 1 {
			id = fmt.Sprintf("%s-%d", base, seen[base])
		}
		r.Items = append(r.Items, ReviewEntry{N: len(r.Items) + 1, ID: id, ItemID: it.ID, Kind: it.Kind, Path: it.Path, Verdict: it.Verdict,
			Category: it.Category, SizeBytes: it.SizeBytes, Fingerprint: it.Fingerprint})
	}
	return r
}

// SaveReview writes the last review for later "rm <n>" / "rm <id>".
func SaveReview(r Review) error {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	// Under the state lock: rm checks, under the same lock right before
	// each move, that its snapshot is still the latest one.
	return WithStateLock(func() error { return core.WriteFileAtomic(ReviewPath(), b, 0o600) })
}

// LoadReview reads the last review snapshot; ok=false when there is none
// (or it has no snapshot id, as saved by busboy before 1.0.0).
func LoadReview() (Review, bool) {
	var r Review
	b, err := os.ReadFile(ReviewPath())
	if err != nil || json.Unmarshal(b, &r) != nil || r.ID == "" {
		return r, false
	}
	return r, true
}

// SameFingerprint compares the full recorded identity: git state, size,
// the folder's mtime, the newest mtime or ctime of anything inside (a
// same-size edit deep inside moves it), and device and inode. A field one
// side never recorded (0) is not compared.
func SameFingerprint(a, b core.Fingerprint) bool {
	if a.Head != b.Head || a.StatusHash != b.StatusHash || a.StashRefs != b.StashRefs ||
		a.Locked != b.Locked || a.DirMTimeNs != b.DirMTimeNs || a.SizeBytes != b.SizeBytes {
		return false
	}
	if a.ContentNs != 0 && b.ContentNs != 0 && a.ContentNs != b.ContentNs {
		return false
	}
	if a.Ino != 0 && b.Ino != 0 && (a.Dev != b.Dev || a.Ino != b.Ino) {
		return false
	}
	return true
}
