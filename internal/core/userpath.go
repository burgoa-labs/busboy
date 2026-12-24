package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// This file is the one place a path a person or agent typed becomes a path
// busboy acts on. Every command that takes a path (rm, clean PATH,
// protect, unprotect, restore, volumes, start --config and --project, MCP
// clean_plan paths, output files such as stats --html and map --out) goes
// through ResolveUserPath or ResolveOutputPath. The rules:
//
//   - ~ is $HOME written in full, keeping ".", ".." and a trailing slash.
//   - The path is walked one part at a time from /, by busboy itself, the
//     way the system walks it: each part is looked up in the real folder
//     reached so far, and a symlink is replaced by where it points before
//     the walk goes on. Nothing is ever cleaned lexically.
//   - ".." is looked up in the real folder before it, so that folder must
//     exist and be searchable: a missing folder, a file, a dangling symlink,
//     a symlink loop or a folder busboy may not search (permission denied)
//     before a ".." is an error, never a guess.
//   - A path ending in "/", "/." or "/.." names a folder: it must reach an
//     existing folder (a live symlink to a folder counts), or it is an
//     error. The suffix is never stripped before that is checked.
//   - A symlink on the way that points nowhere is an error. Only when the
//     command allows it may the last part (or, with MissingParents, the
//     parts after the last "..") be missing.

// PathMode says what a command accepts as the named path.
type PathMode struct {
	// KeepLink: a final symlink is the link itself (bb rm moves the link).
	// Otherwise a live final symlink is followed.
	KeepLink bool
	// MustExist: the named object must exist.
	MustExist bool
	// MissingParents: folders after the last ".." may be missing too (a pin
	// on a future path). Without it only the last part may be missing.
	MissingParents bool
	// MissingDir: a path ending in "/" or "/." may name a folder that does
	// not exist now (restore names a held folder by its original path). The
	// caller must then check that what it matches is a folder.
	MissingDir bool
	// TrueCase: each part takes the spelling stored on disk where the volume
	// ignores case, so ~/.SSH is checked as ~/.ssh.
	TrueCase bool
}

// UserPath is a resolved path a person or agent named.
type UserPath struct {
	Arg     string // as typed
	Path    string // where it really is (see PathMode)
	Exists  bool   // something (a link counts) is at Path
	IsLink  bool   // Path is a symlink (only with KeepLink, or a dangling one)
	IsDir   bool   // Path is a folder (after a final live link unless KeepLink)
	DirForm bool   // the path ended in "/", "/." or "/..": it names a folder
	// Links are the symlinks the walk followed, where it found them (real
	// folder + name), and UserLinks the ones that are not root's own system
	// links (/tmp, /var, /etc): an output file is never written through
	// one.
	Links     []string
	UserLinks []string
}

// UserPathError is a named path that can't be used. Why is a sentence for
// the person; Err is the system's error, for errors.Is.
type UserPathError struct {
	Arg string
	Why string
	Err error
}

func (e *UserPathError) Error() string { return e.Why }
func (e *UserPathError) Unwrap() error { return e.Err }

// ErrNotAFolder is a path written as a folder ("/", "/." or "/..") that
// reaches a file.
var ErrNotAFolder = errors.New("not a folder")

// ErrNamesFolder is an output path written as a folder.
var ErrNamesFolder = errors.New("names a folder, not a file")

// ErrThroughSymlink is an output path that reaches its folder through a
// symlink.
var ErrThroughSymlink = errors.New("goes through a symlink")

// DirForm reports a path that ends in "/", "/." or "/..": one that names
// the folder it reaches, whatever the last part is.
func DirForm(p string) bool {
	if len(p) > 1 && strings.HasSuffix(p, "/") {
		return true
	}
	base := p[strings.LastIndex(p, "/")+1:]
	return base == "." || base == ".."
}

// PathWhy is the sentence for a named path that can't be followed.
func PathWhy(arg string, err error) string {
	var ue *UserPathError
	if errors.As(err, &ue) {
		return ue.Why
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return arg + " does not exist (a folder on the way is missing); nothing was guessed"
	case errors.Is(err, syscall.ENOTDIR):
		return arg + " does not exist (a part of the path is a file, not a folder)"
	case errors.Is(err, syscall.ELOOP) || (err != nil && strings.Contains(err.Error(), "too many links")):
		return arg + " can't be followed: too many levels of symlinks"
	case errors.Is(err, fs.ErrPermission):
		return arg + " can't be followed: permission denied reading a folder on the way"
	}
	if err == nil {
		return arg + " can't be followed to a real location"
	}
	return arg + " can't be followed to a real location: " + err.Error()
}

func pathErr(arg string, err error) error {
	return &UserPathError{Arg: arg, Why: PathWhy(arg, err), Err: err}
}

// userAbs expands ~ and makes arg absolute without cleaning it.
func userAbs(arg string) (string, error) {
	if arg == "" {
		return "", &UserPathError{Arg: arg, Why: "the path is blank", Err: fs.ErrInvalid}
	}
	p, err := absNoClean(ExpandHome(arg))
	if err != nil {
		return "", pathErr(arg, err)
	}
	return p, nil
}

// maxLinks is how many symlinks one walk follows before it calls the path
// a loop, as the system does.
const maxLinks = 40

// walker walks one named path. It never calls filepath.EvalSymlinks or
// filepath.Clean on a path that is still to be followed.
type walker struct {
	arg       string
	hops      int
	links     []string
	userLinks []string
}

// lookup is lstat of name in the real folder dir. A failure is the
// system's own error for that lookup (permission denied when dir can't be
// searched, not a folder when dir is a file).
func lookup(dir, name string) (string, os.FileInfo, error) {
	p := dir + "/" + name
	if dir == "/" {
		p = "/" + name
	}
	fi, err := os.Lstat(p)
	return p, fi, err
}

// up applies ".." in the real folder cur: the lookup must work there (cur
// exists, is a folder and can be searched), then the walk is in its parent.
func up(cur string) (string, error) {
	if _, _, err := lookup(cur, ".."); err != nil {
		return "", err
	}
	if cur == "/" {
		return "/", nil
	}
	return filepath.Dir(cur), nil
}

// dot applies "." in the real folder cur: like "..", it is a lookup there.
func dot(cur string) error {
	_, _, err := lookup(cur, ".")
	return err
}

// follow replaces the symlink at link (found in a real folder) with the
// real place it points to, which must exist.
func (w *walker) follow(link string, fi os.FileInfo) (string, error) {
	if w.hops++; w.hops > maxLinks {
		return "", syscall.ELOOP
	}
	w.links = append(w.links, link)
	if !systemLink(link, fi) {
		w.userLinks = append(w.userLinks, link)
	}
	t, err := os.Readlink(link)
	if err != nil {
		return "", err
	}
	start := filepath.Dir(link)
	if strings.HasPrefix(t, "/") {
		start = "/"
	}
	return w.resolve(start, t)
}

// resolve walks rel (a link's target) from the real folder start. Every
// part must exist; the result is a real path with no symlinks.
func (w *walker) resolve(start, rel string) (string, error) {
	cur := start
	for _, c := range strings.Split(rel, "/") {
		switch c {
		case "":
			continue
		case ".":
			if err := dot(cur); err != nil {
				return "", err
			}
			continue
		case "..":
			var err error
			if cur, err = up(cur); err != nil {
				return "", err
			}
			continue
		}
		p, fi, err := lookup(cur, c)
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if p, err = w.follow(p, fi); err != nil {
				return "", err
			}
		}
		cur = p
	}
	return cur, nil
}

// systemLink reports root's own link in a folder only root can change
// (macOS's /tmp, /var and /etc): following it can't redirect a write.
func systemLink(link string, fi os.FileInfo) bool {
	if uid, ok := fileUID(fi); !ok || uid != 0 {
		return false
	}
	pfi, err := os.Lstat(filepath.Dir(link))
	if err != nil {
		return false
	}
	uid, ok := fileUID(pfi)
	return ok && uid == 0 && pfi.Mode().Perm()&0o022 == 0
}

func fileUID(fi os.FileInfo) (uint32, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Uid, true
	}
	return 0, false
}

// ResolveUserPath resolves a path a person or agent named, by the rules at
// the top of this file.
func ResolveUserPath(arg string, m PathMode) (UserPath, error) {
	out := UserPath{Arg: arg}
	abs, err := userAbs(arg)
	if err != nil {
		return out, err
	}
	out.DirForm = DirForm(abs)
	// The parts as written. A trailing "/" or "/." only says "a folder":
	// it is kept apart from the parts to walk.
	parts := strings.Split(abs, "/")
	endsDot := false
	for len(parts) > 1 && (parts[len(parts)-1] == "" || parts[len(parts)-1] == ".") {
		if parts[len(parts)-1] == "." {
			endsDot = true
		}
		parts = parts[:len(parts)-1]
	}
	lastUp := -1
	for i, c := range parts {
		if c == ".." {
			lastUp = i
		}
	}
	final := len(parts) - 1
	for final > 0 && parts[final] == "" {
		final--
	}
	w := &walker{arg: arg}
	fail := func(err error) (UserPath, error) {
		if errors.Is(err, syscall.ELOOP) {
			return out, pathErr(arg, syscall.ELOOP)
		}
		return out, pathErr(arg, err)
	}
	cur := "/"
	missing := false // a part was missing: cur is as written from there on
	for i, c := range parts {
		last := i == final
		switch c {
		case "":
			continue
		case ".":
			if missing {
				return fail(fs.ErrNotExist)
			}
			if err := dot(cur); err != nil {
				return fail(err)
			}
			continue
		case "..":
			if missing {
				return fail(fs.ErrNotExist)
			}
			if cur, err = up(cur); err != nil {
				return fail(err)
			}
			continue
		}
		p := filepath.Join(cur, c)
		if missing {
			cur = p
			continue
		}
		p, fi, err := lookup(cur, c)
		if errors.Is(err, fs.ErrNotExist) {
			ok := false
			switch {
			case last && out.DirForm:
				ok = m.MissingDir && !m.MustExist
			case last:
				ok = !m.MustExist
			default:
				ok = m.MissingParents && !m.MustExist && i > lastUp
			}
			if !ok {
				if last && out.DirForm {
					return out, &UserPathError{Arg: arg, Err: err,
						Why: arg + " names a folder (it ends in / or /.) that does not exist; nothing was guessed"}
				}
				if last {
					return out, &UserPathError{Arg: arg, Err: err, Why: arg + " does not exist"}
				}
				return fail(err)
			}
			missing, cur = true, p
			continue
		}
		if err != nil {
			return fail(err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			cur = p
			continue
		}
		if last && m.KeepLink && !out.DirForm {
			// The named path is the link itself (bb rm moves the link).
			out.Path, out.Exists, out.IsLink = p, true, true
			out.Links, out.UserLinks = w.links, w.userLinks
			return finishUser(out, m)
		}
		r, ferr := w.follow(p, fi)
		if ferr != nil {
			if errors.Is(ferr, fs.ErrNotExist) {
				if last && !out.DirForm {
					// A dangling final link is the link itself: nothing
					// is behind it to name.
					out.Path, out.Exists, out.IsLink = p, true, true
					out.Links, out.UserLinks = w.links, w.userLinks
					return finishUser(out, m)
				}
				if last {
					return out, &UserPathError{Arg: arg, Err: ferr,
						Why: arg + " names a folder (it ends in / or /.), but " + p + " is a symlink that points to nothing; nothing was guessed"}
				}
				return out, &UserPathError{Arg: arg, Err: ferr,
					Why: arg + " can't be followed: " + p + " is a symlink that points to nothing; nothing was guessed"}
			}
			return fail(ferr)
		}
		cur = r
	}
	out.Path, out.Links, out.UserLinks = cur, w.links, w.userLinks
	if missing {
		return finishUser(out, m)
	}
	fi, err := os.Lstat(cur)
	if err != nil {
		return fail(err)
	}
	out.Exists, out.IsDir = true, fi.IsDir()
	if out.DirForm {
		if !fi.IsDir() {
			return out, &UserPathError{Arg: arg, Err: ErrNotAFolder,
				Why: arg + " names a folder (it ends in / or /.), but " + cur + " is not a folder; nothing was guessed"}
		}
		if endsDot {
			// "/." is a lookup in the folder, like "..".
			if err := dot(cur); err != nil {
				return fail(err)
			}
		}
	}
	return finishUser(out, m)
}

func finishUser(u UserPath, m PathMode) (UserPath, error) {
	if m.TrueCase && u.Path != "" {
		u.Path = TrueCase(u.Path)
	}
	return u, nil
}

// ResolveOutputPath checks a file path to write (stats --html, map --out
// and the other exports) before anything is created or replaced, with the
// same walker as every other path. A path written as a folder is refused.
// Missing folders after the last ".." are fine (they are created). A
// symlink anywhere on the way (before a "..", or as a folder) is refused,
// unless it is one of root's own system links: busboy never writes through
// a symlink. A final symlink is returned as the link, so the
// publisher refuses it too. The result has no "..", "." or symlinked
// folder in it.
func ResolveOutputPath(arg string) (string, error) {
	abs, err := userAbs(arg)
	if err != nil {
		return "", err
	}
	if DirForm(abs) {
		return "", &UserPathError{Arg: arg, Err: ErrNamesFolder,
			Why: arg + " names a folder (it ends in / or /. or /..); name the file to write"}
	}
	u, err := ResolveUserPath(arg, PathMode{KeepLink: true, MissingParents: true})
	if err != nil {
		return "", err
	}
	if len(u.UserLinks) > 0 {
		return "", &UserPathError{Arg: arg, Err: ErrThroughSymlink,
			Why: arg + " goes through " + u.UserLinks[0] + ", which is a symlink; busboy never writes through a symlink"}
	}
	if u.Exists && u.IsDir && !u.IsLink {
		return "", &UserPathError{Arg: arg, Err: ErrNamesFolder,
			Why: arg + " is a folder; name the file to write"}
	}
	return u.Path, nil
}
