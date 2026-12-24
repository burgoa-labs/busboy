//go:build darwin || linux

package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ObjID is a filesystem object's identity as seen by lstat: device, inode,
// type, size, and modification and inode-change times. Permanent deletion
// and restore compare it before acting, so they act only on the object that
// was shown and checked, never on one put in its place.
type ObjID struct {
	Dev     uint64 `json:"dev"`
	Ino     uint64 `json:"ino"`
	Mode    uint32 `json:"mode"` // file type bits only
	Size    int64  `json:"size"`
	MtimeNs int64  `json:"mtime_ns"`
	CtimeNs int64  `json:"ctime_ns"`
	Nlink   uint64 `json:"-"`
	Blocks  int64  `json:"-"`
	Perm    uint32 `json:"-"`
}

// IsDir reports whether the object is a folder.
func (o ObjID) IsDir() bool { return o.Mode&unix.S_IFMT == unix.S_IFDIR }

// IsSymlink reports whether the object is a symlink.
func (o ObjID) IsSymlink() bool { return o.Mode&unix.S_IFMT == unix.S_IFLNK }

// SameObject reports the same device and inode (the object itself, which a
// rename keeps).
func (o ObjID) SameObject(p ObjID) bool { return o.Dev == p.Dev && o.Ino == p.Ino && o.Mode == p.Mode }

// Unchanged reports the same object with the same size, mtime and ctime.
func (o ObjID) Unchanged(p ObjID) bool {
	return o.SameObject(p) && o.Size == p.Size && o.MtimeNs == p.MtimeNs && o.CtimeNs == p.CtimeNs
}

func objOf(st *unix.Stat_t) ObjID {
	return ObjID{Dev: uint64(st.Dev), Ino: uint64(st.Ino), Mode: uint32(st.Mode) & unix.S_IFMT, Size: st.Size,
		MtimeNs: unix.TimespecToNsec(st.Mtim), CtimeNs: unix.TimespecToNsec(st.Ctim),
		Nlink: uint64(st.Nlink), Blocks: st.Blocks, Perm: uint32(st.Mode) & 0o7777}
}

// DirObj is a folder's identity from a recorded device and inode.
func DirObj(dev, ino uint64) ObjID { return ObjID{Dev: dev, Ino: ino, Mode: unix.S_IFDIR} }

// MkdirAt makes the folder name inside dirfd (failing if anything is there).
func MkdirAt(dirfd int, name string, perm uint32) error {
	if err := unix.Mkdirat(dirfd, name, perm); err != nil {
		return &os.PathError{Op: "mkdir", Path: name, Err: err}
	}
	return nil
}

// IsSymlinkErr reports an open refused because the name is a symlink (or,
// with O_DIRECTORY, not a folder).
func IsSymlinkErr(err error) bool {
	return errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.EMLINK)
}

// Lident is the identity of path itself (never following a final symlink).
func Lident(path string) (ObjID, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return ObjID{}, &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	return objOf(&st), nil
}

// StatAt is the identity of name inside the open folder dirfd, never
// following a symlink.
func StatAt(dirfd int, name string) (ObjID, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return ObjID{}, &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	return objOf(&st), nil
}

// Fident is the identity of an open file descriptor.
func Fident(fd int) (ObjID, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return ObjID{}, err
	}
	return objOf(&st), nil
}

// ErrObjectChanged: the object at a name is not the one that was checked.
var ErrObjectChanged = errors.New("not the same file or folder that was checked")

// OpenDirNoFollow opens path as a folder, refusing a symlink at its last
// component. The caller closes the descriptor.
func OpenDirNoFollow(path string) (int, ObjID, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, ObjID{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	id, err := Fident(fd)
	if err != nil {
		unix.Close(fd)
		return -1, ObjID{}, err
	}
	return fd, id, nil
}

// OpenDirAt opens name inside dirfd as a folder (never through a symlink)
// and checks it is the object want (same device and inode) when want is set.
func OpenDirAt(dirfd int, name string, want *ObjID) (int, ObjID, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, ObjID{}, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	id, err := Fident(fd)
	if err != nil {
		unix.Close(fd)
		return -1, ObjID{}, err
	}
	if want != nil && !id.SameObject(*want) {
		unix.Close(fd)
		return -1, ObjID{}, fmt.Errorf("%s: %w", name, ErrObjectChanged)
	}
	return fd, id, nil
}

// CloseFD closes a descriptor from OpenDirAt or OpenDirNoFollow.
func CloseFD(fd int) { _ = unix.Close(fd) }

// NamesAt lists the entry names of the open folder fd.
func NamesAt(fd int) ([]string, error) {
	dfd, err := unix.Dup(fd)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(dfd), "dir")
	defer f.Close()
	if _, err := unix.Seek(dfd, 0, 0); err != nil {
		return nil, err
	}
	return f.Readdirnames(-1)
}

// RenameAtNoClobber renames from (in fromfd) to to (in tofd) only if nothing
// exists at to, in one system call.
func RenameAtNoClobber(fromfd int, from string, tofd int, to string) error {
	if err := renameatExcl(fromfd, from, tofd, to); err != nil {
		if errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY) {
			return &ErrDestExists{Path: to}
		}
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// RemoveTreeAt permanently deletes name inside dirfd, but only if it is the
// object want (device, inode and type). Folders are opened without
// following symlinks and emptied through their own descriptors, so nothing
// outside the checked object is ever deleted, even if a path on the way is
// swapped while it runs. Read-only folders are made writable for the owner
// first. It returns the disk space (allocated blocks) of what it unlinked.
func RemoveTreeAt(dirfd int, name string, want ObjID) (int64, error) {
	cur, err := StatAt(dirfd, name)
	if err != nil {
		return 0, err
	}
	if !cur.SameObject(want) {
		return 0, fmt.Errorf("%s: %w", name, ErrObjectChanged)
	}
	return removeAt(dirfd, name, cur)
}

func removeAt(dirfd int, name string, cur ObjID) (int64, error) {
	if !cur.IsDir() {
		if err := unix.Unlinkat(dirfd, name, 0); err != nil {
			if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
				// The folder itself may be read-only.
				if fid, ferr := Fident(dirfd); ferr == nil {
					_ = unix.Fchmod(dirfd, fid.Perm|0o700)
				}
				err = unix.Unlinkat(dirfd, name, 0)
			}
			if err != nil {
				return 0, &os.PathError{Op: "unlink", Path: name, Err: err}
			}
		}
		if cur.Nlink <= 1 {
			return cur.Blocks * 512, nil
		}
		return 0, nil
	}
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil && (errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)) {
		// chmod 000 folder: give the owner access to the same object, then retry.
		if again, serr := StatAt(dirfd, name); serr == nil && again.SameObject(cur) {
			_ = unix.Fchmodat(dirfd, name, 0o700, unix.AT_SYMLINK_NOFOLLOW)
		}
		fd, err = unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: name, Err: err}
	}
	defer unix.Close(fd)
	got, err := Fident(fd)
	if err != nil {
		return 0, err
	}
	if !got.SameObject(cur) {
		return 0, fmt.Errorf("%s: %w", name, ErrObjectChanged)
	}
	if got.Perm&0o700 != 0o700 {
		_ = unix.Fchmod(fd, got.Perm|0o700)
	}
	var freed int64
	var firstErr error
	names, err := NamesAt(fd)
	if err != nil {
		return 0, &os.PathError{Op: "readdir", Path: name, Err: err}
	}
	for _, n := range names {
		child, err := StatAt(fd, n)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		b, err := removeAt(fd, n, child)
		freed += b
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s/%s: %w", name, n, err)
		}
	}
	if firstErr != nil {
		return freed, firstErr
	}
	// Only the folder that was emptied is removed.
	again, err := StatAt(dirfd, name)
	if err != nil {
		return freed, err
	}
	if !again.SameObject(cur) {
		return freed, fmt.Errorf("%s: %w", name, ErrObjectChanged)
	}
	if err := unix.Unlinkat(dirfd, name, unix.AT_REMOVEDIR); err != nil {
		return freed, &os.PathError{Op: "rmdir", Path: name, Err: err}
	}
	return freed + cur.Blocks*512, nil
}

// WriteFileAt writes data to name inside dirfd through a temp file and an
// atomic rename, never following a symlink.
func WriteFileAt(dirfd int, name string, data []byte, perm uint32) error {
	tmp := "." + name + ".tmp-" + randSuffix()
	fd, err := unix.Openat(dirfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, perm)
	if err != nil {
		return &os.PathError{Op: "create", Path: tmp, Err: err}
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = unix.Unlinkat(dirfd, tmp, 0)
		return werr
	}
	if err := unix.Renameat(dirfd, tmp, dirfd, name); err != nil {
		_ = unix.Unlinkat(dirfd, tmp, 0)
		return &os.LinkError{Op: "rename", Old: tmp, New: name, Err: err}
	}
	return nil
}

// UnlinkAt removes the file name inside dirfd (not a folder).
func UnlinkAt(dirfd int, name string) error {
	if err := unix.Unlinkat(dirfd, name, 0); err != nil {
		return &os.PathError{Op: "unlink", Path: name, Err: err}
	}
	return nil
}

// RmdirAt removes the empty folder name inside dirfd if it is want.
func RmdirAt(dirfd int, name string, want ObjID) error {
	cur, err := StatAt(dirfd, name)
	if err != nil {
		return err
	}
	if !cur.SameObject(want) {
		return fmt.Errorf("%s: %w", name, ErrObjectChanged)
	}
	if err := unix.Unlinkat(dirfd, name, unix.AT_REMOVEDIR); err != nil {
		return &os.PathError{Op: "rmdir", Path: name, Err: err}
	}
	return nil
}

// ReadFileAt reads name inside dirfd, never following a symlink.
func ReadFileAt(dirfd int, name string) ([]byte, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), filepath.Base(name))
	defer f.Close()
	return io.ReadAll(f)
}

func randSuffix() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
