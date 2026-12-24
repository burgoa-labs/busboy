package categories

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/burgoa-labs/busboy/internal/core"
)

// MaxGlobDepth caps how deep a ** pattern may descend.
const MaxGlobDepth = 8

// MatchPath reports whether path matches pattern. Supports *, ?, [..] within a
// segment and ** for zero or more whole segments.
func MatchPath(pattern, path string) bool {
	return matchSegs(split(pattern), split(path))
}

func split(p string) []string {
	p = filepath.ToSlash(filepath.Clean(p))
	return strings.Split(strings.TrimPrefix(p, "/"), "/")
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := filepath.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// Expand returns existing paths matching an absolute pattern, never following
// symlinks while descending.
func Expand(pattern string) []string {
	return expand(context.Background(), pattern)
}

func expand(ctx context.Context, pattern string) []string {
	if !strings.ContainsAny(pattern, "*?[") {
		_, err := os.Lstat(pattern)
		if err == nil {
			return []string{filepath.Clean(pattern)}
		}
		core.ReadProblem(ctx, pattern, err)
		return nil
	}
	if !strings.Contains(pattern, "**") {
		return glob(ctx, pattern)
	}
	// static prefix before the first wildcard segment
	segs := split(pattern)
	prefix := "/"
	for _, s := range segs {
		if strings.ContainsAny(s, "*?[") {
			break
		}
		prefix = filepath.Join(prefix, s)
	}
	base := strings.Count(prefix, "/")
	var out []string
	_ = filepath.WalkDir(prefix, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			core.ReadProblem(ctx, p, err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p != prefix && MatchPath(pattern, p) {
			out = append(out, p)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		if d.IsDir() && strings.Count(p, "/")-base >= MaxGlobDepth {
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// glob is filepath.Glob (same matching, symlinked folders followed as Glob
// follows them) that records a folder it could not list as a read problem
// instead of skipping it silently.
func glob(ctx context.Context, pattern string) []string {
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil
	}
	if !filepath.IsAbs(pattern) {
		m, _ := filepath.Glob(pattern)
		return m
	}
	dirs := []string{"/"}
	for _, seg := range split(pattern) {
		var next []string
		for _, d := range dirs {
			if ctx.Err() != nil {
				return nil
			}
			if !strings.ContainsAny(seg, "*?[") {
				p := filepath.Join(d, seg)
				if _, err := os.Lstat(p); err != nil {
					core.ReadProblem(ctx, p, err)
					continue
				}
				next = append(next, p)
				continue
			}
			if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
				core.ReadProblem(ctx, d, err)
				continue
			}
			f, err := os.Open(d)
			if err != nil {
				if !othersPrivate(d, err) {
					core.ReadProblem(ctx, d, err)
				}
				continue
			}
			names, err := f.Readdirnames(-1)
			f.Close()
			if err != nil {
				core.ReadProblem(ctx, d, err)
			}
			sort.Strings(names)
			for _, n := range names {
				if ok, _ := filepath.Match(seg, n); ok {
					next = append(next, filepath.Join(d, n))
				}
			}
		}
		dirs = next
	}
	return dirs
}

// othersPrivate reports a folder in the shared system temp area
// (/private/var/folders, /private/tmp) that busboy may not read because
// another user owns it, or because macOS keeps it private to an app's
// sandbox. Those are other people's or the system's entries, skipped on
// purpose, not a partial scan.
func othersPrivate(p string, err error) bool {
	if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if !strings.HasPrefix(p, "/private/var/folders/") && !strings.HasPrefix(p, "/private/tmp/") && !strings.HasPrefix(p, "/var/folders/") && !strings.HasPrefix(p, "/tmp/") {
		return false
	}
	if errors.Is(err, syscall.EPERM) {
		return true // sandboxed: macOS denies it to every other program
	}
	fi, lerr := os.Lstat(p)
	if lerr != nil {
		return false
	}
	uid, ok := fileOwner(fi)
	return ok && int(uid) != os.Getuid()
}
