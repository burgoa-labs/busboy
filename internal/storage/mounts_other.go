//go:build !darwin

package storage

import "syscall"

// listMounts on non-macOS only reports the root file system (used in tests and CI).
func listMounts() []mount {
	var s syscall.Statfs_t
	if syscall.Statfs("/", &s) != nil {
		return nil
	}
	return []mount{{on: "/", fs: "root", total: int64(s.Blocks) * int64(s.Bsize), avail: int64(s.Bavail) * int64(s.Bsize), local: true}}
}
