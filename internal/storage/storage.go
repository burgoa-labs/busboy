// Package storage builds an all-volumes view like the Storage page in macOS
// System Settings. It only reads capacity numbers from the system (statfs,
// diskutil, Foundation volume keys) and never walks, indexes or opens files
// on any volume other than the startup disk.
package storage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
)

// SchemaVersion of the storage JSON.
const SchemaVersion = "busboy.storage.v1"

// Basis says where a number comes from.
const (
	Measured    = "measured"     // read from the system or counted file by file
	Estimated   = "estimated"    // folder walk that approximates Apple's category
	Remainder   = "remainder"    // used space minus every other category
	NotMeasured = "not_measured" // protected folder; its bytes fall into System Data
)

// Volume is one mounted volume. Numbers come from the system, never a walk.
type Volume struct {
	Name           string `json:"name"`
	Mount          string `json:"mount"`
	Device         string `json:"device"`
	FS             string `json:"fs"`
	Kind           string `json:"kind"` // internal, external, image, network
	Emoji          string `json:"emoji"`
	Boot           bool   `json:"boot"`
	ReadOnly       bool   `json:"read_only"`
	Bus            string `json:"bus,omitempty"`
	Capacity       int64  `json:"capacity"`
	Free           int64  `json:"free"`
	Purgeable      int64  `json:"purgeable"`
	PurgeableBasis string `json:"purgeable_basis"`
	Used           int64  `json:"used"` // capacity - free - purgeable, as macOS shows it
	// Allowed: the user allowed busboy to walk this volume (report only). Top is
	// what it found at the volume's top level; other volumes stay capacity-only.
	Allowed    bool     `json:"allowed,omitempty"`
	Top        []Folder `json:"top,omitempty"`
	TopPartial bool     `json:"top_partial,omitempty"`
}

// Category is one slice of the startup disk's used space.
type Category struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Emoji string   `json:"emoji"`
	Bytes int64    `json:"bytes"`
	Basis string   `json:"basis"`
	Note  string   `json:"note,omitempty"`
	Paths []string `json:"paths,omitempty"`
}

// Group is one of Busboy's own categories with what can be cleared.
type Group struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Emoji     string `json:"emoji"`
	Bytes     int64  `json:"bytes"`
	Removable int64  `json:"removable"`
	Review    int64  `json:"review"`
}

// ScanTotals mirrors scan.Totals for the Storage view. Safe is safe to clear
// (removable and not protected); HeldBack is removable but held back by a
// protection, as in bb scan and bb now.
type ScanTotals struct {
	SafeBytes     int64 `json:"safe_bytes"`
	SafeItems     int   `json:"safe_items"`
	HeldBackBytes int64 `json:"held_back_bytes"`
	HeldBackItems int   `json:"held_back_items"`
	ReviewBytes   int64 `json:"review_bytes"`
	ReviewItems   int   `json:"review_items"`
	KeepBytes     int64 `json:"keep_bytes"`
	KeepItems     int   `json:"keep_items"`
}

// Report is the whole Storage view.
type Report struct {
	Schema string `json:"schema"`
	// OK is false, Incomplete true and Error says why when the home walk or
	// the safety scan is partial or home could not be listed.
	OK         bool       `json:"ok"`
	Incomplete bool       `json:"incomplete"`
	Error      string     `json:"error,omitempty"`
	Volumes    []Volume   `json:"volumes"`
	BootUsed   int64      `json:"boot_used"`
	Categories []Category `json:"categories"`
	Busboy     []Group    `json:"busboy,omitempty"`
	BusboyRoot string     `json:"busboy_root,omitempty"`
	// ScanTotals is the same per-tier total bb scan and bb now print (top-level
	// scan items). The per-group removable/review bytes only count scan items
	// whose path is exactly a By type entry, so they can be lower.
	ScanTotals *ScanTotals `json:"scan_totals,omitempty"`
	// Swap is macOS swap usage, information only (busboy never touches swap).
	Swap  *Swap    `json:"swap,omitempty"`
	Notes []string `json:"notes,omitempty"`
}

// Def is a macOS-style category measured by walking folders on the startup disk.
type Def struct {
	ID, Label, Emoji string
	Paths            []string // ~ is expanded
}

// Defs mirror the categories in System Settings > General > Storage.
func Defs() []Def {
	return []Def{
		{"applications", "Applications", "🧩", []string{"/Applications", "~/Applications"}},
		{"documents", "Documents", "📄", []string{"~/Documents", "~/Desktop", "~/Downloads"}},
		{"developer", "Developer", "🛠️", []string{"~/Library/Developer", "/Library/Developer"}},
		{"mail", "Mail", "✉️", []string{"~/Library/Mail"}},
		{"messages", "Messages", "💬", []string{"~/Library/Messages"}},
		{"photos", "Photos", "🖼️", []string{"~/Pictures"}},
		{"icloud", "iCloud Drive", "☁️", []string{"~/Library/Mobile Documents"}},
	}
}

// MeasurePaths lists every folder the categories need, expanded.
func MeasurePaths() []string {
	var out []string
	for _, d := range Defs() {
		for _, p := range d.Paths {
			out = append(out, filepath.Clean(core.ExpandHome(p)))
		}
	}
	return out
}

// Size is a measured folder.
type Size struct {
	Bytes      int64
	Unreadable bool
	Partial    bool
	Missing    bool
}

// APFSVolume is one volume in the startup disk's APFS container.
type APFSVolume struct {
	Name  string
	Roles []string
	InUse int64
}

// Inputs is everything Compose needs; all of it was read, none invented.
type Inputs struct {
	Volumes  []Volume
	BootAPFS []APFSVolume // volumes sharing the startup disk's container
	Sizes    map[string]Size
}

var macOSRoles = map[string]bool{"System": true, "Preboot": true, "Recovery": true, "Update": true}

// Compose turns measurements into categories. The categories always add up to
// the startup disk's used space: System Data is the remainder.
func Compose(in Inputs) *Report {
	r := &Report{Schema: SchemaVersion, Volumes: in.Volumes}
	var boot *Volume
	for i := range r.Volumes {
		if r.Volumes[i].Boot {
			boot = &r.Volumes[i]
		}
	}
	if boot == nil {
		return r
	}
	r.BootUsed = boot.Used
	var sum int64
	// macOS: the sealed system volume plus its boot, recovery and update volumes.
	var mac int64
	var macNames []string
	for _, v := range in.BootAPFS {
		for _, role := range v.Roles {
			if macOSRoles[role] {
				mac += v.InUse
				macNames = append(macNames, v.Name+" ("+role+")")
				break
			}
		}
	}
	for _, d := range Defs() {
		c := Category{ID: d.ID, Label: d.Label, Emoji: d.Emoji, Basis: Estimated}
		var prot []string
		for _, p := range d.Paths {
			p = filepath.Clean(core.ExpandHome(p))
			s, ok := in.Sizes[p]
			if !ok || s.Missing {
				continue
			}
			c.Paths = append(c.Paths, p)
			if s.Unreadable {
				prot = append(prot, p)
				continue
			}
			c.Bytes += s.Bytes
			if s.Partial {
				c.Note = "Some folders inside are protected by macOS, so this is a lower bound."
			}
		}
		if len(prot) > 0 && c.Bytes == 0 {
			c.Basis = NotMeasured
			c.Note = "Protected by macOS privacy settings. Give your terminal Full Disk Access to measure it. Until then its bytes count as System Data."
		} else if len(prot) > 0 {
			c.Note = "Part of it is protected by macOS privacy settings, so this is a lower bound."
		}
		sum += c.Bytes
		r.Categories = append(r.Categories, c)
	}
	mc := Category{ID: "macos", Label: "macOS", Emoji: "🍎", Bytes: mac, Basis: Measured,
		Note: "APFS volumes: " + strings.Join(macNames, ", ")}
	if len(macNames) == 0 {
		mc.Basis = NotMeasured
		mc.Note = "Could not read the APFS volume list."
	}
	sum += mc.Bytes
	r.Categories = append(r.Categories, mc)
	rest := boot.Used - sum
	sd := Category{ID: "system_data", Label: "System Data", Emoji: "⚙️", Bytes: rest, Basis: Remainder,
		Note: "Everything else: other folders in your home and Library, caches, swap (VM volume), logs, snapshots, and any protected folder above."}
	if rest < 0 {
		sd.Bytes = 0
		r.Notes = append(r.Notes, "The folder estimates add up to more than the used space (APFS clones and shared blocks are counted once per folder), so System Data shows 0.")
	}
	r.Categories = append(r.Categories, sd)
	sort.SliceStable(r.Categories, func(i, j int) bool { return r.Categories[i].Bytes > r.Categories[j].Bytes })
	return r
}

// Emoji for a volume kind.
func Emoji(kind string) string {
	switch kind {
	case "internal":
		return "💻"
	case "image":
		return "💿"
	case "network":
		return "🌐"
	}
	return "💽"
}

// GroupEmoji for Busboy's By type groups.
func GroupEmoji(id string) string {
	m := map[string]string{"caches": "💨", "dependencies": "📦", "build": "🏗️", "docker_vms": "🐳", "ai_agents": "🤖",
		"logs_temp": "🧾", "downloads": "⬇️", "large_files": "🐘", "app_data": "🗄️", "other": "❔"}
	if e, ok := m[id]; ok {
		return e
	}
	return "📁"
}

// Probe reads volume information from the system.
type Probe struct{ R core.Runner }

// Volumes lists user-visible mounted volumes with capacity numbers.
func (p Probe) Volumes(ctx context.Context) ([]Volume, []APFSVolume, []string) {
	var notes []string
	mounts := listMounts()
	var vols []Volume
	var bootContainer string
	for _, m := range mounts {
		v := Volume{Name: filepath.Base(m.on), Mount: m.on, Device: m.from, FS: m.fs, ReadOnly: m.ro, Boot: m.on == "/",
			Capacity: m.total, Free: m.avail, PurgeableBasis: "unknown"}
		info := p.info(ctx, m.on)
		if s, ok := info["VolumeName"].(string); ok && s != "" {
			v.Name = s
		}
		bus, _ := info["BusProtocol"].(string)
		v.Bus = bus
		internal, _ := info["Internal"].(bool)
		switch {
		case bus == "Disk Image":
			v.Kind = "image"
		case !m.local:
			v.Kind = "network"
		case internal || v.Boot:
			v.Kind = "internal"
		default:
			v.Kind = "external"
		}
		if v.Boot {
			if c, ok := info["APFSContainerReference"].(string); ok {
				bootContainer = c
			}
		}
		v.Emoji = Emoji(v.Kind)
		vols = append(vols, v)
	}
	// Purgeable space: what Foundation says is available for important use minus plain free space.
	if avail := p.important(ctx, vols); avail != nil {
		for i := range vols {
			if a, ok := avail[vols[i].Mount]; ok && a >= vols[i].Free {
				vols[i].Purgeable = a - vols[i].Free
				vols[i].PurgeableBasis = Estimated
			}
		}
	} else {
		notes = append(notes, "Purgeable space could not be read, so used space includes it.")
	}
	for i := range vols {
		vols[i].Used = vols[i].Capacity - vols[i].Free - vols[i].Purgeable
		if vols[i].Used < 0 {
			vols[i].Used = 0
		}
	}
	var apfs []APFSVolume
	if bootContainer != "" {
		apfs = p.apfs(ctx, bootContainer)
	}
	sort.SliceStable(vols, func(i, j int) bool {
		if vols[i].Boot != vols[j].Boot {
			return vols[i].Boot
		}
		return vols[i].Capacity > vols[j].Capacity
	})
	return vols, apfs, notes
}

func (p Probe) info(ctx context.Context, mount string) map[string]any {
	if p.R == nil {
		return nil
	}
	res, err := p.R.Run(ctx, "", "diskutil", "info", "-plist", mount)
	if err != nil {
		return nil
	}
	v, _ := ParsePlist(res.Stdout)
	m, _ := v.(map[string]any)
	return m
}

func (p Probe) apfs(ctx context.Context, container string) []APFSVolume {
	if p.R == nil {
		return nil
	}
	res, err := p.R.Run(ctx, "", "diskutil", "apfs", "list", "-plist")
	if err != nil {
		return nil
	}
	v, _ := ParsePlist(res.Stdout)
	root, _ := v.(map[string]any)
	cs, _ := root["Containers"].([]any)
	var out []APFSVolume
	for _, c := range cs {
		cm, _ := c.(map[string]any)
		if cm["ContainerReference"] != container {
			continue
		}
		vs, _ := cm["Volumes"].([]any)
		for _, x := range vs {
			vm, _ := x.(map[string]any)
			a := APFSVolume{}
			a.Name, _ = vm["Name"].(string)
			a.InUse = toInt(vm["CapacityInUse"])
			rs, _ := vm["Roles"].([]any)
			for _, r := range rs {
				if s, ok := r.(string); ok {
					a.Roles = append(a.Roles, s)
				}
			}
			out = append(out, a)
		}
	}
	return out
}

// important asks Foundation (through osascript, read-only) for each volume's
// "available for important usage", which includes purgeable space.
func (p Probe) important(ctx context.Context, vols []Volume) map[string]int64 {
	if p.R == nil || len(vols) == 0 {
		return nil
	}
	var mounts []string
	for _, v := range vols {
		mounts = append(mounts, v.Mount)
	}
	mj, _ := json.Marshal(mounts)
	script := "ObjC.import('Foundation');var o={};" + string(mj) + ".forEach(function(p){var u=$.NSURL.fileURLWithPath(p);" +
		"var k='NSURLVolumeAvailableCapacityForImportantUsageKey';var v=u.resourceValuesForKeysError($([k]),null);" +
		"if(v){var x=ObjC.unwrap(v.objectForKey(k));if(x!==undefined)o[p]=x;}});JSON.stringify(o)"
	res, err := p.R.Run(ctx, "", "osascript", "-l", "JavaScript", "-e", script)
	if err != nil {
		return nil
	}
	var raw map[string]float64
	if json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &raw) != nil {
		return nil
	}
	out := map[string]int64{}
	for k, v := range raw {
		out[k] = int64(v)
	}
	return out
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

type mount struct {
	on, from, fs        string
	total, avail        int64
	ro, local, nobrowse bool
}

// Swap is macOS swap usage (sysctl vm.swapusage), information only.
type Swap struct {
	UsedBytes  int64  `json:"used_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Note       string `json:"note"`
}

// SwapNote explains swap in one line; busboy never offers to delete it.
const SwapNote = "macOS creates and frees swap itself; it shrinks after you quit memory-heavy apps or restart. busboy never touches it."
