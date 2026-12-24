package docker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// HostDisk is Docker Desktop's disk image on the Mac: where it is, how much
// of the disk it actually uses, and the limit it can grow to. busboy only
// stats this one file (and reads Docker Desktop's settings file for its
// location); it never lists or walks the folder, which may be on an external
// volume busboy must not touch.
type HostDisk struct {
	Location       string `json:"location"`        // folder Docker Desktop keeps its VM disk in
	Image          string `json:"image"`           // the disk image file
	OnDiskBytes    int64  `json:"on_disk_bytes"`   // blocks actually allocated
	LimitBytes     int64  `json:"limit_bytes"`     // apparent size: the disk size limit
	External       bool   `json:"external"`        // lives under /Volumes
	SettingsSource string `json:"settings_source"` // settings file, or "default location"
	Note           string `json:"note,omitempty"`
}

// HomeDir is swapped by tests.
var HomeDir = os.UserHomeDir

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// settingsDataFolder reads dataFolder from Docker Desktop's settings, if the
// file is readable. macOS privacy settings can deny it; then the default is used.
func settingsDataFolder(home string) (string, string) {
	for _, name := range []string{"settings-store.json", "settings.json"} {
		p := filepath.Join(home, "Library", "Group Containers", "group.com.docker", name)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if s, _ := m["dataFolder"].(string); s != "" {
			return expandHome(s, home), "~/" + filepath.Join("Library", "Group Containers", "group.com.docker", name)
		}
	}
	return "", ""
}

// FindHostDisk locates Docker Desktop's disk image and stats that one file.
func FindHostDisk() *HostDisk {
	home, err := HomeDir()
	if err != nil {
		return nil
	}
	dir, src := settingsDataFolder(home)
	if dir == "" {
		dir, src = filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms", "0", "data"), "default location"
	}
	img := filepath.Join(dir, "Docker.raw")
	if fi, err := os.Lstat(img); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if t, err := filepath.EvalSymlinks(img); err == nil {
			img = t
		}
	}
	fi, err := os.Stat(img)
	if err != nil {
		return &HostDisk{Location: dir, Image: img, SettingsSource: src, External: strings.HasPrefix(img, "/Volumes/"),
			Note: "Docker's disk image wasn't found at this location."}
	}
	h := &HostDisk{Location: filepath.Dir(img), Image: img, LimitBytes: fi.Size(), SettingsSource: src,
		External: strings.HasPrefix(img, "/Volumes/")}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		h.OnDiskBytes = int64(st.Blocks) * 512
	}
	return h
}

// IsDockerData reports whether path is Docker's own data (or inside it):
// Docker Desktop's container, its group container, ~/.docker, Docker
// Desktop's caches, any Docker.raw, and Docker's data folder wherever the
// settings put it. These are never removable app data.
func IsDockerData(path string) bool {
	home, err := HomeDir()
	if err != nil || path == "" {
		return false
	}
	p := filepath.Clean(path)
	if filepath.Base(p) == "Docker.raw" {
		return true
	}
	roots := []string{
		filepath.Join(home, "Library", "Containers", "com.docker.docker"),
		filepath.Join(home, "Library", "Group Containers", "group.com.docker"),
		filepath.Join(home, ".docker"),
		filepath.Join(home, "Library", "Caches", "Docker Desktop"),
		filepath.Join(home, "Library", "Caches", "com.docker.docker"),
		filepath.Join(home, "Library", "Application Support", "Docker Desktop"),
	}
	if dir, _ := settingsDataFolder(home); dir != "" {
		roots = append(roots, dir)
	}
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
