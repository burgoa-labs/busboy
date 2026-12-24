package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// Other volumes: off by default. busboy reads every volume's capacity, but it
// walks another volume only after you allow it (settings "volumes"), and then
// only to report: map, scan and storage show what is there; cleanup on other
// volumes is refused ("coming later").

// probeVolumes lists mounted volumes with capacity numbers (no walking).
// Tests swap it for fixed volumes.
var probeVolumes = func(ctx context.Context) ([]storage.Volume, []storage.APFSVolume, []string) {
	return storage.Probe{R: core.RealRunner{}}.Volumes(ctx)
}

const comingLater = "cleaning other volumes is coming later; busboy only reports on them"

func allowedVolumes() []string { return loadSettings().Volumes }

// allowedVolumeOf returns the allowed volume that holds path, or "".
func allowedVolumeOf(path string) string {
	path = filepath.Clean(path)
	for _, v := range allowedVolumes() {
		for _, w := range []string{v, core.Canonical(v)} { // /var vs /private/var and similar
			if path == w || strings.HasPrefix(path, w+"/") {
				return v
			}
		}
	}
	return ""
}

// otherMounted returns the allowed volumes that are mounted now, as probed.
func otherMounted(ctx context.Context) []storage.Volume {
	allow := map[string]bool{}
	for _, v := range allowedVolumes() {
		allow[v] = true
	}
	if len(allow) == 0 {
		return nil
	}
	vols, _, _ := probeVolumes(ctx)
	var out []storage.Volume
	for _, v := range vols {
		if !v.Boot && allow[filepath.Clean(v.Mount)] {
			out = append(out, v)
		}
	}
	return out
}

// otherVolumeTops sizes the top folders of each allowed, mounted volume
// (report only), with a time limit per volume.
func otherVolumeTops(per time.Duration) []storage.VolumeTop {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	vols := otherMounted(ctx)
	cancel()
	var out []storage.VolumeTop
	for _, v := range vols {
		c, cancel := context.WithTimeout(context.Background(), per)
		top, partial := storage.Tops(c, v.Mount, 8)
		cancel()
		vt := storage.VolumeTop{Name: v.Name, Mount: v.Mount, Capacity: v.Capacity, Used: v.Used, Top: top, Partial: partial}
		for _, f := range top {
			vt.Counted += f.Bytes
		}
		if partial {
			vt.Note = "time limit reached or some folders unreadable; sizes are partial"
		}
		out = append(out, vt)
	}
	return out
}

func printOtherVolumes(w io.Writer, ov []storage.VolumeTop) {
	if len(ov) == 0 {
		return
	}
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Other volumes (report only)")
	for _, v := range ov {
		fmt.Fprintf(w, "  %s  %s · %s of %s used\n", v.Name, v.Mount, core.HumanBytes(v.Used), core.HumanBytes(v.Capacity))
		for _, f := range v.Top {
			fmt.Fprintf(w, "    %10s  %s\n", core.HumanBytes(f.Bytes), f.Name)
		}
		if v.Note != "" {
			fmt.Fprintln(w, "    "+v.Note)
		}
	}
	fmt.Fprintln(w, "  Nothing on other volumes is moved: "+comingLater+".")
}

type volumeRow struct {
	Name     string `json:"name"`
	Mount    string `json:"mount"`
	Kind     string `json:"kind"`
	Boot     bool   `json:"boot"`
	ReadOnly bool   `json:"read_only"`
	Capacity int64  `json:"capacity"`
	Used     int64  `json:"used"`
	Free     int64  `json:"free"`
	Allowed  bool   `json:"allowed"`
	Mounted  bool   `json:"mounted"`
	State    string `json:"state"` // startup disk, allowed (report only), capacity only, allowed (not mounted)
}

func volumeList() []volumeRow {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	vols, _, _ := probeVolumes(ctx)
	allow := map[string]bool{}
	for _, v := range allowedVolumes() {
		allow[v] = true
	}
	var rows []volumeRow
	seen := map[string]bool{}
	for _, v := range vols {
		m := filepath.Clean(v.Mount)
		r := volumeRow{Name: v.Name, Mount: v.Mount, Kind: v.Kind, Boot: v.Boot, ReadOnly: v.ReadOnly, Capacity: v.Capacity, Used: v.Used, Free: v.Free + v.Purgeable, Mounted: true}
		switch {
		case v.Boot:
			r.State = "startup disk"
		case allow[m]:
			r.Allowed, r.State = true, "allowed (report only)"
		default:
			r.State = "capacity only"
		}
		seen[m] = true
		rows = append(rows, r)
	}
	var gone []string
	for v := range allow {
		if !seen[v] {
			gone = append(gone, v)
		}
	}
	sort.Strings(gone)
	for _, v := range gone {
		rows = append(rows, volumeRow{Name: filepath.Base(v), Mount: v, Allowed: true, State: "allowed (not mounted)"})
	}
	return rows
}

func runVolumes(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "allow" || args[0] == "deny") {
		return runVolumesSet(args[0] == "allow", args[1:], stdout, stderr)
	}
	fs := newFlags("volumes", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.volumes.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.volumes.v1", *asJSON) {
		return 2
	}
	// The allowed list is settings.json's volumes.
	usageChecked()
	if code, stop := settingsGate(stdout, stderr, "volumes", "busboy.volumes.v1", *asJSON); stop {
		return code
	}
	rows := volumeList()
	if *asJSON {
		return writeJSON(stdout, map[string]any{"schema": "busboy.volumes.v1", "volumes": rows, "allowed": allowedVolumes(),
			"note": "Allowed volumes are walked by map, scan and storage as report only. " + comingLater + "."})
	}
	fmt.Fprintln(stdout, "busboy volumes")
	for _, r := range rows {
		size := ""
		if r.Mounted {
			size = core.HumanBytes(r.Used) + " of " + core.HumanBytes(r.Capacity)
		}
		mark := " "
		if r.Allowed {
			mark = "✓"
		}
		fmt.Fprintf(stdout, "  %s %-22s %-34s %-20s %s\n", mark, r.Name, r.Mount, size, r.State)
	}
	fmt.Fprintln(stdout, "")
	fmt.Fprintln(stdout, "Other volumes get only their capacity read until you allow them:")
	fmt.Fprintln(stdout, "  "+prog()+" volumes allow \"/Volumes/Name\"   (map, scan and storage then show what's there, report only)")
	fmt.Fprintln(stdout, "  "+prog()+" volumes deny \"/Volumes/Name\"")
	fmt.Fprintln(stdout, "Cleanup there is refused: "+comingLater+".")
	return 0
}

func runVolumesSet(allow bool, args []string, stdout, stderr io.Writer) int {
	verb := "deny"
	if allow {
		verb = "allow"
	}
	fs := newFlags("volumes "+verb, stderr)
	if !parseCmd(fs, args, stdout, "") {
		return 2
	}
	if fs.NArg() != 1 {
		return usageErr(stderr, "volumes "+verb, "give one volume, like \"/Volumes/Name\"")
	}
	// The one path checker every command uses: "." and ".." are
	// followed like the system follows them, never cleaned lexically, and a
	// path that can't be followed is refused. A volume that is not mounted
	// now may still be denied by its path.
	u, err := core.ResolveUserPath(fs.Arg(0), core.PathMode{MissingParents: true})
	if err != nil {
		return usageErr(stderr, "volumes "+verb, resolveWhy(fs.Arg(0), err))
	}
	p := u.Path
	if allow {
		if p == "/" {
			return usageErr(stderr, "volumes allow", "the startup disk is always mapped; nothing to allow")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		vols, _, _ := probeVolumes(ctx)
		cancel()
		// A mount is matched where it really is (the system may list it
		// through a link, /var for /private/var) and saved as listed.
		ok := false
		for _, v := range vols {
			if !v.Boot && (filepath.Clean(v.Mount) == p || core.Canonical(v.Mount) == p) {
				ok, p = true, filepath.Clean(v.Mount)
				break
			}
		}
		if !ok {
			return usageErr(stderr, "volumes allow", fmt.Sprintf("%s isn't a mounted volume (%s volumes lists them)", p, prog()))
		}
	}
	usageChecked()
	// The list is read and changed inside the locked update, so two runs at
	// once can't drop each other's entry.
	if err := clean.UpdateSettings(func(s map[string]any) {
		next := editVolumes(s["volumes"], p, allow)
		if len(next) == 0 {
			delete(s, "volumes")
		} else {
			s["volumes"] = next
		}
	}); err != nil {
		fmt.Fprintln(stderr, prog()+" volumes: "+err.Error())
		failErr(err) // a refused write is bad_json, locked or permission, never other
		return 1
	}
	if allow {
		fmt.Fprintf(stdout, "Allowed %s (report only). %s map %q, %s scan and %s storage now show what's there.\n", p, prog(), p, prog(), prog())
		fmt.Fprintln(stdout, "Nothing there is ever moved: "+comingLater+". Undo with: "+prog()+" volumes deny "+fmt.Sprintf("%q", p))
	} else {
		fmt.Fprintf(stdout, "%s is back to capacity only.\n", p)
	}
	return 0
}

// editVolumes returns the saved volumes list (settings' raw value, read as
// loadSettings reads it) with p added (allow) or removed.
func editVolumes(raw any, p string, allow bool) []string {
	var next []string
	list, _ := raw.([]any)
	for _, x := range list {
		v, ok := x.(string)
		if !ok {
			continue
		}
		// A saved entry is dropped when it is p as listed or where it
		// really is (it may have been saved as the system lists the mount).
		if v = filepath.Clean(v); filepath.IsAbs(v) && v != "/" && v != p && !slices.Contains(next, v) && (allow || core.Canonical(v) != p) {
			next = append(next, v)
		}
	}
	if allow {
		next = append(next, p)
	}
	sort.Strings(next)
	return next
}

// mapVolumeCheck decides whether busboy map may walk root. Another volume is
// walked only when allowed, and then as report only (no verdicts, no actions).
func mapVolumeCheck(root string) (reportOnly bool, err error) {
	if allowedVolumeOf(root) != "" {
		return true, nil
	}
	home, _ := os.UserHomeDir()
	other := onExternal(root)
	if !other {
		d := storage.DeviceOf(root)
		other = d != 0 && d != storage.DeviceOf(home) && d != storage.DeviceOf("/")
	}
	if !other {
		return false, nil
	}
	if allowedVolumeOf(root) == "" {
		return false, fmt.Errorf("%s is on another volume. busboy only maps other volumes you allow: %s volumes allow \"<volume>\" (%s volumes lists them)", root, prog(), prog())
	}
	return true, nil
}
