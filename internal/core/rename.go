package core

import (
	"errors"
	"os"
)

// ErrDestExists is a no-clobber rename refused because something is at the
// destination. It matches os.ErrExist.
type ErrDestExists struct{ Path string }

func (e *ErrDestExists) Error() string {
	return "something already exists at " + e.Path + "; not overwriting"
}

func (e *ErrDestExists) Is(t error) bool { return t == os.ErrExist }

// RenameNoClobber moves from to to only if nothing exists at to. The check
// and the move are one system call (renamex_np RENAME_EXCL on macOS,
// renameat2 RENAME_NOREPLACE on Linux), so a file or folder created at to
// after any earlier check is never replaced.
func RenameNoClobber(from, to string) error {
	err := renameExcl(from, to)
	if err != nil && errors.Is(err, os.ErrExist) {
		return &ErrDestExists{Path: to}
	}
	return err
}
