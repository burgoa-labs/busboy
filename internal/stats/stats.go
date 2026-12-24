// Package stats builds lifetime savings from the holding manifests and the
// append-only event log (~/.busboy/clean.log). It never invents history.
package stats

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/deps"
)

type Event struct {
	Time     time.Time
	Action   string
	Batch    string
	Path     string
	Held     string
	Bytes    int64
	Category string
	Verdict  string
	Via      string
	Group    string
	// PerItem: an empty event written since every deleted item gets its own
	// empty_item event; only older events are attributed batch-wide.
	PerItem bool
}

func LogPath() string { return filepath.Join(clean.Dir(), "clean.log") }

type rawEvent struct {
	Time     string  `json:"time"`
	Action   string  `json:"action"`
	Batch    string  `json:"batch"`
	Path     string  `json:"path"`
	Held     string  `json:"held"`
	Bytes    float64 `json:"bytes"`
	Category string  `json:"category"`
	Verdict  string  `json:"verdict"`
	Via      string  `json:"via"`
	Group    string  `json:"group"`
	PerItem  bool    `json:"per_item"`
}

// ReadLog returns the events in clean.log, oldest first. A log that is
// missing is no history; one that can't be opened or read is an error.
func ReadLog() []Event {
	evs, _, _ := ReadLogChecked()
	return evs
}

// ReadLogChecked is ReadLog plus how many lines could not be parsed and any
// error opening or reading the log: nothing is skipped silently.
func ReadLogChecked() (out []Event, skipped int, err error) {
	f, err := os.Open(LogPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if len(strings.TrimSpace(sc.Text())) == 0 {
			continue
		}
		var r rawEvent
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			skipped++
			continue
		}
		t, err := time.Parse(time.RFC3339, r.Time)
		if err != nil {
			skipped++
			continue
		}
		out = append(out, Event{t, r.Action, r.Batch, r.Path, r.Held, int64(r.Bytes), r.Category, r.Verdict, r.Via, r.Group, r.PerItem})
	}
	if err := sc.Err(); err != nil {
		return out, skipped, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, skipped, nil
}

type Item struct {
	Path       string    `json:"path"`
	Batch      string    `json:"batch"`
	Bytes      int64     `json:"bytes"`
	Category   string    `json:"category"`
	Tier       string    `json:"tier"`
	Via        string    `json:"via,omitempty"`
	MovedAt    time.Time `json:"moved_at"`
	State      string    `json:"state"` // holding, freed, restored
	StateAt    time.Time `json:"state_at"`
	Dependency bool      `json:"dependency_folder,omitempty"`
	// Temp: a system temp item, which macOS may clear on its own.
	Temp       bool `json:"temp,omitempty"`
	Backfilled bool `json:"backfilled,omitempty"`
}

type Group struct {
	Name  string `json:"name"`
	Items int    `json:"items"`
	Bytes int64  `json:"bytes"`
	Freed int64  `json:"freed_bytes"`
	Held  int64  `json:"holding_bytes"`
}

type Bucket struct {
	Start string `json:"start"`
	Moved int64  `json:"moved_bytes"`
	Freed int64  `json:"freed_bytes"`
}

type Stats struct {
	Schema          string    `json:"schema"`
	OK              bool      `json:"ok"`
	Error           string    `json:"error,omitempty"`
	TrackingSince   time.Time `json:"tracking_since"`
	FreedBytes      int64     `json:"freed_bytes"`
	FreedItems      int       `json:"freed_items"`
	HoldingBytes    int64     `json:"holding_bytes"`
	HoldingItems    int       `json:"holding_items"`
	CleanedBytes    int64     `json:"cleaned_bytes"`
	ItemsCleaned    int       `json:"items_cleaned"`
	Cleanups        int       `json:"cleanups"`
	RestoredItems   int       `json:"restored_items"`
	RestoredBytes   int64     `json:"restored_bytes"`
	BiggestWin      *Item     `json:"biggest_win"`
	ByCategory      []Group   `json:"by_category"`
	ByTier          []Group   `json:"by_tier"`
	ReinstallsSaved int       `json:"reinstalls_avoided"`
	MinutesPerItem  float64   `json:"minutes_per_item"`
	TimeSavedMin    float64   `json:"time_saved_minutes_estimate"`
	PricePerGB      *float64  `json:"price_per_gb"`
	CostSaved       *float64  `json:"storage_cost_saved_estimate"`
	TimelineUnit    string    `json:"timeline_unit"`
	Timeline        []Bucket  `json:"timeline"`
	Backfilled      int       `json:"backfilled_items"`
	// TempBytes and TempItems are cleaned temp items, counted apart as
	// "may be cleared by macOS"; they are part of the totals above.
	TempBytes int64 `json:"temp_bytes"`
	TempItems int   `json:"temp_items"`
	// Incomplete: the log or holding could not be read in full; Errors says
	// what. SkippedLines are log lines that did not parse.
	Incomplete   bool     `json:"incomplete"`
	Errors       []string `json:"errors"`
	SkippedLines int      `json:"skipped_log_lines"`
	Notes        []string `json:"notes"`
	Items        []Item   `json:"items"`
}

type Settings struct {
	MinutesPerItem float64
	PricePerGB     *float64
}

const DefaultMinutesPerItem = 2

func LoadSettings() Settings {
	s := Settings{MinutesPerItem: DefaultMinutesPerItem}
	b, err := os.ReadFile(filepath.Join(clean.Dir(), "settings.json"))
	if err != nil {
		return s
	}
	var u struct {
		Minutes *float64 `json:"stats_minutes_per_item"`
		Price   *float64 `json:"stats_price_per_gb"`
	}
	if json.Unmarshal(b, &u) == nil {
		if u.Minutes != nil && *u.Minutes >= 0 {
			s.MinutesPerItem = *u.Minutes
		}
		if u.Price != nil && *u.Price >= 0 {
			s.PricePerGB = u.Price
		}
	}
	return s
}

// SavePrice stores stats_price_per_gb in settings.json, keeping other keys.
func SavePrice(p float64) error {
	if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 {
		return errors.New("storage price must be finite and non-negative")
	}
	return clean.UpdateSettings(func(m map[string]any) {
		m["stats_price_per_gb"] = p
	})
}

func tierOf(v string) string {
	switch v {
	case "removable":
		return "safe to clear"
	case "review":
		return "review"
	case "":
		return "unknown"
	}
	return v
}

// catOf uses the recorded category. Older events have none, so it falls back
// to the folder name, which is what the category rules match on.
func catOf(c, kind, path string) string {
	if c != "" {
		return c
	}
	if kind == "worktree" {
		return "worktrees"
	}
	switch base := filepath.Base(path); base {
	case ".next", ".turbo", ".cache":
		if base == ".cache" && filepath.Base(filepath.Dir(path)) != "node_modules" {
			return "caches"
		}
		return "dev.build_artifacts"
	case "node_modules":
		return "dev.node_modules"
	}
	if strings.Contains(path, "/.bun/install/cache") {
		return "caches.bun"
	}
	if strings.Contains(path, "/.npm/_cacache") {
		return "caches.npm"
	}
	if strings.Contains(path, "/Library/Caches/") {
		return "caches.user"
	}
	if strings.Contains(path, "/Library/Logs/") {
		return "logs.old"
	}
	if kind != "" && kind != "category" {
		return kind
	}
	return "unknown"
}

// DFNote explains why busboy's figures can differ from df.
const DFNote = "Sizes are what busboy removed. df can differ because of snapshots, clones, purgeable space and other activity."

// Build computes stats from the log and current holding manifests. A log or
// holding that can't be read marks the stats incomplete with the error.
func Build(now time.Time) Stats {
	evs, skipped, lerr := ReadLogChecked()
	held, herr := holdingItems()
	st := build(now, evs, held)
	st.SkippedLines = skipped
	if lerr != nil {
		st.Errors = append(st.Errors, "the cleanup log "+LogPath()+" could not be read: "+lerr.Error())
	}
	if herr != nil {
		st.Errors = append(st.Errors, "holding could not be read: "+herr.Error())
	}
	if skipped > 0 {
		// Totals that miss log lines are incomplete: reported, never silent.
		st.Errors = append(st.Errors, fmt.Sprintf("%d log %s could not be parsed and %s skipped, so the totals are incomplete", skipped, map[bool]string{true: "line", false: "lines"}[skipped == 1], map[bool]string{true: "was", false: "were"}[skipped == 1]))
	}
	st.Incomplete = len(st.Errors) > 0
	st.OK = !st.Incomplete
	if st.Incomplete {
		st.Error = strings.Join(st.Errors, "; ")
	}
	return st
}

func holdingItems() ([]Item, error) {
	bs, err := clean.Batches()
	var out []Item
	for _, b := range bs {
		for _, e := range b.Items {
			out = append(out, Item{Path: e.Orig, Batch: b.ID, Bytes: e.Size, Category: catOf(e.Category, e.Kind, e.Orig),
				Tier: tierOf(string(e.Verdict)), MovedAt: e.MovedAt, State: "holding", StateAt: e.MovedAt,
				Temp: isTemp(e.Group, e.Category)})
		}
	}
	return out, err
}

// isTemp: an item from a system temp folder.
func isTemp(group, category string) bool {
	return group == "temp" || category == "temp.old"
}

func build(now time.Time, evs []Event, held []Item) Stats {
	st := Stats{Schema: "busboy.stats.v1", ByCategory: []Group{}, ByTier: []Group{}, Timeline: []Bucket{}, Notes: []string{}, Errors: []string{}, Items: []Item{}}
	type key struct{ b, p string }
	items := map[key]*Item{}
	var order []key
	batches := map[string]bool{}
	emptied := map[string]time.Time{}
	// A dependency folder moved again after an undo starts a new stay in holding.
	add := func(k key, it Item) *Item {
		if x, ok := items[k]; ok {
			return x
		}
		c := it
		items[k] = &c
		order = append(order, k)
		return &c
	}
	for _, e := range evs {
		if st.TrackingSince.IsZero() && (e.Action == "move" || e.Action == "empty" || e.Action == "restore") {
			st.TrackingSince = e.Time
		}
		k := key{e.Batch, e.Path}
		switch e.Action {
		case "move":
			it := add(k, Item{Path: e.Path, Batch: e.Batch, MovedAt: e.Time})
			it.Bytes, it.Category, it.Tier, it.Via = e.Bytes, catOf(e.Category, "", e.Path), tierOf(e.Verdict), e.Via
			it.Temp = isTemp(e.Group, e.Category)
			it.State, it.StateAt = "holding", e.Time
			batches[e.Batch] = true
		case "restore":
			if deps.Is(e.Path) {
				st.ReinstallsSaved++
			}
			if it, ok := items[k]; ok {
				it.State, it.StateAt = "restored", e.Time
			}
		case "empty", "empty_finish", "empty_partial":
			// A finished interrupted delete counts like any empty.
			// Events with per-item records are attributed item by item
			// below; only older batch-wide events infer their items.
			if !e.PerItem && e.Action != "empty_partial" {
				emptied[e.Batch] = e.Time
			}
		case "empty_item":
			if it, ok := items[k]; ok && it.State != "restored" {
				it.State, it.StateAt = "freed", e.Time
				if e.Bytes > 0 {
					it.Bytes = e.Bytes // what this delete actually freed
				}
			}
		}
	}
	// Batches emptied before per-item empty events existed: every item of the
	// batch that wasn't restored was freed when the batch was emptied.
	for _, k := range order {
		it := items[k]
		if t, ok := emptied[it.Batch]; ok && it.State == "holding" {
			it.State, it.StateAt = "freed", t
		}
	}
	// Backfill from manifests: held items missing from the log.
	for _, h := range held {
		k := key{h.Batch, h.Path}
		if it, ok := items[k]; ok {
			it.State, it.StateAt = "holding", it.MovedAt
			if it.Category == "unknown" {
				it.Category = h.Category
			}
			it.Temp = it.Temp || h.Temp
			if it.Tier == "unknown" {
				it.Tier = h.Tier
			}
			continue
		}
		h.Backfilled = true
		add(k, h)
		batches[h.Batch] = true
		st.Backfilled++
		if st.TrackingSince.IsZero() || (!h.MovedAt.IsZero() && h.MovedAt.Before(st.TrackingSince)) {
			st.TrackingSince = h.MovedAt
		}
	}
	heldNow := map[key]bool{}
	for _, h := range held {
		heldNow[key{h.Batch, h.Path}] = true
	}
	cats := map[string]*Group{}
	tiers := map[string]*Group{}
	for _, k := range order {
		it := items[k]
		// An item logged as held but gone from holding, with no restore or empty
		// event, left holding some other way; don't count it as freed.
		if it.State == "holding" && !heldNow[k] {
			it.State = "unknown"
		}
		it.Dependency = deps.Is(it.Path)
		st.Items = append(st.Items, *it)
		switch it.State {
		case "freed":
			st.FreedBytes += it.Bytes
			st.FreedItems++
		case "holding":
			st.HoldingBytes += it.Bytes
			st.HoldingItems++
		case "restored":
			st.RestoredItems++
			st.RestoredBytes += it.Bytes
			continue
		default:
			continue
		}
		st.ItemsCleaned++
		st.CleanedBytes += it.Bytes
		if it.Temp {
			st.TempItems++
			st.TempBytes += it.Bytes
		}
		if st.BiggestWin == nil || it.Bytes > st.BiggestWin.Bytes {
			c := *it
			st.BiggestWin = &c
		}
		for _, g := range []struct {
			m    map[string]*Group
			name string
		}{{cats, it.Category}, {tiers, it.Tier}} {
			x := g.m[g.name]
			if x == nil {
				x = &Group{Name: g.name}
				g.m[g.name] = x
			}
			x.Items++
			x.Bytes += it.Bytes
			if it.State == "freed" {
				x.Freed += it.Bytes
			} else {
				x.Held += it.Bytes
			}
		}
	}
	st.Cleanups = len(batches)
	for _, m := range []map[string]*Group{cats, tiers} {
		var gs []Group
		for _, g := range m {
			gs = append(gs, *g)
		}
		sort.Slice(gs, func(i, j int) bool { return gs[i].Bytes > gs[j].Bytes })
		if m == nil {
			continue
		}
		if len(gs) > 0 && gs[0].Name == "" {
		}
		if isCats(m, cats) {
			st.ByCategory = append(st.ByCategory, gs...)
		} else {
			st.ByTier = append(st.ByTier, gs...)
		}
	}
	set := LoadSettings()
	st.MinutesPerItem = set.MinutesPerItem
	st.TimeSavedMin = float64(st.ItemsCleaned) * set.MinutesPerItem
	st.PricePerGB = set.PricePerGB
	if set.PricePerGB != nil {
		c := float64(st.FreedBytes) / 1e9 * *set.PricePerGB
		st.CostSaved = &c
	}
	st.TimelineUnit = "week"
	st.Timeline = timeline(st.Items, now)
	if !st.TrackingSince.IsZero() {
		st.Notes = append(st.Notes, "tracking since "+st.TrackingSince.Local().Format("Jan 2, 2006"))
	}
	if st.TempItems > 0 {
		st.Notes = append(st.Notes, "temp items may be cleared by macOS anyway (it clears unused temp files after 3 days); they are counted apart")
	}
	if st.ItemsCleaned > 0 {
		st.Notes = append(st.Notes, DFNote)
	}
	if st.Backfilled > 0 {
		st.Notes = append(st.Notes, "some items were rebuilt from holding manifests")
	}
	unknownVia := false
	for _, it := range st.Items {
		if it.Via == "" {
			unknownVia = true
		}
	}
	if unknownVia && len(st.Items) > 0 {
		st.Notes = append(st.Notes, "older events don't record which command (clean, rm or quick) moved them")
	}
	return st
}

func isCats(m, cats map[string]*Group) bool {
	return len(m) == len(cats) && sameMap(m, cats)
}

func sameMap(a, b map[string]*Group) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func weekStart(t time.Time) time.Time {
	t = t.Local()
	d := (int(t.Weekday()) + 6) % 7
	return time.Date(t.Year(), t.Month(), t.Day()-d, 0, 0, 0, 0, t.Location())
}

func timeline(items []Item, now time.Time) []Bucket {
	out := []Bucket{}
	var first time.Time
	for _, it := range items {
		if it.State == "restored" || it.State == "unknown" || it.MovedAt.IsZero() {
			continue
		}
		if first.IsZero() || it.MovedAt.Before(first) {
			first = it.MovedAt
		}
	}
	if first.IsZero() {
		return out
	}
	idx := map[string]int{}
	for w := weekStart(first); !w.After(now); w = w.AddDate(0, 0, 7) {
		idx[w.Format("2006-01-02")] = len(out)
		out = append(out, Bucket{Start: w.Format("2006-01-02")})
		if len(out) > 520 {
			break
		}
	}
	for _, it := range items {
		if it.State == "restored" || it.State == "unknown" || it.MovedAt.IsZero() {
			continue
		}
		if i, ok := idx[weekStart(it.MovedAt).Format("2006-01-02")]; ok {
			out[i].Moved += it.Bytes
		}
		if it.State == "freed" {
			if i, ok := idx[weekStart(it.StateAt).Format("2006-01-02")]; ok {
				out[i].Freed += it.Bytes
			}
		}
	}
	if len(out) > 12 {
		out = out[len(out)-12:]
	}
	return out
}
