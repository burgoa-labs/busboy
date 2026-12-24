// Package diskmap builds a read-only folder-size tree (DaisyDisk style) and
// renders it as one self-contained HTML file. It never writes inside the
// scanned tree: it only lstat()s and lists directories.
package diskmap

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
)

// SchemaVersion of the --json output.
const SchemaVersion = "busboy.map.v1"

// Node is one folder, file, or an "other" roll-up of small siblings.
type Node struct {
	Name     string       `json:"name"`
	Path     string       `json:"path"`
	Size     int64        `json:"size"` // on-disk bytes, hardlinks counted once
	Kind     string       `json:"kind"` // dir, file, link, other
	Files    int          `json:"files,omitempty"`
	Count    int          `json:"count,omitempty"` // items inside an "other" node
	Note     string       `json:"note,omitempty"`  // unreadable, other_device, timeout
	Verdict  string       `json:"verdict,omitempty"`
	HeldBack string       `json:"held_back,omitempty"` // why a protection holds back a removable item (Verdict is then keep)
	Category string       `json:"category,omitempty"`
	Label    string       `json:"label,omitempty"`
	Reasons  []NodeReason `json:"reasons,omitempty"`
	newest   int64        // newest mtime inside, for age rules (not serialized)
	Children []*Node      `json:"children,omitempty"`
}

// NodeReason is a scan reason attached to a node.
type NodeReason struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// Summary totals the scan verdicts under the map root (top-level items only).
type Summary struct {
	RemovableBytes  int64 `json:"removable_bytes"`
	ReviewBytes     int64 `json:"review_bytes"`
	ReportOnlyBytes int64 `json:"report_only_bytes"`
	KeepBytes       int64 `json:"keep_bytes"`
	Removable       int   `json:"removable_items"`
	Review          int   `json:"review_items"`
	ReportOnly      int   `json:"report_only_items"`
	Keep            int   `json:"keep_items"`
	// HeldBack is removable items a protection holds back; they are in none
	// of the counts above, as bb scan counts them.
	HeldBackBytes int64 `json:"held_back_bytes"`
	HeldBack      int   `json:"held_back_items"`
}

// Map is the whole result.
type Map struct {
	Schema      string `json:"schema"`
	Root        string `json:"root"`
	GeneratedAt string `json:"generated_at"`
	DurationMs  int64  `json:"duration_ms"`
	Depth       int    `json:"depth"`
	TotalSize   int64  `json:"total_size"`
	Files       int    `json:"files"`
	// OK is false, and Error says why, when the root could not be listed or
	// the walk or the overlay scan is partial.
	OK             bool    `json:"ok"`
	Error          string  `json:"error,omitempty"`
	Incomplete     bool    `json:"incomplete"`
	ScanIncomplete bool    `json:"scan_incomplete"`
	Unreadable     int     `json:"unreadable_dirs"`
	Overlay        bool    `json:"overlay"`
	Summary        Summary `json:"summary"`
	Tree           *Node   `json:"tree"`
	ByType         *ByType `json:"by_type,omitempty"`
	// RootReadError is the cause when the root directory itself could not be listed.
	RootReadError error `json:"-"`
	// Measured holds exact sizes of the Options.Measure folders (Storage view).
	Measured map[string]Measure `json:"-"`
	// Storage is the all-volumes view, filled in by the CLI (any type with JSON).
	Storage any `json:"storage,omitempty"`
	// Stats is the lifetime savings view, filled in by the CLI.
	Stats any `json:"stats,omitempty"`
	// Start is the folder the page opens at (the Everything view); empty opens Storage.
	// A #path=<folder> hash in the page URL wins over it.
	Start string `json:"start,omitempty"`
	// Holding is the holding folder; the page shows what is inside it as "in holding".
	Holding string `json:"holding,omitempty"`
}

// Measure is the exact size of one requested folder.
type Measure struct {
	Size       int64
	Unreadable bool // the folder itself could not be listed (macOS privacy protection)
	Partial    bool // some folder inside could not be listed, or the budget ran out
	Found      bool
}

// Progress is updated during the walk so a caller can show live status.
type Progress struct {
	Files atomic.Int64
	Dirs  atomic.Int64
	cur   atomic.Pointer[string]
}

// Current returns the folder most recently opened.
func (p *Progress) Current() string {
	if p == nil {
		return ""
	}
	if s := p.cur.Load(); s != nil {
		return *s
	}
	return ""
}

// Options tune the walk and the roll-up.
type Options struct {
	Depth          int            // levels of children kept below the root (default 6)
	Budget         time.Duration  // 0 = unlimited
	MaxChildren    int            // per parent, 0 = unlimited
	ParentFraction float64        // children under this share of their parent roll up
	MinFraction    float64        // children under this share of the root roll up
	FloorBytes     int64          // children under this size roll up
	Pins           []string       // paths (scan items) that must stay visible
	Config         *config.Config // categories used to group the "By type" view
	Measure        []string       // folders whose exact size to record (Storage view)
	Progress       *Progress      // optional live counters
}

// ShallowKeep is how many rolled-up items an "other" node still lists by
// name and size (without their contents), so the map can open "Other" and
// spread it into real tiles instead of showing another "Other".
const ShallowKeep = 24

// DefaultOptions are what the CLI uses.
func DefaultOptions() Options {
	return Options{Depth: 6, Budget: 90 * time.Second, MaxChildren: 40, ParentFraction: 0.01, MinFraction: 0.0005, FloorBytes: 1 << 20}
}

type walker struct {
	ctx           context.Context
	o             Options
	dev           uint64
	mu            sync.Mutex
	seen          map[[2]uint64]struct{}
	sem           chan struct{}
	pin           map[string]bool
	incomplete    atomic.Bool
	unreadable    atomic.Int64
	rootReadError error
	cls           *classifier
	topMu         sync.Mutex
	top           []*Node // direct children of the root, before roll-up
	big           []rawMatch
	measure       map[string]bool
	measMu        sync.Mutex
	measured      map[string]Measure
	partial       map[string]bool // folders with an unreadable or unfinished descendant
}

// Build walks root read-only and returns the rolled-up tree.
func Build(ctx context.Context, root string, o Options) (*Map, error) {
	if o.Depth <= 0 {
		o.Depth = 6
	}
	if o.Budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Budget)
		defer cancel()
	}
	root = filepath.Clean(root)
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	st, _ := fi.Sys().(*syscall.Stat_t)
	w := &walker{ctx: ctx, o: o, seen: map[[2]uint64]struct{}{}, sem: make(chan struct{}, 16), pin: map[string]bool{}, cls: newClassifier(o.Config),
		measure: map[string]bool{}, measured: map[string]Measure{}, partial: map[string]bool{}}
	for _, p := range o.Measure {
		w.measure[filepath.Clean(p)] = true
	}
	if st != nil {
		w.dev = uint64(st.Dev)
	}
	for _, p := range o.Pins {
		for d := filepath.Clean(p); strings.HasPrefix(d, root+string(filepath.Separator)) || d == root; d = filepath.Dir(d) {
			w.pin[d] = true
			if d == root {
				break
			}
		}
	}
	start := time.Now()
	tree := w.walkDir(root, filepath.Base(root), 0, fi)
	if tree.Name == "/" || tree.Name == "." {
		tree.Name = root
	}
	m := &Map{Schema: SchemaVersion, Root: root, Depth: o.Depth, Tree: tree}
	prune(tree, rootMin(o, tree.Size), o.MaxChildren, o.ParentFraction, w.pin)
	m.TotalSize, m.Files = tree.Size, tree.Files
	m.Incomplete = w.incomplete.Load()
	m.RootReadError = w.rootReadError
	m.Unreadable = int(w.unreadable.Load())
	m.DurationMs = time.Since(start).Milliseconds()
	m.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	m.Measured = w.measured
	m.ByType = w.cls.resolve(m, w.top, w.big)
	m.ByType.Trim(60)
	return m, nil
}

func rootMin(o Options, total int64) int64 {
	m := o.FloorBytes
	if f := int64(float64(total) * o.MinFraction); f > m {
		m = f
	}
	return m
}

func blocks(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}

// firstSight reports whether this inode has not been counted yet.
func (w *walker) firstSight(st *syscall.Stat_t) bool {
	key := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.seen[key]; ok {
		return false
	}
	w.seen[key] = struct{}{}
	return true
}

func (w *walker) fileNode(path, name string, fi os.FileInfo) *Node {
	n := &Node{Name: name, Path: path, Kind: "file", Files: 1, Size: blocks(fi)}
	if fi.Mode()&os.ModeSymlink != 0 {
		n.Kind = "link" // never followed: only the link itself is counted
	}
	if w.cls != nil && n.Size >= LargeFileMin {
		w.cls.mu.Lock()
		w.big = append(w.big, rawMatch{path: path, size: n.Size, kind: "file"})
		w.cls.mu.Unlock()
	}
	n.newest = fi.ModTime().Unix()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && uint64(st.Nlink) > 1 && !w.firstSight(st) {
		n.Size = 0 // another hardlink already carries these bytes
	}
	core.Read.Add(1, n.Size)
	return n
}

func (w *walker) walkDir(path, name string, depth int, fi os.FileInfo) *Node {
	n := &Node{Name: name, Path: path, Kind: "dir", Size: blocks(fi)}
	core.Read.Add(0, n.Size)
	if w.ctx.Err() != nil {
		w.incomplete.Store(true)
		n.Note = "timeout"
		return n
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		n.Note = "unreadable"
		w.unreadable.Add(1)
		if depth == 0 {
			w.rootReadError = err
		}
	}
	if p := w.o.Progress; p != nil {
		p.Dirs.Add(1)
		p.Files.Add(int64(len(ents)))
		p.cur.Store(&path)
	}
	kids := make([]*Node, len(ents))
	newest := fi.ModTime().Unix()
	var wg sync.WaitGroup
	for i, e := range ents {
		if w.ctx.Err() != nil {
			w.incomplete.Store(true)
			n.Note = "timeout"
			break
		}
		cp := filepath.Join(path, e.Name())
		cfi, err := os.Lstat(cp)
		if err != nil {
			continue
		}
		if !cfi.IsDir() {
			kids[i] = w.fileNode(cp, e.Name(), cfi)
			if mt := cfi.ModTime().Unix(); mt > newest {
				newest = mt
			}
			if w.cls != nil {
				w.cls.consider(cp, false, kids[i].Size, cfi.ModTime().Unix())
			}
			continue
		}
		if st, ok := cfi.Sys().(*syscall.Stat_t); ok && uint64(st.Dev) != w.dev {
			kids[i] = &Node{Name: e.Name(), Path: cp, Kind: "dir", Note: "other_device"}
			continue
		}
		select {
		case w.sem <- struct{}{}:
			wg.Add(1)
			go func() {
				defer core.RecordPanic()
				defer wg.Done()
				defer func() { <-w.sem }()
				kids[i] = w.walkDir(cp, e.Name(), depth+1, cfi)
			}()
		default:
			kids[i] = w.walkDir(cp, e.Name(), depth+1, cfi)
		}
	}
	wg.Wait()
	for _, k := range kids {
		if k == nil {
			continue
		}
		n.Size += k.Size
		n.Files += k.Files
		n.Children = append(n.Children, k)
		if k.newest > newest {
			newest = k.newest
		}
	}
	n.newest = newest
	if w.measure[path] {
		bad := n.Note != ""
		for _, k := range n.Children {
			if k.Note == "unreadable" || k.Note == "timeout" || w.isPartial(k.Path) {
				bad = true
			}
		}
		w.measMu.Lock()
		w.measured[path] = Measure{Size: n.Size, Unreadable: n.Note == "unreadable", Partial: bad, Found: true}
		w.measMu.Unlock()
	}
	if len(w.measure) > 0 && n.Note != "" {
		w.markPartial(path)
	}
	if w.cls != nil {
		if depth == 0 {
			w.topMu.Lock()
			for _, k := range n.Children {
				w.top = append(w.top, &Node{Name: k.Name, Path: k.Path, Size: k.Size, Kind: k.Kind})
			}
			w.topMu.Unlock()
		} else {
			w.cls.consider(path, true, n.Size, newest)
		}
	}
	// Keep memory bounded: roll small children up as soon as the folder is done.
	floor := w.o.FloorBytes
	if f := int64(float64(n.Size) * w.o.ParentFraction); f > floor {
		floor = f
	}
	if depth < w.o.Depth {
		maxKeep := w.o.MaxChildren
		if maxKeep > 0 {
			maxKeep *= 4
		}
		rollup(n, floor, maxKeep, w.pin)
	} else {
		// Beyond the depth limit only pinned scan items survive.
		var keep []*Node
		for _, c := range n.Children {
			if w.pin[c.Path] {
				keep = append(keep, c)
			}
		}
		n.Children = keep
	}
	return n
}

// markPartial records that path (and so every ancestor being measured) is incomplete.
func (w *walker) markPartial(path string) {
	w.measMu.Lock()
	w.partial[path] = true
	w.measMu.Unlock()
}

func (w *walker) isPartial(path string) bool {
	w.measMu.Lock()
	defer w.measMu.Unlock()
	return w.partial[path]
}

// rollup keeps the biggest children (and pinned ones) and merges the rest
// into one "other" node. Sizes of the parent never change.
func rollup(n *Node, minBytes int64, maxKeep int, pin map[string]bool) {
	if len(n.Children) == 0 {
		return
	}
	sort.SliceStable(n.Children, func(i, j int) bool {
		if n.Children[i].Size != n.Children[j].Size {
			return n.Children[i].Size > n.Children[j].Size
		}
		return n.Children[i].Name < n.Children[j].Name
	})
	var keep []*Node
	var other *Node
	var single *Node
	var shallow []*Node
	kept := 0
	for _, c := range n.Children {
		if c.Kind != "other" && (pin[c.Path] || ((maxKeep <= 0 || kept < maxKeep) && c.Size >= minBytes)) {
			keep = append(keep, c)
			if !pin[c.Path] {
				kept++
			}
			continue
		}
		if other == nil {
			other = &Node{Kind: "other", Path: n.Path}
			single = c
		} else {
			single = nil
		}
		other.Size += c.Size
		other.Files += c.Files
		if c.Kind == "other" {
			other.Count += c.Count
			shallow = append(shallow, c.Children...)
		} else {
			other.Count++
			if c.Size > 0 {
				shallow = append(shallow, shallowCopy(c))
			}
		}
	}
	if other != nil {
		if single != nil && single.Kind != "other" {
			keep = append(keep, single)
		} else {
			if other.Count == 1 {
				other.Name = "1 smaller item"
			} else {
				other.Name = fmt.Sprintf("%d smaller items", other.Count)
			}
			sort.SliceStable(shallow, func(i, j int) bool {
				if shallow[i].Size != shallow[j].Size {
					return shallow[i].Size > shallow[j].Size
				}
				return shallow[i].Name < shallow[j].Name
			})
			if len(shallow) > ShallowKeep {
				shallow = shallow[:ShallowKeep]
			}
			other.Children = shallow
			keep = append(keep, other)
		}
	}
	n.Children = keep
}

// shallowCopy keeps a rolled-up item's name, size and kind but not its contents.
func shallowCopy(c *Node) *Node {
	return &Node{Name: c.Name, Path: c.Path, Size: c.Size, Kind: c.Kind, Files: c.Files, Note: c.Note}
}

func prune(n *Node, minBytes int64, maxKeep int, parentFrac float64, pin map[string]bool) {
	floor := minBytes
	if f := int64(float64(n.Size) * parentFrac); f > floor {
		floor = f
	}
	if n.Kind == "other" { // its children are a shallow list, not a folder
		return
	}
	rollup(n, floor, maxKeep, pin)
	for _, c := range n.Children {
		prune(c, minBytes, maxKeep, parentFrac, pin)
	}
}

// Find returns the node at an absolute path, or nil.
func (m *Map) Find(path string) *Node {
	path = filepath.Clean(path)
	if path == m.Root {
		return m.Tree
	}
	if !strings.HasPrefix(path, m.Root+string(filepath.Separator)) && m.Root != "/" {
		return nil
	}
	cur := m.Tree
	for cur != nil && cur.Path != path {
		var next *Node
		for _, c := range cur.Children {
			if c.Kind != "other" && (c.Path == path || strings.HasPrefix(path, c.Path+string(filepath.Separator))) {
				next = c
				break
			}
		}
		cur = next
	}
	return cur
}
