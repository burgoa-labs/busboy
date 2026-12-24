// Package gitignore decides, without running git, whether git check-ignore
// would call a path ignored. It reads only files, the way git does: the
// .gitignore files from the work tree's top down to the path (a folder that
// is already ignored hides the files below it), info/exclude,
// core.excludesFile (or its default) from the config files git reads, and
// the index (a path with anything tracked at or under it is never ignored,
// as check-ignore reports it).
//
// It never guesses: anything it can't read or doesn't understand (an
// unreadable or symlinked .gitignore, a conditional include that may set
// core.excludesFile, a split or sparse index over the path, a git
// environment override, a path with glob characters) makes the answer
// Unknown. It never starts a program and never writes.
package gitignore

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/burgoa-labs/busboy/internal/gitfile"
)

// State is the answer for one path.
type State int

const (
	Unknown State = iota
	Ignored
	NotIgnored
)

func (s State) String() string {
	switch s {
	case Ignored:
		return "ignored"
	case NotIgnored:
		return "not_ignored"
	}
	return "unknown"
}

// Checker answers for many paths, reading each repository once. It is safe
// for concurrent use.
type Checker struct {
	gate  chan struct{}
	repos map[string]*repoState
}

// New returns an empty Checker.
func New() *Checker { return &Checker{gate: make(chan struct{}, 1), repos: map[string]*repoState{}} }

const (
	maxPatternFile = 1 << 20   // a bigger ignore file isn't read: Unknown
	maxIndexFile   = 128 << 20 // likewise for the index
)

var errTooLarge = errors.New("file too large to read")

// envOverrides change which repository, index or config git would use.
var envOverrides = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_CONFIG_PARAMETERS",
	"GIT_NAMESPACE", "GIT_OBJECT_DIRECTORY", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"}

// systemConfigs are where git builds found on a Mac read their system
// config. Which one applies depends on the git binary, so a key set in any
// of them is unsure unless the global or repo config sets it.
var systemConfigs = []string{"/etc/gitconfig", "/opt/homebrew/etc/gitconfig", "/usr/local/etc/gitconfig",
	"/Library/Developer/CommandLineTools/usr/share/git-core/gitconfig",
	"/Applications/Xcode.app/Contents/Developer/usr/share/git-core/gitconfig"}

// Check answers for path inside the work tree whose top is root (the folder
// with the .git entry git would find from path). Both are canonical. err
// says why the answer is Unknown.
func (c *Checker) Check(ctx context.Context, root, path string) (state State, checkErr error) {
	if err := ctx.Err(); err != nil {
		return Unknown, err
	}
	defer func() {
		if err := ctx.Err(); err != nil {
			state, checkErr = Unknown, err
		}
	}()
	for _, k := range envOverrides {
		if os.Getenv(k) != "" {
			return Unknown, errors.New(k + " is set")
		}
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return Unknown, errors.New("path is not inside the work tree")
	}
	rel = filepath.ToSlash(rel)
	if strings.ContainsAny(rel, "*?[\\") {
		return Unknown, errors.New("path has glob characters (git would match it as a pattern)")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return Unknown, err
	}

	select {
	case <-ctx.Done():
		return Unknown, ctx.Err()
	case c.gate <- struct{}{}:
	}
	defer func() { <-c.gate }()
	if err := ctx.Err(); err != nil {
		return Unknown, err
	}
	r := c.repos[root]
	if r == nil {
		r = loadRepo(ctx, root)
		if err := ctx.Err(); err != nil {
			return Unknown, err
		}
		c.repos[root] = r
	}
	if r.err != nil {
		return Unknown, r.err
	}
	if tracked, ok := r.index.tracked(rel); !ok {
		return Unknown, errors.New("a sparse index folder covers the path")
	} else if tracked {
		return NotIgnored, nil // check-ignore never calls a tracked path ignored
	}

	comps := strings.Split(rel, "/")
	var lists [][]pattern // per-folder .gitignore lists, top first
	for k := 0; k < len(comps); k++ {
		if err := ctx.Err(); err != nil {
			return Unknown, err
		}
		dir := strings.Join(comps[:k], "/")
		if k > 0 {
			// A folder that is already ignored: everything inside is, and
			// its own .gitignore is never read.
			if p, ok := r.decide(ctx, lists, dir, true); ok && !p.negative {
				return Ignored, nil
			}
		}
		pats, err := r.dirPatterns(ctx, root, dir)
		if err != nil {
			return Unknown, err
		}
		lists = append(lists, pats)
	}
	if p, ok := r.decide(ctx, lists, rel, fi.IsDir()); ok && !p.negative {
		return Ignored, nil
	}
	return NotIgnored, nil
}

type repoState struct {
	err      error
	fold     bool
	info     []pattern // $GIT_COMMON_DIR/info/exclude
	excludes []pattern // core.excludesFile
	index    *index
	dirs     map[string]dirList
}

type dirList struct {
	pats []pattern
	err  error
}

// decide checks deeper .gitignore files
// first, then info/exclude, then core.excludesFile; the last matching line
// of the first list with a match decides.
func (r *repoState) decide(ctx context.Context, lists [][]pattern, rel string, isDir bool) (pattern, bool) {
	for i := len(lists) - 1; i >= 0 && ctx.Err() == nil; i-- {
		if p, ok := lastMatch(ctx, lists[i], rel, isDir, r.fold); ok {
			return p, true
		}
	}
	if p, ok := lastMatch(ctx, r.info, rel, isDir, r.fold); ok {
		return p, true
	}
	return lastMatch(ctx, r.excludes, rel, isDir, r.fold)
}

func (r *repoState) dirPatterns(ctx context.Context, root, dir string) ([]pattern, error) {
	if l, ok := r.dirs[dir]; ok {
		return l.pats, l.err
	}
	rel := ".gitignore"
	if dir != "" {
		rel = dir + "/.gitignore"
	}
	var l dirList
	data, err := readSmall(ctx, filepath.Join(root, filepath.FromSlash(rel)), false, maxPatternFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if r.index.skipWorktree[rel] {
			// git reads a sparse checkout's missing .gitignore from the index.
			l.err = errors.New(rel + " is only in the index")
		}
	case err != nil:
		l.err = errors.New(rel + ": " + err.Error())
	default:
		l.pats = parsePatterns(ctx, data, dir)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.dirs[dir] = l
	return l.pats, l.err
}

func loadRepo(ctx context.Context, root string) *repoState {
	r := &repoState{dirs: map[string]dirList{}}
	fail := func(err error) *repoState { r.err = err; return r }

	gitDir := filepath.Join(root, ".git")
	fi, err := os.Lstat(gitDir)
	switch {
	case err != nil:
		return fail(err)
	case fi.IsDir():
	case fi.Mode().IsRegular():
		// The same strict gitfile parser as scan discovery.
		admin, missing, err := gitfile.Resolve(root)
		if err != nil {
			return fail(err)
		}
		if missing {
			return fail(errors.New(".git file points at a folder that does not exist"))
		}
		gitDir = admin
	default:
		return fail(errors.New(".git is neither a folder nor a file"))
	}
	common := gitDir
	if data, err := readSmall(ctx, filepath.Join(gitDir, "commondir"), false, 4096); err == nil {
		p := strings.TrimRight(string(data), "\r\n")
		if p == "" || strings.ContainsAny(p, "\r\n\x00") {
			return fail(errors.New("invalid commondir"))
		}
		common, err = filepath.EvalSymlinks(gitfile.AbsoluteTarget(gitDir, p))
		if err != nil {
			return fail(err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(err)
	}
	if !isDir(ctx, filepath.Join(common, "objects")) || !isDir(ctx, filepath.Join(common, "refs")) {
		return fail(errors.New("not a git repository"))
	}

	s := settings{}
	home, _ := os.UserHomeDir()
	if v, ok := parseBool(os.Getenv("GIT_CONFIG_NOSYSTEM")); !ok || !v {
		if p := os.Getenv("GIT_CONFIG_SYSTEM"); p != "" {
			readConfig(ctx, s, p, true, 0)
		} else {
			for _, p := range systemConfigs {
				readConfig(ctx, s, p, false, 0)
			}
		}
	}
	if p := os.Getenv("GIT_CONFIG_GLOBAL"); p != "" {
		readConfig(ctx, s, p, true, 0)
	} else {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			readConfig(ctx, s, filepath.Join(xdg, "git", "config"), true, 0)
		} else if home != "" {
			readConfig(ctx, s, filepath.Join(home, ".config", "git", "config"), true, 0)
		}
		if home != "" {
			readConfig(ctx, s, filepath.Join(home, ".gitconfig"), true, 0)
		}
	}
	if err := readRepoConfig(ctx, s, filepath.Join(common, "config")); err != nil {
		return fail(err)
	}
	wc := s.get(keyWorktreeConfig)
	if wc.unsure {
		return fail(errors.New("extensions.worktreeConfig can't be read"))
	}
	if wc.set {
		on, ok := parseBool(wc.value)
		if !ok {
			return fail(errors.New("bad extensions.worktreeConfig"))
		}
		if on {
			readConfig(ctx, s, filepath.Join(gitDir, "config.worktree"), true, 0)
		}
	}
	if err := envConfig(ctx, s); err != nil {
		return fail(err)
	}
	for _, k := range []string{keyBare, keyWorktree, keyIgnoreCase, keyObjectFormat, keyExcludesFile} {
		if s.get(k).unsure {
			return fail(errors.New(k + " may be set by a config file busboy can't evaluate"))
		}
	}
	if b := s.get(keyBare); b.set {
		if v, ok := parseBool(b.value); !ok || v {
			return fail(errors.New("core.bare is set"))
		}
	}
	if s.get(keyWorktree).set {
		return fail(errors.New("core.worktree is set"))
	}
	if ic := s.get(keyIgnoreCase); ic.set {
		v, ok := parseBool(ic.value)
		if !ok {
			return fail(errors.New("bad core.ignoreCase"))
		}
		r.fold = v
	}
	hashLen := 20
	if of := s.get(keyObjectFormat); of.set {
		switch strings.ToLower(of.value) {
		case "sha1":
		case "sha256":
			hashLen = 32
		default:
			return fail(errors.New("unknown extensions.objectFormat"))
		}
	}

	head, err := readSmall(ctx, filepath.Join(gitDir, "HEAD"), false, gitfile.Limit)
	if err != nil {
		return fail(err)
	}
	value := strings.TrimRight(string(head), "\r\n")
	if target, symbolic := strings.CutPrefix(value, "ref:"); symbolic {
		if !gitfile.ValidRef(strings.TrimLeft(target, " \t")) {
			return fail(errors.New("invalid symbolic HEAD"))
		}
	} else if !gitfile.ObjectID(value, hashLen) {
		return fail(errors.New("invalid detached HEAD"))
	}

	// core.excludesFile, or git's default, then info/exclude.
	ex := s.get(keyExcludesFile)
	excludes := ""
	switch {
	case ex.set:
		if ex.value == "" || strings.HasPrefix(ex.value, "%(") || (strings.HasPrefix(ex.value, "~") && !strings.HasPrefix(ex.value, "~/") && ex.value != "~") {
			return fail(errors.New("core.excludesFile can't be resolved"))
		}
		excludes = expandUser(ex.value)
		if !filepath.IsAbs(excludes) {
			excludes = filepath.Join(root, excludes) // git runs it from the work tree's top
		}
	case os.Getenv("XDG_CONFIG_HOME") != "":
		excludes = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "git", "ignore")
	case home != "":
		excludes = filepath.Join(home, ".config", "git", "ignore")
	}
	if excludes != "" {
		data, err := readSmall(ctx, excludes, true, maxPatternFile)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(errors.New("core.excludesFile: " + err.Error()))
		}
		r.excludes = parsePatterns(ctx, data, "")
	}
	data, err := readSmall(ctx, filepath.Join(common, "info", "exclude"), true, maxPatternFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(errors.New("info/exclude: " + err.Error()))
	}
	r.info = parsePatterns(ctx, data, "")

	data, err = readSmall(ctx, filepath.Join(gitDir, "index"), true, maxIndexFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.index = &index{}
	case err != nil:
		return fail(errors.New("index: " + err.Error()))
	default:
		if r.index, err = parseIndex(ctx, data, hashLen); err != nil {
			return fail(errors.New("index: " + err.Error()))
		}
	}
	return r
}

// envConfig applies GIT_CONFIG_COUNT with GIT_CONFIG_KEY_<n> and
// GIT_CONFIG_VALUE_<n>, which git reads after every config file.
func envConfig(ctx context.Context, s settings) error {
	v := os.Getenv("GIT_CONFIG_COUNT")
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 10000 {
		return errors.New("bad GIT_CONFIG_COUNT")
	}
	for i := range n {
		if err := ctx.Err(); err != nil {
			return err
		}
		key, ok := os.LookupEnv("GIT_CONFIG_KEY_" + strconv.Itoa(i))
		value, vok := os.LookupEnv("GIT_CONFIG_VALUE_" + strconv.Itoa(i))
		first, last := strings.IndexByte(key, '.'), strings.LastIndexByte(key, '.')
		if !ok || !vok || first <= 0 || last == len(key)-1 {
			return errors.New("bad GIT_CONFIG_KEY_" + strconv.Itoa(i))
		}
		key = strings.ToLower(key[:first]) + key[first:last] + strings.ToLower(key[last:])
		switch {
		case key == "include.path" || strings.HasPrefix(key, "includeif."):
			s.doubtAll()
		case wantedKeys[key]:
			s.assign(key, value, "")
		}
	}
	return nil
}

// readSmall reads a regular file up to limit bytes. follow=false never
// follows a symlink (git opens in-tree .gitignore files that way).
func readSmall(ctx context.Context, path string, follow bool, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := gitfile.OpenRegular(path, follow, limit)
	if err != nil {
		// A dangling metadata symlink is different from an absent file.
		if errors.Is(err, fs.ErrNotExist) && follow {
			if _, linkErr := os.Lstat(path); !errors.Is(linkErr, fs.ErrNotExist) {
				return nil, fs.ErrInvalid
			}
		}
		return nil, err
	}
	defer f.Close()

	var data bytes.Buffer
	reader := io.LimitReader(f, limit+1)
	chunk := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := reader.Read(chunk)
		data.Write(chunk[:n])
		if int64(data.Len()) > limit {
			return nil, errTooLarge
		}
		if err == io.EOF {
			return data.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func isDir(ctx context.Context, p string) bool {
	if ctx.Err() != nil {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// index is what check-ignore needs from git's index: the tracked paths.
type index struct {
	names        []string // sorted
	sparseDirs   []string // sparse-index folder entries, "dir/"
	skipWorktree map[string]bool
}

// tracked reports whether the path or anything under it is in the index
// (check-ignore's pathspec match). ok=false when a sparse-index folder
// entry covers the path, so the answer is in a tree busboy doesn't read.
func (x *index) tracked(rel string) (tracked, ok bool) {
	if i := sort.SearchStrings(x.names, rel); i < len(x.names) && x.names[i] == rel {
		return true, true
	}
	if i := sort.SearchStrings(x.names, rel+"/"); i < len(x.names) && strings.HasPrefix(x.names[i], rel+"/") {
		return true, true
	}
	prefix := rel + "/"
	if i := sort.SearchStrings(x.sparseDirs, prefix); i < len(x.sparseDirs) && strings.HasPrefix(x.sparseDirs[i], prefix) {
		return true, true
	}
	for i := strings.IndexByte(rel, '/'); i >= 0; {
		dir := rel[:i+1]
		if n := sort.SearchStrings(x.sparseDirs, dir); n < len(x.sparseDirs) && x.sparseDirs[n] == dir {
			return false, false
		}
		next := strings.IndexByte(rel[i+1:], '/')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return false, true
}

// parseIndex reads git's index format, versions 2 to 4.
func parseIndex(ctx context.Context, b []byte, hashLen int) (*index, error) {
	bad := errors.New("unreadable index")
	var checksum hash.Hash
	switch hashLen {
	case sha1.Size:
		checksum = sha1.New()
	case sha256.Size:
		checksum = sha256.New()
	default:
		return nil, bad
	}
	if len(b) < 12+hashLen || string(b[:4]) != "DIRC" {
		return nil, bad
	}
	ver := binary.BigEndian.Uint32(b[4:])
	if ver < 2 || ver > 4 {
		return nil, errors.New("unsupported index version")
	}
	n := binary.BigEndian.Uint32(b[8:])
	end := len(b) - hashLen
	for block := range slices.Chunk(b[:end], 64<<10) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, _ = checksum.Write(block)
	}
	if !bytes.Equal(checksum.Sum(nil), b[end:]) {
		return nil, errors.New("index checksum mismatch")
	}
	x := &index{skipWorktree: map[string]bool{}}
	off := 12
	prev := ""
	var prevStage uint16
	for i := uint32(0); i < n; i++ {
		if i&255 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		start := off
		if off+40+hashLen+2 > end {
			return nil, bad
		}
		mode := binary.BigEndian.Uint32(b[off+24:])
		flags := binary.BigEndian.Uint16(b[off+40+hashLen:])
		off += 40 + hashLen + 2
		var ext uint16
		if flags&0x4000 != 0 {
			if ver < 3 || off+2 > end {
				return nil, bad
			}
			ext = binary.BigEndian.Uint16(b[off:])
			off += 2
			if ext&^0x6000 != 0 {
				return nil, errors.New("unsupported index entry flags")
			}
		}
		var name string
		if ver == 4 {
			strip, k := varint(b[off:end])
			if k == 0 || strip > uint64(len(prev)) {
				return nil, bad
			}
			off += k
			z := bytes.IndexByte(b[off:end], 0)
			if z < 0 {
				return nil, bad
			}
			name = prev[:len(prev)-int(strip)] + string(b[off:off+z])
			off += z + 1
		} else {
			z := bytes.IndexByte(b[off:end], 0)
			if z < 0 {
				return nil, bad
			}
			name = string(b[off : off+z])
			padStart := off + z
			off = start + ((padStart - start + 8) &^ 7)
			if off > end || len(bytes.Trim(b[padStart:off], "\x00")) != 0 {
				return nil, bad
			}
		}
		stage := flags >> 12 & 3
		if name < prev || (name == prev && stage <= prevStage) ||
			int(flags&0xfff) != min(len(name), 0xfff) {
			return nil, bad
		}
		prev, prevStage = name, stage
		entryPath := name
		switch mode {
		case 0o040000:
			if !strings.HasSuffix(name, "/") || ext&0x4000 == 0 || stage != 0 {
				return nil, bad
			}
			x.sparseDirs = append(x.sparseDirs, name)
			entryPath = strings.TrimSuffix(name, "/")
		case 0o100644, 0o100755, 0o120000, 0o160000:
			x.names = append(x.names, name)
		default:
			return nil, errors.New("unsupported index entry mode")
		}
		if !validIndexPath(entryPath) {
			return nil, bad
		}
		if ext&0x4000 != 0 {
			x.skipWorktree[name] = true
		}
	}
	sparse := false
	for off < end {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if end-off < 8 {
			return nil, bad
		}
		sig := string(b[off : off+4])
		size := int(binary.BigEndian.Uint32(b[off+4:]))
		if size < 0 || size > end-off-8 {
			return nil, bad
		}
		switch {
		case sig == "link":
			return nil, errors.New("split index")
		case sig == "sdir":
			if sparse || size != 0 {
				return nil, errors.New("unsupported sparse index extension")
			}
			sparse = true
		case sig[0] < 'A' || sig[0] > 'Z':
			return nil, errors.New("unknown required index extension")
		}
		off += 8 + size
	}
	if len(x.sparseDirs) != 0 && !sparse {
		return nil, bad
	}
	return x, nil
}

// validIndexPath checks index path components as bytes. Git allows
// filesystem names with invalid UTF-8.
func validIndexPath(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// varint decodes the offset encoding used by version 4 index entries.
// A zero width indicates an incomplete or overflowing encoding.
func varint(b []byte) (val uint64, k int) {
	if len(b) == 0 {
		return 0, 0
	}
	c := b[0]
	k = 1
	val = uint64(c & 127)
	for c&128 != 0 {
		val++
		if val == 0 || val>>57 != 0 || k >= len(b) {
			return 0, 0
		}
		c = b[k]
		k++
		val = val<<7 + uint64(c&127)
	}
	return val, k
}
