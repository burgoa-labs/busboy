package gitignore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The config keys that change git's ignore decision, its index format or
// whether check-ignore works at all.
const (
	keyExcludesFile   = "core.excludesfile"
	keyIgnoreCase     = "core.ignorecase"
	keyBare           = "core.bare"
	keyWorktree       = "core.worktree"
	keyWorktreeConfig = "extensions.worktreeconfig"
	keyObjectFormat   = "extensions.objectformat"
)

var wantedKeys = map[string]bool{keyExcludesFile: true, keyIgnoreCase: true, keyBare: true, keyWorktree: true,
	keyWorktreeConfig: true, keyObjectFormat: true}

// setting is one key's state after reading config files in git's order.
// unsure means a file that may or may not apply (a conditional include, a
// system file of another git build, an unreadable file) sets it, so its
// value can't be known offline.
type setting struct {
	value  string
	set    bool
	file   string // the file that set it (relative paths resolve against it)
	unsure bool
}

type settings map[string]*setting

func (s settings) get(k string) *setting {
	if s[k] == nil {
		s[k] = &setting{}
	}
	return s[k]
}

// assign records a definite value: it overrides earlier values and doubts.
func (s settings) assign(k, v, file string) {
	st := s.get(k)
	st.value, st.set, st.file, st.unsure = v, true, file, false
}

func (s settings) doubt(k string) { s.get(k).unsure = true }

func (s settings) doubtAll() {
	for k := range wantedKeys {
		s.doubt(k)
	}
}

const maxIncludeDepth = 10

// readConfig applies one config file. A file that doesn't exist is
// nothing; one that can't be read or parsed (git would refuse to run) makes
// every key unsure. sure=false applies it as "may apply" (unsure).
func readConfig(ctx context.Context, s settings, path string, sure bool, depth int) {
	data, err := readSmall(ctx, path, true, maxPatternFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || depth > maxIncludeDepth {
		s.doubtAll()
		return
	}
	entries, ok := parseConfig(ctx, string(data))
	if !ok {
		s.doubtAll()
		return
	}
	applyConfig(ctx, s, path, sure, depth, entries)
}

func applyConfig(ctx context.Context, s settings, path string, sure bool, depth int, entries []configEntry) {
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		switch {
		case e.key == "include.path" && e.hasValue:
			readConfig(ctx, s, includePath(e.value, path), sure, depth+1)
		case strings.HasPrefix(e.key, "includeif.") && strings.HasSuffix(e.key, ".path") && e.hasValue:
			// Whether the condition holds isn't evaluated: what it sets is unsure.
			readConfig(ctx, s, includePath(e.value, path), false, depth+1)
		case wantedKeys[e.key]:
			v := e.value
			if !e.hasValue {
				v = "true" // a bare key is boolean true
			}
			if sure {
				s.assign(e.key, v, path)
			} else {
				s.doubt(e.key)
			}
		}
	}
}

// readRepoConfig checks the repository format from its own config before
// applying those settings in the normal precedence order.
func readRepoConfig(ctx context.Context, s settings, path string) error {
	data, err := readSmall(ctx, path, true, maxPatternFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, ok := parseConfig(ctx, string(data))
	if !ok {
		return errors.New("invalid repository config")
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch e.key {
		case "core.repositoryformatversion":
			if e.value != "0" && e.value != "1" {
				return errors.New("unsupported repository format version")
			}
		case "extensions.refstorage":
			if !strings.EqualFold(e.value, "files") {
				return errors.New("unsupported ref storage")
			}
		case "extensions.noop", "extensions.preciousobjects", "extensions.partialclone",
			"extensions.relativeworktrees", "extensions.sparseindex", keyWorktreeConfig, keyObjectFormat:
		default:
			if strings.HasPrefix(e.key, "extensions.") {
				return errors.New("unknown repository extension")
			}
		}
	}
	applyConfig(ctx, s, path, true, 0, entries)
	return ctx.Err()
}

func includePath(p, from string) string {
	p = expandUser(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(from), p)
	}
	return p
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

type configEntry struct {
	key      string // section[.subsection].name; section and name lowercased
	value    string
	hasValue bool
}

// parseConfig parses git's config syntax: [section], [section "sub"],
// [section.sub], key = value, bare keys, quotes, escapes, comments and
// continued lines. ok=false where git would report a bad config line.
func parseConfig(ctx context.Context, src string) (out []configEntry, ok bool) {
	section := ""
	i := 0
	for i < len(src) {
		if ctx.Err() != nil {
			return nil, false
		}
		// Skip blank space and comments up to a line's content.
		c := src[i]
		switch {
		case c == '\n' || c == ' ' || c == '\t' || c == '\r':
			i++
			continue
		case c == '#' || c == ';':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case c == '[':
			sec, n, good := parseSection(src[i:])
			if !good {
				return nil, false
			}
			section = sec
			i += n
			continue
		case isAlpha(c):
			if section == "" {
				return nil, false
			}
			j := i
			for j < len(src) && (isAlpha(src[j]) || isDigit(src[j]) || src[j] == '-') {
				j++
			}
			name := strings.ToLower(src[i:j])
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			e := configEntry{key: section + "." + name}
			switch {
			case j >= len(src) || src[j] == '\n' || src[j] == '#' || src[j] == ';' || src[j] == '\r':
				// A bare key: true.
			case src[j] == '=':
				v, n, good := parseValue(src[j+1:])
				if !good {
					return nil, false
				}
				e.value, e.hasValue = v, true
				j += 1 + n
			default:
				return nil, false
			}
			out = append(out, e)
			for j < len(src) && src[j] != '\n' {
				j++
			}
			i = j
		default:
			if c == 0xef && strings.HasPrefix(src[i:], "\xef\xbb\xbf") && i == 0 {
				i += 3
				continue
			}
			return nil, false
		}
	}
	return out, true
}

func isAlpha(c byte) bool { return 'a' <= lower(c) && lower(c) <= 'z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// parseSection reads "[name]", `[name "sub"]` or "[name.sub]". n is the
// number of bytes used.
func parseSection(s string) (key string, n int, ok bool) {
	i := 1
	j := i
	for j < len(s) && (isAlpha(s[j]) || isDigit(s[j]) || s[j] == '-' || s[j] == '.') {
		j++
	}
	if j == i || j >= len(s) {
		return "", 0, false
	}
	name := strings.ToLower(s[i:j])
	if s[j] == ']' {
		return name, j + 1, true
	}
	if s[j] != ' ' && s[j] != '\t' {
		return "", 0, false
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	if j >= len(s) || s[j] != '"' || strings.Contains(name, ".") {
		return "", 0, false
	}
	j++
	var sub strings.Builder
	for {
		if j >= len(s) || s[j] == '\n' {
			return "", 0, false
		}
		c := s[j]
		if c == '"' {
			break
		}
		if c == '\\' {
			j++
			if j >= len(s) || s[j] == '\n' {
				return "", 0, false
			}
			c = s[j]
		}
		sub.WriteByte(c)
		j++
	}
	j++
	if j >= len(s) || s[j] != ']' {
		return "", 0, false
	}
	return name + "." + sub.String(), j + 1, true
}

// parseValue reads a value after "=" up to the end of its (possibly
// continued) line. n is the number of bytes used, not counting the newline.
func parseValue(s string) (v string, n int, ok bool) {
	var b strings.Builder
	quoted := false
	pendingSpace := 0 // unquoted spaces kept only if more text follows
	started := false
	i := 0
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\n' {
			if quoted {
				return "", 0, false
			}
			break
		}
		if !quoted && (c == ' ' || c == '\t') {
			if started {
				pendingSpace++
			}
			continue
		}
		if !quoted && (c == '#' || c == ';') {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			break
		}
		if c == '\r' && i+1 < len(s) && s[i+1] == '\n' && !quoted {
			continue
		}
		if pendingSpace > 0 {
			b.WriteString(strings.Repeat(" ", pendingSpace))
			pendingSpace = 0
		}
		started = true
		switch c {
		case '\\':
			i++
			if i >= len(s) {
				return "", 0, false
			}
			switch s[i] {
			case '\n':
				continue // a continued line
			case '\r':
				if i+1 < len(s) && s[i+1] == '\n' {
					i++
					continue
				}
				return "", 0, false
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'b':
				b.WriteByte('\b')
			case '\\', '"':
				b.WriteByte(s[i])
			default:
				return "", 0, false
			}
		case '"':
			quoted = !quoted
		default:
			b.WriteByte(c)
		}
	}
	if quoted {
		return "", 0, false
	}
	return b.String(), i, true
}

// parseBool is git's boolean: ok=false where git would refuse the value
// (or busboy can't tell, like "1k").
func parseBool(v string) (val, ok bool) {
	switch strings.ToLower(v) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off", "":
		return false, true
	}
	s := strings.TrimPrefix(strings.TrimPrefix(v, "-"), "+")
	if s == "" || len(s) > 9 {
		return false, false
	}
	for _, c := range []byte(s) {
		if !isDigit(c) {
			return false, false
		}
	}
	return strings.Trim(s, "0") != "", true
}
