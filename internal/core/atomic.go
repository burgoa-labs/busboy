package core

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFileAtomic writes data to a new temp file beside path, syncs it and renames it
// over path. Readers see the old file or the new one, never a mix, and two writers
// never share a temp file (a fixed "path.tmp" let one rename the other's half-written file).
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	done := false
	defer func() {
		if !done {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	done = true
	// The rename is durable once the folder is synced: a caller that returns
	// success (protect) is seen by every later reader, even after a crash.
	// A folder that can't be synced is an error, never ignored.
	return SyncDir(filepath.Dir(path))
}

// SyncDirHook, when a test sets it, replaces the folder sync (to make it fail).
var SyncDirHook func(dir string) error

// SyncDir flushes a folder's entries (a rename in it) to disk.
func SyncDir(dir string) error {
	if SyncDirHook != nil {
		return SyncDirHook(dir)
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("can't open %s to make the write durable: %w", dir, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("can't make the write in %s durable (folder sync failed): %w", dir, err)
	}
	return nil
}
