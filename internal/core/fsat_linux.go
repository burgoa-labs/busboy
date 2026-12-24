package core

import "golang.org/x/sys/unix"

func renameatExcl(fromfd int, from string, tofd int, to string) error {
	return unix.Renameat2(fromfd, from, tofd, to, unix.RENAME_NOREPLACE)
}

// renameatSwap exchanges two names atomically; both must exist.
func renameatSwap(fromfd int, from string, tofd int, to string) error {
	return unix.Renameat2(fromfd, from, tofd, to, unix.RENAME_EXCHANGE)
}
