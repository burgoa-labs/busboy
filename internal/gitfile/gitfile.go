// Package gitfile reads the small files git keeps beside a work tree (a
// linked worktree's .git pointer, HEAD, gitdir and commondir). Discovery,
// category checks and the offline report use the same pointer parser.
//
// Its answers are built for keeping things: only a pointer git would parse,
// whose target is confirmed absent, is Missing. Anything else that stops it
// is an error, and the caller keeps the folder.
package gitfile

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Limit is the largest of these files busboy reads; git never writes one
// this big.
const Limit = 4096

// ErrMalformed indicates an invalid or unsupported gitfile.
var ErrMalformed = errors.New(".git file is not in git's gitfile format")

// ReadRaw reads a small regular file of git's. It never follows a symlink
// or opens a FIFO, and refuses a file larger than Limit.
func ReadRaw(path string) ([]byte, error) {
	f, err := OpenRegular(path, false, Limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, Limit+1))
	if len(b) > Limit {
		return nil, fs.ErrInvalid
	}
	return b, err
}

// OpenRegular opens a bounded metadata file. A concurrent replacement with
// a FIFO cannot block open, and replaced files are rejected before reading.
func OpenRegular(path string, follow bool, limit int64) (*os.File, error) {
	stat := os.Lstat
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if follow {
		stat = os.Stat
		flags &^= unix.O_NOFOLLOW
	}
	fi, err := stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, fs.ErrInvalid
	}
	fd, err := unix.Open(path, flags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		f.Close()
		return nil, fs.ErrInvalid
	}
	return f, nil
}

// Read is ReadRaw trimmed of surrounding white space (HEAD, gitdir and
// commondir files).
func Read(path string) (string, error) {
	b, err := ReadRaw(path)
	return strings.TrimSpace(string(b)), err
}

// ParsePointer parses a gitfile's contents. Like git, the file must start
// with exactly "gitdir: " and the rest, less trailing line ends, is the
// path. Require one unambiguous path without surrounding whitespace
// before it can be used as evidence of an orphan.
func ParsePointer(b []byte) (string, error) {
	rest, ok := bytes.CutPrefix(b, []byte("gitdir: "))
	if !ok {
		return "", ErrMalformed
	}
	rest = bytes.TrimRight(rest, "\r\n")
	p := string(rest)
	if p == "" || strings.ContainsAny(p, "\r\n\x00") || strings.TrimSpace(p) != p {
		return "", ErrMalformed
	}
	return p, nil
}

// AbsoluteTarget makes a metadata path absolute without cleaning it. A
// symlink followed by ".." must resolve in filesystem order.
func AbsoluteTarget(dir, target string) string {
	if filepath.IsAbs(target) {
		return target
	}
	return strings.TrimSuffix(dir, "/") + "/" + target
}

func Pointer(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = AbsoluteTarget(wd, dir)
	}
	b, err := ReadRaw(AbsoluteTarget(dir, ".git"))
	if err != nil {
		return "", err
	}
	p, err := ParsePointer(b)
	if err != nil {
		return "", err
	}
	return AbsoluteTarget(dir, p), nil
}

// Resolve follows dir/.git to the git dir it names. admin is that folder
// with every symlink resolved (in kernel order, so "link/.." is the
// link target's parent). missing is true only when the pointer is a
// well-formed gitfile and its target is confirmed absent: the last
// component does not exist (not even as a dangling symlink) and every
// folder above it exists and is a folder. Anything else that stops it (an
// unreadable, special, oversized or malformed .git file, a dangling symlink
// on the way, a permission error, a parent that is not a folder, a target
// that is not a folder) is err, and the caller keeps the folder.
func Resolve(dir string) (admin string, missing bool, err error) {
	target, err := Pointer(dir)
	if err != nil {
		return "", false, err
	}
	fi, err := os.Stat(target)
	if err == nil {
		if !fi.IsDir() {
			return "", false, errors.New("gitdir is not a folder: " + target)
		}
		real, err := filepath.EvalSymlinks(target)
		if err != nil {
			return "", false, err
		}
		return real, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	if ConfirmedAbsent(target) {
		return target, true, nil
	}
	return "", false, errors.New("gitdir can't be confirmed missing: " + target)
}

// ConfirmedAbsent reports that path's last component does not exist (not
// even as a dangling symlink) while everything above it is an existing
// folder. path must be absolute.
func ConfirmedAbsent(path string) bool {
	p := strings.TrimRight(path, "/")
	i := strings.LastIndexByte(p, '/')
	if !filepath.IsAbs(path) || i < 0 {
		return false
	}
	parent, base := p[:i], p[i+1:]
	if base == "" || base == "." || base == ".." {
		return false
	}
	if parent == "" {
		parent = "/"
	}
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		return false // exists (a dangling symlink, say) or can't be looked up
	}
	pfi, err := os.Stat(parent)
	return err == nil && pfi.IsDir()
}

// ValidRef checks the syntax of an on-disk symbolic ref target.
func ValidRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.HasSuffix(ref, ".") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "@{") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
		for _, c := range []byte(part) {
			if c <= ' ' || c == 0x7f || strings.ContainsRune("~^:?*[\\", rune(c)) {
				return false
			}
		}
	}
	return true
}

// ObjectID checks a hexadecimal object name for the expected hash format.
func ObjectID(value string, hashLen int) bool {
	if len(value) != 2*hashLen {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
