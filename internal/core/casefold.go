package core

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode"
)

var caseCache sync.Map // path -> bool

// CaseInsensitive reports whether the volume holding p ignores case in names
// (the macOS default), so ~/library and ~/Library are the same folder. It
// looks for an entry whose name, spelled in the other case, finds the same
// file. When it can't tell, macOS counts as case-insensitive: for refusals
// that is the safe side.
func CaseInsensitive(p string) bool {
	if v, ok := caseCache.Load(p); ok {
		return v.(bool)
	}
	v := probeCase(p)
	caseCache.Store(p, v)
	return v
}

func probeCase(p string) bool {
	try := func(q string) (bool, bool) {
		alt := filepath.Join(filepath.Dir(q), flipCase(filepath.Base(q)))
		if alt == q {
			return false, false
		}
		a, err := os.Lstat(q)
		if err != nil {
			return false, false
		}
		b, err := os.Lstat(alt)
		if errors.Is(err, os.ErrNotExist) {
			return false, true
		}
		if err != nil {
			return false, false
		}
		return os.SameFile(a, b), true
	}
	// Only a folder is listed. O_NONBLOCK and O_DIRECTORY make sure the
	// probe never opens anything else: opening a named pipe (a FIFO in a
	// temp folder the scan walks) would block until a writer came.
	if f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0); err == nil {
		names, _ := f.Readdirnames(64)
		f.Close()
		for _, n := range names {
			if v, ok := try(filepath.Join(p, n)); ok {
				return v
			}
		}
	}
	for q := p; q != "/" && q != "."; q = filepath.Dir(q) {
		if v, ok := try(q); ok {
			return v
		}
	}
	return runtime.GOOS == "darwin"
}

func flipCase(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsUpper(r):
			b.WriteRune(unicode.ToLower(r))
		case unicode.IsLower(r):
			b.WriteRune(unicode.ToUpper(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// WithinFold is Within that ignores case where root's volume does:
// ~/.SSH/id is inside ~/.ssh on a case-insensitive volume.
func WithinFold(path, root string) bool {
	if Within(path, root) {
		return true
	}
	if !Within(strings.ToLower(path), strings.ToLower(root)) {
		return false
	}
	return CaseInsensitive(root)
}

// TrueCase rewrites each existing part of the absolute path p to the
// spelling stored on disk, where the volume ignores case: ~/library/keychains
// becomes ~/Library/Keychains, so every later check sees the real name. A
// part that doesn't exist, or a folder that can't be listed, keeps the
// spelling given. Symlinks are not followed.
func TrueCase(p string) string {
	if !strings.HasPrefix(p, "/") {
		return p
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Clean(p), "/"), "/")
	cur := "/"
	for i, c := range parts {
		if c == "" {
			continue
		}
		next := filepath.Join(cur, c)
		fi, err := os.Lstat(next)
		if err != nil {
			return filepath.Join(append([]string{cur}, parts[i:]...)...)
		}
		if name, ok := storedName(cur, c, fi); ok {
			next = filepath.Join(cur, name)
		}
		cur = next
	}
	return cur
}

// storedName is the entry of dir that is the same file as fi and matches
// name ignoring case, preferring the exact name.
func storedName(dir, name string, fi os.FileInfo) (string, bool) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
	if err != nil {
		return "", false
	}
	names, _ := f.Readdirnames(-1)
	f.Close()
	var cand []string
	for _, n := range names {
		if n == name {
			return n, true
		}
		if strings.EqualFold(n, name) {
			cand = append(cand, n)
		}
	}
	for _, n := range cand {
		if fi2, err := os.Lstat(filepath.Join(dir, n)); err == nil && os.SameFile(fi, fi2) {
			return n, true
		}
	}
	return "", false
}
