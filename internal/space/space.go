// Package space reads free disk space the way macOS Settings shows it:
// "available" includes purgeable space. It asks Foundation through
// osascript (no cgo) and falls back to statfs when that isn't possible.
package space

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Result is one free-space reading.
type Result struct {
	Available int64  `json:"available_bytes"` // what macOS Settings calls available (includes purgeable)
	Plain     int64  `json:"plain_free_bytes"`
	Total     int64  `json:"total_bytes"`
	Source    string `json:"source"` // "macos_available" or "statfs"
}

// Statfs returns plain free space and total bytes.
func Statfs(path string) (free, total int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}

// Important asks macOS for the "available for important usage" capacity of path.
// Swappable for tests.
var Important = importantUsage

// GOOS is swappable for tests.
var GOOS = runtime.GOOS

func importantUsage(path string) (int64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pj, _ := json.Marshal(path)
	script := "ObjC.import('Foundation');var u=$.NSURL.fileURLWithPath(" + string(pj) + ");" +
		"var k='NSURLVolumeAvailableCapacityForImportantUsageKey';var v=u.resourceValuesForKeysError($([k]),null);" +
		"var o=null;if(v){var x=ObjC.unwrap(v.objectForKey(k));if(x!==undefined)o=x;}JSON.stringify(o)"
	out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script).Output()
	if err != nil {
		return 0, false
	}
	var n *float64
	if json.Unmarshal([]byte(strings.TrimSpace(string(out))), &n) != nil || n == nil || *n <= 0 {
		return 0, false
	}
	return int64(*n), true
}

// Read returns the available space for the volume holding path.
func Read(path string) Result {
	free, total := Statfs(path)
	r := Result{Available: free, Plain: free, Total: total, Source: "statfs"}
	if GOOS == "darwin" {
		if a, ok := Important(path); ok && a >= free {
			r.Available, r.Source = a, "macos_available"
		}
	}
	return r
}

// Swap is macOS's swap usage (sysctl vm.swapusage). It is information only:
// macOS creates and frees swap files itself, and busboy never touches them.
type Swap struct {
	Used  int64 `json:"used_bytes"`
	Total int64 `json:"total_bytes"`
}

// SwapUsage reads swap; ok=false off macOS or when sysctl fails. Swappable for tests.
var SwapUsage = func() (Swap, bool) {
	if GOOS != "darwin" {
		return Swap{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.swapusage").Output()
	if err != nil {
		return Swap{}, false
	}
	return ParseSwap(string(out))
}

// ParseSwap parses "total = 12288.00M  used = 11458.19M  free = 829.81M  (encrypted)".
func ParseSwap(s string) (Swap, bool) {
	var sw Swap
	f := strings.Fields(s)
	got := 0
	for i := 0; i+2 < len(f); i++ {
		if f[i+1] != "=" {
			continue
		}
		n, ok := parseMB(f[i+2])
		if !ok {
			continue
		}
		switch f[i] {
		case "total":
			sw.Total, got = n, got+1
		case "used":
			sw.Used, got = n, got+1
		}
	}
	return sw, got == 2
}

func parseMB(v string) (int64, bool) {
	mult := float64(1)
	switch {
	case strings.HasSuffix(v, "K"):
		mult, v = 1<<10, strings.TrimSuffix(v, "K")
	case strings.HasSuffix(v, "M"):
		mult, v = 1<<20, strings.TrimSuffix(v, "M")
	case strings.HasSuffix(v, "G"):
		mult, v = 1<<30, strings.TrimSuffix(v, "G")
	}
	x, err := strconv.ParseFloat(v, 64)
	if err != nil || x < 0 {
		return 0, false
	}
	return int64(x * mult), true
}
