package core

import (
	"os"
	"path/filepath"
	"strings"
)

// Canonical returns an absolute, symlink-resolved path. If the path does not
// exist, it resolves the longest existing parent and appends the rest.
//
// A path that can't be followed (a missing folder or a file before "..", a
// symlink loop, a folder that can't be read) is never cleaned up lexically
// instead: Canonical then returns the path as written, made absolute, with
// its ".." parts still in it, so it never equals a real item's path. Callers
// that act on a user's path use CanonicalStrict and refuse it.
func Canonical(p string) string {
	c, err := CanonicalStrict(p)
	if err != nil {
		if raw, aerr := absNoClean(ExpandHome(p)); aerr == nil {
			return raw
		}
		return ExpandHome(p)
	}
	return c
}

// CanonicalStrict is Canonical for a path a person or agent named: ~ and ".."
// are applied exactly as the system applies them to the same path written in
// full, and a path that can't be followed is an error, never a
// guess. A missing last part (or missing parts after the last "..") is
// fine: the longest existing parent is resolved and the rest appended, so a
// pin can name a folder that is gone or not made yet.
//
// It is ResolveUserPath (userpath.go) with a live final symlink followed:
// a path ending in "/" or "/." must reach an existing folder, never a file,
// a dangling link or nothing.
func CanonicalStrict(p string) (string, error) {
	u, err := ResolveUserPath(p, PathMode{MissingParents: true})
	if err != nil {
		return "", err
	}
	return u.Path, nil
}

// ExpandHome expands a leading ~ using $HOME.
//
// ~/REST is exactly $HOME/REST, the same path written in full: a
// path with ".", ".." or a trailing slash keeps them as written, so they
// mean what they mean to the system (for example ~/a/link/. and
// ~/a/link/ are the folder the link points to, and ~/a/link/../b is b next
// to that folder). Other paths are only cleaned of repeated slashes.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		rest := strings.TrimPrefix(p, "~")
		if home != "" && HasDotParts(rest) {
			return strings.TrimRight(filepath.Clean(home), "/") + rest
		}
		return filepath.Join(home, rest)
	}
	return p
}

// ExpandPattern expands a leading ~ in a rule pattern or root from a config
// file. Patterns are cleaned as before (a ".." stays in place, see
// ExpandHome); they name what rules look at, not a path a person picked.
func ExpandPattern(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		rest := strings.TrimPrefix(p, "~")
		if home != "" && HasDotDot(rest) {
			return strings.TrimRight(filepath.Clean(home), "/") + rest
		}
		return filepath.Join(home, rest)
	}
	return p
}

// HasDotParts reports a path with a "." or ".." part or a trailing slash:
// one that lexical cleaning would change in a way that can name a
// different object when a symlink is involved.
func HasDotParts(p string) bool {
	if len(p) > 1 && strings.HasSuffix(p, "/") {
		return true
	}
	for _, c := range strings.Split(p, "/") {
		if c == ".." || c == "." {
			return true
		}
	}
	return false
}

// HasDotDot reports a path with a ".." part.
func HasDotDot(p string) bool {
	for _, c := range strings.Split(p, "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

// absNoClean makes p absolute without cleaning it, so ".." stays in place.
func absNoClean(p string) (string, error) {
	if strings.HasPrefix(p, "/") {
		return p, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return wd + "/" + p, nil
}

// ResolveDots resolves an absolute path the way the system does, with the
// one walker every named path goes through (userpath.go): every part up to
// the last ".." must exist and be searchable, ".." moves to the real parent,
// and folders after it may be missing. A part that can't be followed is an
// error: a path is never guessed lexically.
func ResolveDots(abs string) (string, error) {
	u, err := ResolveUserPath(abs, PathMode{KeepLink: true, MissingParents: true})
	if err != nil {
		return "", err
	}
	return u.Path, nil
}

// Within reports whether path is root or inside root (both canonical).
func Within(path, root string) bool {
	if path == root {
		return true
	}
	if root == "/" {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

// WithinAny reports whether path is inside any root.
func WithinAny(path string, roots []string) bool {
	for _, r := range roots {
		if Within(path, r) {
			return true
		}
	}
	return false
}

// SystemRoot, when set (tests only), stands in for "/" in the shared system
// temp folders busboy scans (/private/tmp and /private/var/folders), so a
// fixture can play them and a test never lists the real ones.
var SystemRoot string

// ExpandSystem maps a system temp path or pattern under SystemRoot when it is
// set; otherwise it returns p unchanged.
func ExpandSystem(p string) string {
	if SystemRoot == "" || Within(p, SystemRoot) {
		return p
	}
	// A fixture's own home folder lives in a temp folder too: leave it.
	if home, _ := os.UserHomeDir(); home != "" && (Within(p, home) || Within(p, Canonical(home))) {
		return p
	}
	for _, pre := range []string{"/private/tmp", "/private/var/folders", "/tmp"} {
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return filepath.Join(SystemRoot, p)
		}
	}
	return p
}
