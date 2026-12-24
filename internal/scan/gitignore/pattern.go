package gitignore

import (
	"bytes"
	"context"
	"strings"
)

// pattern is one gitignore line, following the gitignore(5) pattern rules.
type pattern struct {
	text      string // without "!", the trailing "/" and (anchored) the leading "/"
	base      string // folder of the file it came from, relative to the work tree ("" = root)
	negative  bool
	mustBeDir bool
	noDir     bool // no slash: matches the basename at any depth
}

// parsePatterns reads a gitignore-format file's contents.
func parsePatterns(ctx context.Context, data []byte, base string) []pattern {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var out []pattern
	for line := range strings.SplitSeq(string(data), "\n") {
		if ctx.Err() != nil {
			return nil
		}
		line = strings.TrimSuffix(line, "\r")
		if line == "" || line[0] == '#' {
			continue
		}
		line = trimTrailingSpaces(line)
		if line == "" {
			continue
		}
		p := pattern{base: base}
		if line[0] == '!' {
			p.negative = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			p.mustBeDir = true
			line = line[:len(line)-1]
		}
		p.noDir = !strings.Contains(line, "/")
		p.text = strings.TrimPrefix(line, "/")
		out = append(out, p)
	}
	return out
}

// trimTrailingSpaces drops unescaped trailing spaces (not tabs), as git does.
func trimTrailingSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		escape := end - 1
		for escape > 0 && s[escape-1] == '\\' {
			escape--
		}
		if (end-1-escape)%2 == 1 {
			break
		}
		end--
	}
	return s[:end]
}

// matches reports whether p matches rel (relative to the work tree, no
// leading slash), whose last element is a folder when isDir.
func (p pattern) matches(ctx context.Context, rel string, isDir, fold bool) bool {
	if p.mustBeDir && !isDir {
		return false
	}
	if p.noDir {
		base := rel
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			base = rel[i+1:]
		}
		return wildmatch(ctx, p.text, base, false, fold)
	}
	name := rel
	if p.base != "" {
		if len(rel) < len(p.base)+1 || rel[len(p.base)] != '/' || !eqPath(rel[:len(p.base)], p.base, fold) {
			return false
		}
		name = rel[len(p.base)+1:]
	}
	return wildmatch(ctx, p.text, name, true, fold)
}

func eqPath(a, b string, fold bool) bool {
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// lastMatch gives precedence to the last matching pattern.
func lastMatch(ctx context.Context, list []pattern, rel string, isDir, fold bool) (pattern, bool) {
	for i := len(list) - 1; i >= 0 && ctx.Err() == nil; i-- {
		if list[i].matches(ctx, rel, isDir, fold) {
			return list[i], true
		}
	}
	return pattern{}, false
}
