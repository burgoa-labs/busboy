package core

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// SizeInfo is the result of walking an item.
type SizeInfo struct {
	Bytes        int64
	Complete     bool
	NewestMTime  int64 // unix seconds
	HasNestedGit bool  // a .git entry somewhere below the top level
	Errors       int
	// ContentNs is the newest modification or inode change time of
	// anything inside, in nanoseconds. An edit that keeps the size the same
	// still moves it, so a move can tell the content changed.
	ContentNs int64
}

// Measure walks path (no symlink following), summing on-disk bytes once per
// inode and tracking the newest mtime. It stops early when ctx expires.
func Measure(ctx context.Context, path string) SizeInfo {
	info := SizeInfo{Complete: true}
	seen := map[[2]uint64]bool{}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			info.Complete = false
			return filepath.SkipAll
		}
		if err != nil {
			info.Errors++
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p != path && d.Name() == ".git" && filepath.Dir(p) != path {
			info.HasNestedGit = true
		}
		fi, err := os.Lstat(p)
		if err != nil {
			info.Errors++
			return nil
		}
		if mt := fi.ModTime().Unix(); mt > info.NewestMTime {
			info.NewestMTime = mt
		}
		if ns := fi.ModTime().UnixNano(); ns > info.ContentNs {
			info.ContentNs = ns
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			if ns := ctimeNs(st); ns > info.ContentNs {
				info.ContentNs = ns
			}
			key := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
			if seen[key] {
				return nil
			}
			seen[key] = true
			info.Bytes += int64(st.Blocks) * 512
			Read.Add(1, int64(st.Blocks)*512)
		} else {
			info.Bytes += fi.Size()
			Read.Add(1, fi.Size())
		}
		return nil
	})
	return info
}

// StatID is the device and inode of fi, or 0, 0 when the platform has none.
func StatID(fi os.FileInfo) (dev, ino uint64) {
	if fi == nil {
		return 0, 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), uint64(st.Ino)
	}
	return 0, 0
}
