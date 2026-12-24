package storage

import (
	"context"
	"os"
	"path/filepath"
	"sort"
)

// Folder is one top-level entry on an allowed other volume (report only).
type Folder struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	Unreadable bool   `json:"unreadable,omitempty"`
	Partial    bool   `json:"partial,omitempty"`
}

// VolumeTop is what busboy found on one other volume the user allowed.
// It is report-only: nothing on another volume is ever moved or deleted.
type VolumeTop struct {
	Name     string   `json:"name"`
	Mount    string   `json:"mount"`
	Capacity int64    `json:"capacity"`
	Used     int64    `json:"used"`
	Top      []Folder `json:"top"`
	Counted  int64    `json:"counted_bytes"`
	Partial  bool     `json:"partial,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// systemDirs are volume bookkeeping folders macOS keeps at a volume's top.
var systemDirs = map[string]bool{".Spotlight-V100": true, ".fseventsd": true, ".Trashes": true, ".DocumentRevisions-V100": true,
	".TemporaryItems": true, ".PKInstallSandboxManager-SystemSoftware": true, ".HFS+ Private Directory Data\r": true}

// Tops sizes the top-level folders of mount, read-only (DU: lstat only, never
// leaves the volume's device, symlinks not followed), biggest first. Loose
// files at the top count as one "files at the top" entry. It stops when ctx
// ends and marks the result partial.
func Tops(ctx context.Context, mount string, max int) ([]Folder, bool) {
	dev := DeviceOf(mount)
	ents, err := os.ReadDir(mount)
	if err != nil || dev == 0 {
		return nil, true
	}
	var out []Folder
	var loose int64
	partial := false
	for _, e := range ents {
		if ctx.Err() != nil {
			partial = true
			break
		}
		if systemDirs[e.Name()] {
			continue
		}
		p := filepath.Join(mount, e.Name())
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !e.IsDir() {
			if fi, err := e.Info(); err == nil {
				loose += fi.Size()
			}
			continue
		}
		s := DU(ctx, p, dev)
		if s.Missing {
			continue
		}
		out = append(out, Folder{Name: e.Name(), Path: p, Bytes: s.Bytes, Unreadable: s.Unreadable, Partial: s.Partial})
		if s.Partial || ctx.Err() != nil {
			partial = true
		}
	}
	if loose > 0 {
		out = append(out, Folder{Name: "files at the top", Path: mount, Bytes: loose})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	if max > 0 && len(out) > max {
		rest := Folder{Name: "everything else", Path: mount}
		for _, f := range out[max-1:] {
			rest.Bytes += f.Bytes
		}
		out = append(out[:max-1], rest)
	}
	return out, partial
}
