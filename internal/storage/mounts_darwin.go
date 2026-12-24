//go:build darwin

package storage

import (
	"strings"
	"syscall"
)

const (
	mntRdonly     = 0x00000001
	mntLocal      = 0x00001000
	mntDontBrowse = 0x00100000
)

func cstr(b []int8) string {
	var sb strings.Builder
	for _, c := range b {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}

// listMounts reads the mount table with getfsstat (no I/O on the volumes).
func listMounts() []mount {
	n, err := syscall.Getfsstat(nil, 2 /* MNT_NOWAIT */)
	if err != nil || n <= 0 {
		return nil
	}
	buf := make([]syscall.Statfs_t, n)
	n, err = syscall.Getfsstat(buf, 2)
	if err != nil {
		return nil
	}
	var out []mount
	for _, s := range buf[:n] {
		m := mount{on: cstr(s.Mntonname[:]), from: cstr(s.Mntfromname[:]), fs: cstr(s.Fstypename[:]),
			total: int64(s.Blocks) * int64(s.Bsize), avail: int64(s.Bavail) * int64(s.Bsize),
			ro: s.Flags&mntRdonly != 0, local: s.Flags&mntLocal != 0, nobrowse: s.Flags&mntDontBrowse != 0}
		if m.fs == "devfs" || m.fs == "autofs" || m.total == 0 {
			continue
		}
		if m.on != "/" && (m.nobrowse || !strings.HasPrefix(m.on, "/Volumes/")) {
			continue // system helper volumes (VM, Preboot, Recovery...) are counted inside the startup disk
		}
		out = append(out, m)
	}
	return out
}
