//go:build !darwin && !linux

package core

import "syscall"

// ctimeNs is not known here; the newest mtime stands in for it.
func ctimeNs(*syscall.Stat_t) int64 { return 0 }
