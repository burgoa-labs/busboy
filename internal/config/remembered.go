package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/burgoa-labs/busboy/internal/core"
)

// Remembered is one entry of ~/.busboy/remembered.yaml: an exact
// path, or "everything named NAME next to it" (PARENT/*/NAME), that bb rm
// --remember saved. Scans list what it names as review items; only an
// explicit bb rm pick moves them. Names are literal: [, ], *, ? and { in a
// file name match only themselves.
type Remembered struct {
	Path    string    `yaml:"path" json:"path"`
	Match   string    `yaml:"match,omitempty" json:"match,omitempty"`
	Added   time.Time `yaml:"added" json:"added"`
	Version string    `yaml:"version" json:"version"`
}

// How a remembered entry matches.
const (
	MatchExact = "exact" // this path, taken literally
	MatchName  = "name"  // PARENT/*/NAME: NAME, literally, in every folder inside PARENT
)

// Kind is how the entry matches. An entry saved without match (by an earlier
// 1.0.0 build) is exact, unless it has the shape the name choice saved:
// PARENT/*/NAME.
func (r Remembered) Kind() string {
	if r.Match != "" {
		return r.Match
	}
	if _, _, ok := nameShape(core.ExpandHome(r.Path)); ok {
		return MatchName
	}
	return MatchExact
}

// nameShape splits PARENT/*/NAME as written, part by part and never
// cleaned (a ".." in PARENT is followed by the path checker). NAME
// must be a plain name: "", "." and ".." name no file.
func nameShape(p string) (parent, name string, ok bool) {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "", "", false
	}
	rest, name := p[:i], p[i+1:]
	j := strings.LastIndex(rest, "/")
	if j < 0 || rest[j+1:] != "*" || name == "" || name == "." || name == ".." {
		return "", "", false
	}
	parent = rest[:j]
	if parent == "" {
		parent = "/"
	}
	return parent, name, true
}

// Paths lists what the entry names: the exact path, taken literally, or
// for the name choice each PARENT/<folder>/NAME that exists. Nothing is
// expanded as a glob, so report[1].txt never matches report1.txt.
func (r Remembered) Paths() []string {
	out, _ := r.PathsErr()
	return out
}

// PathsErr is Paths, plus the errors reading PARENT or searching a folder
// inside it for the name choice (each an *fs.PathError, joined), so a scan
// that couldn't look everywhere says it is partial.
func (r Remembered) PathsErr() ([]string, error) {
	p := core.ExpandHome(r.Path)
	if r.Kind() != MatchName {
		// Exact: the scan resolves it with the path checker (chosen.Resolve).
		return []string{p}, nil
	}
	written, name, ok := nameShape(p)
	if !ok {
		return nil, nil
	}
	// PARENT goes through the one path checker: ".." after
	// symlinks, and a part that can't be followed is a read problem (the
	// scan is partial), never a lexical guess. A PARENT that is gone lists
	// nothing.
	u, err := core.ResolveUserPath(written, core.PathMode{MustExist: true})
	if err != nil {
		return nil, &fs.PathError{Op: "resolve", Path: written, Err: unwrapPathErr(err)}
	}
	parent := u.Path
	ents, err := os.ReadDir(parent)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: parent, Err: unwrapPathErr(err)}
	}
	var out []string
	var errs []error
	for _, e := range ents {
		c := filepath.Join(parent, e.Name(), name)
		_, err := os.Lstat(c)
		switch {
		case err == nil:
			out = append(out, c)
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			// No NAME in this folder, or not a folder: nothing to list.
		default:
			// A folder that can't be searched may hide NAME: the scan
			// must say it is partial, never publish a complete review.
			errs = append(errs, &fs.PathError{Op: "lstat", Path: filepath.Join(parent, e.Name()), Err: unwrapPathErr(err)})
		}
	}
	return out, errors.Join(errs...)
}

func unwrapPathErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	if u := errors.Unwrap(err); u != nil {
		return u
	}
	return err
}

func (r Remembered) key() string { return core.ExpandHome(r.Path) + "\x00" + r.Kind() }

type rememberedFile struct {
	Remembered []Remembered `yaml:"remembered"`
}

// RememberedPath is ~/.busboy/remembered.yaml.
func RememberedPath() string { return core.ExpandHome("~/.busboy/remembered.yaml") }

// LoadRemembered reads remembered.yaml. A missing file is no entries; a file
// that can't be read or parsed is a config error naming the file.
func LoadRemembered() ([]Remembered, error) {
	p := RememberedPath()
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		e := newErr("config.err.read", "source", p, "detail", err.Error())
		e.Err = err
		return nil, Errors{e}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, Errors{newErr("config.err.read", "source", p, "detail", "it is a symlink; busboy reads and writes this file only as a regular file")}
	}
	b, err := os.ReadFile(p)
	if err != nil {
		e := newErr("config.err.read", "source", p, "detail", err.Error())
		e.Err = err
		return nil, Errors{e}
	}
	var f rememberedFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, Errors{newErr("config.err.parse", "source", p, "detail", err.Error())}
	} else if err == nil {
		// The whole file must parse: a second document, or a malformed one
		// after the first, is never ignored, so a later save can't drop it
		var extra yaml.Node
		if err := dec.Decode(&extra); err == nil {
			return nil, Errors{newErr("config.err.parse", "source", p, "detail", "a second YAML document follows the first; busboy reads one list of entries and changes nothing until the file is fixed")}
		} else if !errors.Is(err, io.EOF) {
			return nil, Errors{newErr("config.err.parse", "source", p, "detail", err.Error()+" (after the first YAML document); busboy changes nothing until the file is fixed")}
		}
	}
	// The decoder drops a null entry ("- ", "- null", "- ~") from a list
	// without a word, and a later save would erase it: every entry must be
	// an entry.
	if why := rememberedShape(b); why != "" {
		return nil, Errors{newErr("config.err.parse", "source", p, "detail", why+"; busboy changes nothing until the file is fixed")}
	}
	for i, r := range f.Remembered {
		if strings.TrimSpace(r.Path) == "" {
			return nil, Errors{newErr("config.err.parse", "source", p, "detail", fmt.Sprintf("entry %d has no path", i+1))}
		}
		if !strings.HasPrefix(core.ExpandHome(r.Path), "/") {
			return nil, Errors{newErr("config.err.parse", "source", p, "detail", fmt.Sprintf("entry %d: %q is not an absolute path", i+1, r.Path))}
		}
		switch r.Match {
		case "", MatchExact:
		case MatchName:
			if _, _, ok := nameShape(core.ExpandHome(r.Path)); !ok {
				return nil, Errors{newErr("config.err.parse", "source", p, "detail", fmt.Sprintf("entry %d: match: name needs a path shaped PARENT/*/NAME, not %q", i+1, r.Path))}
			}
		default:
			return nil, Errors{newErr("config.err.parse", "source", p, "detail", fmt.Sprintf("entry %d: match must be exact or name, not %q", i+1, r.Match))}
		}
	}
	return f.Remembered, nil
}

// rememberedShape checks the first YAML document's shape, which decoding
// into Go values can't see: remembered must be a list, and each item in it
// an entry with keys. It says what is wrong, or "".
func rememberedShape(b []byte) string {
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return ""
	}
	// Anchors, aliases and merge keys ("<<") let entries come from
	// somewhere other than the literal list, where the decoder drops a null
	// one without a word and a later save would erase it. busboy writes this
	// file without them; one written by hand is a config error.
	if why := yamlIndirection(doc.Content[0]); why != "" {
		return why
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "remembered" {
			continue
		}
		v := deref(root.Content[i+1])
		if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
			return "" // "remembered:" with no entries
		}
		if v.Kind != yaml.SequenceNode {
			return ""
		}
		for j, e := range v.Content {
			e = deref(e)
			if e.Kind == yaml.ScalarNode && e.Tag == "!!null" {
				return fmt.Sprintf("entry %d (line %d) is empty (a \"- \" with nothing after it, or null)", j+1, e.Line)
			}
			if e.Kind != yaml.MappingNode {
				return fmt.Sprintf("entry %d (line %d) is not an entry with a path", j+1, e.Line)
			}
		}
	}
	return ""
}

// yamlIndirection names the first anchor, alias or merge key in n, or "".
func yamlIndirection(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	switch {
	case n.Kind == yaml.AliasNode:
		return fmt.Sprintf("line %d uses a YAML alias (*%s); write each entry out in full", n.Line, n.Value)
	case n.Anchor != "":
		return fmt.Sprintf("line %d sets a YAML anchor (&%s); write each entry out in full", n.Line, n.Anchor)
	case n.Kind == yaml.ScalarNode && (n.Tag == "!!merge" || (n.Value == "<<" && n.Style == 0)):
		return fmt.Sprintf("line %d uses a YAML merge key (<<); write each entry out in full", n.Line)
	}
	for _, c := range n.Content {
		if why := yamlIndirection(c); why != "" {
			return why
		}
	}
	return ""
}

// deref follows a YAML alias to the node it names.
func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// AddRemembered adds entries (Path and Match) not already in the file and
// writes it atomically, never through a symlink. The caller holds the state
// lock. It returns the entries it added and the ones that were already there.
func AddRemembered(want []Remembered, version string, now time.Time) (added, already []Remembered, err error) {
	cur, err := LoadRemembered()
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	for _, r := range cur {
		have[r.key()] = true
	}
	for _, w := range want {
		e := Remembered{Path: w.Path, Match: w.Kind(), Added: now.UTC().Truncate(time.Second), Version: version}
		if have[e.key()] {
			already = append(already, e)
			continue
		}
		have[e.key()] = true
		cur = append(cur, e)
		added = append(added, e)
	}
	if len(added) == 0 {
		return nil, already, nil
	}
	var buf bytes.Buffer
	buf.WriteString("# Paths you asked busboy to remember (bb rm --remember). Scans list what they\n# match as review items; only bb rm moves them. Delete an entry to forget it.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(rememberedFile{Remembered: cur}); err != nil {
		return nil, nil, err
	}
	p := RememberedPath()
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("%s is a symlink; busboy never writes through one", p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, nil, err
	}
	if err := core.WriteFileAtomic(p, buf.Bytes(), 0o600); err != nil {
		return nil, nil, err
	}
	return added, already, nil
}
