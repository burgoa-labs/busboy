//go:build darwin || linux

package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ExistsError is a refused write: the target already exists, or is a symlink
// (dangling or not). busboy never replaces a file without --force and never
// writes through a symlink.
type ExistsError struct {
	Path    string
	Symlink bool
}

func (e *ExistsError) Error() string {
	if e.Symlink {
		return e.Path + " is a symlink; busboy never writes through a symlink"
	}
	return e.Path + " already exists; pass --force to replace it"
}

// SymlinkDirError is a refused write: a folder on the way to the file is
// a symlink. It is not a name collision, so a generated name never tries
// another suffix for it.
type SymlinkDirError struct{ Path string }

func (e *SymlinkDirError) Error() string {
	return e.Path + " is a symlink; busboy never writes through a symlink"
}

// Is lets errors.Is(err, os.ErrExist) match a refused write.
func (e *ExistsError) Is(t error) bool { return t == os.ErrExist }

// IsExists reports whether err is a refused write onto an existing target.
func IsExists(err error) bool {
	var e *ExistsError
	return errors.As(err, &e)
}

// PublishFile writes a file for the user without ever clobbering or
// following a symlink. The folder is opened from / one name at a
// time, never through a symlink (only root's own system links such as
// /tmp and /var are followed), and everything after that happens in that
// open folder: the data goes to a temp file there, then it is published
// with link(2), which fails if anything (even a dangling symlink) is at the
// name. With force, an existing regular file is replaced by an atomic swap;
// whatever was swapped out is checked, and a symlink or anything else that
// is not a regular file is swapped back and refused. A failed write leaves
// no partial file at path.
func PublishFile(path string, data []byte, perm os.FileMode, force bool) error {
	// A path a person typed is checked by ResolveOutputPath first. One that
	// still has a folder form or a ".." here would be cleaned lexically
	// below and could name another file: refuse it, never guess.
	if DirForm(path) || HasDotDot(path) {
		return &UserPathError{Arg: path, Err: ErrNamesFolder,
			Why: path + " has a \"..\" or ends in / or /.; busboy writes only a checked file path"}
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		path = abs
	}
	name := filepath.Base(path)
	dfd, err := openOutputDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	refused := func() error {
		var st unix.Stat_t
		if unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return &ExistsError{Path: path, Symlink: true}
		}
		return &ExistsError{Path: path}
	}
	// Refuse early, before writing anything, when the name is taken.
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT == unix.S_IFLNK || !force {
			return refused()
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return fmt.Errorf("%s is not a regular file; not replacing it", path)
		}
	} else if err != unix.ENOENT {
		return &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	tmp := "." + name + ".tmp-" + randSuffix()
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return &os.PathError{Op: "create", Path: filepath.Join(filepath.Dir(path), tmp), Err: err}
	}
	// After a link the published name keeps the data; after a swap the
	// temp name holds the replaced file.
	defer unix.Unlinkat(dfd, tmp, 0)
	f := os.NewFile(uintptr(fd), tmp)
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Chmod(perm)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if force {
		if publishBeforeReplace != nil {
			publishBeforeReplace(path)
		}
		err := renameatSwap(dfd, tmp, dfd, name)
		if err == nil {
			// tmp now names what was at path: only a regular file may be
			// replaced. Anything else goes back where it was.
			var old unix.Stat_t
			if serr := unix.Fstatat(dfd, tmp, &old, unix.AT_SYMLINK_NOFOLLOW); serr != nil || old.Mode&unix.S_IFMT != unix.S_IFREG {
				if berr := renameatSwap(dfd, tmp, dfd, name); berr != nil {
					return fmt.Errorf("%s changed while it was replaced, and putting it back failed: %v", path, berr)
				}
				if serr == nil && old.Mode&unix.S_IFMT == unix.S_IFLNK {
					return &ExistsError{Path: path, Symlink: true}
				}
				return fmt.Errorf("%s is not a regular file; not replacing it", path)
			}
			return nil
		}
		if err != unix.ENOENT {
			return &os.LinkError{Op: "replace", Old: tmp, New: path, Err: err}
		}
		// Nothing is there any more: publish without clobbering, below.
	}
	if err := unix.Linkat(dfd, tmp, dfd, name, 0); err != nil {
		if err == unix.EEXIST {
			return refused()
		}
		return &os.LinkError{Op: "link", Old: tmp, New: path, Err: err}
	}
	return nil
}

// publishBeforeReplace runs just before a forced replace; tests use it to
// change the target at the last moment.
var publishBeforeReplace func(path string)

// openOutputDir opens dir for an output file, creating missing folders,
// one name at a time from /. A symlink on the way is refused unless root
// owns it and the folder holding it (macOS's /tmp, /var and /etc), so no
// one else's link can redirect the write.
func openOutputDir(dir string) (int, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: "/", Err: err}
	}
	cur := "/"
	rest := strings.Split(strings.Trim(filepath.Clean(dir), "/"), "/")
	hops := 0
	for len(rest) > 0 {
		comp := rest[0]
		rest = rest[1:]
		switch comp {
		case "", ".":
			continue
		case "..":
			// filepath.Clean leaves no .. in an absolute path; a link
			// target with one is refused rather than resolved.
			unix.Close(fd)
			return -1, fmt.Errorf("%s: a link with .. on the way to %s is not followed", cur, dir)
		}
		here := filepath.Join(cur, comp)
		var st unix.Stat_t
		err := unix.Fstatat(fd, comp, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err == unix.ENOENT {
			if merr := unix.Mkdirat(fd, comp, 0o755); merr != nil && merr != unix.EEXIST {
				unix.Close(fd)
				return -1, &os.PathError{Op: "mkdir", Path: here, Err: merr}
			}
			err = unix.Fstatat(fd, comp, &st, unix.AT_SYMLINK_NOFOLLOW)
		}
		if err != nil {
			unix.Close(fd)
			return -1, &os.PathError{Op: "lstat", Path: here, Err: err}
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			var parent unix.Stat_t
			if hops++; hops > 8 || st.Uid != 0 || unix.Fstat(fd, &parent) != nil || parent.Uid != 0 || parent.Mode&0o022 != 0 {
				unix.Close(fd)
				return -1, &SymlinkDirError{Path: here}
			}
			buf := make([]byte, 4096)
			n, rerr := unix.Readlinkat(fd, comp, buf)
			if rerr != nil {
				unix.Close(fd)
				return -1, &os.PathError{Op: "readlink", Path: here, Err: rerr}
			}
			target := string(buf[:n])
			if filepath.IsAbs(target) {
				unix.Close(fd)
				if fd, err = unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0); err != nil {
					return -1, &os.PathError{Op: "open", Path: "/", Err: err}
				}
				cur = "/"
			}
			rest = append(strings.Split(strings.Trim(target, "/"), "/"), rest...)
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			unix.Close(fd)
			return -1, &os.PathError{Op: "open", Path: here, Err: unix.ENOTDIR}
		}
		nfd, oerr := unix.Openat(fd, comp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if oerr != nil {
			if oerr == unix.ELOOP {
				return -1, &SymlinkDirError{Path: here}
			}
			return -1, &os.PathError{Op: "open", Path: here, Err: oerr}
		}
		fd, cur = nfd, here
	}
	return fd, nil
}

// PublishUnique publishes data at path, or, when that name is taken, at the
// first free "name-2.ext", "name-3.ext"... (default names that collide, such
// as two maps saved in the same second). It returns the path written.
func PublishUnique(path string, data []byte, perm os.FileMode) (string, error) {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	p := path
	for n := 2; n < 1000; n++ {
		err := PublishFile(p, data, perm, false)
		if err == nil {
			return p, nil
		}
		if !IsExists(err) {
			return "", err
		}
		p = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	return "", &ExistsError{Path: path}
}
