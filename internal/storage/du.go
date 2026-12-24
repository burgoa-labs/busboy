package storage

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
)

// DeviceOf returns the device id of path (0 if unknown).
func DeviceOf(path string) uint64 {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// DU measures a folder read-only: lstat only, symlinks never followed,
// hardlinks counted once, and it never crosses onto another device. A path
// that is not on device dev is refused (Missing), so a call can never walk
// an external volume.
func DU(ctx context.Context, path string, dev uint64) Size {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return Size{Missing: true}
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || (dev != 0 && uint64(st.Dev) != dev) {
		return Size{Missing: true}
	}
	if _, err := os.ReadDir(path); err != nil {
		return Size{Unreadable: true}
	}
	var total atomic.Int64
	var partial atomic.Bool
	var mu sync.Mutex
	seen := map[[2]uint64]bool{}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	var walk func(p string)
	walk = func(p string) {
		if ctx.Err() != nil {
			partial.Store(true)
			return
		}
		ents, err := os.ReadDir(p)
		if err != nil {
			partial.Store(true)
			return
		}
		for _, e := range ents {
			cp := filepath.Join(p, e.Name())
			cfi, err := os.Lstat(cp)
			if err != nil {
				continue
			}
			cst, _ := cfi.Sys().(*syscall.Stat_t)
			if cst != nil && uint64(cst.Dev) != uint64(st.Dev) {
				continue
			}
			if cst != nil {
				if cst.Nlink > 1 && !cfi.IsDir() {
					k := [2]uint64{uint64(cst.Dev), uint64(cst.Ino)}
					mu.Lock()
					dup := seen[k]
					seen[k] = true
					mu.Unlock()
					if dup {
						continue
					}
				}
				total.Add(int64(cst.Blocks) * 512)
			}
			if cfi.IsDir() {
				select {
				case sem <- struct{}{}:
					wg.Add(1)
					go func() { defer RecordPanic(); defer wg.Done(); defer func() { <-sem }(); walk(cp) }()
				default:
					walk(cp)
				}
			}
		}
	}
	total.Add(int64(st.Blocks) * 512)
	walk(path)
	wg.Wait()
	return Size{Bytes: total.Load(), Partial: partial.Load()}
}

// RecordPanic, when set by the command, records a panic in a background
// goroutine (see core.RecordPanic).
var RecordPanic = func() {}
