//go:build !darwin && !linux

package core

import (
	"errors"
	"os"
)

// renameExcl has no atomic form here: a file is linked (which never
// replaces) and the old name removed; a folder is checked, then renamed.
func renameExcl(from, to string) error {
	fi, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		if err := os.Link(from, to); err != nil {
			return err
		}
		return os.Remove(from)
	}
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}
