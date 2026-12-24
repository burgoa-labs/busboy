package gitignore

import (
	"context"
	"strings"
)

// The glob operators follow gitignore(5) and its fnmatch pathname rules.
// Matching works backward from the end of the text. Each token computes
// which suffixes it can match using the previous token's results.
type globToken struct {
	kind globKind
	char byte
	set  *[256]bool
}

type globKind uint8

const (
	literal globKind = iota
	oneByte
	byteSet
	segmentStar
	treeStar
	directoryStar
)

func wildmatch(ctx context.Context, pattern, name string, pathname, fold bool) bool {
	if !fold && !strings.ContainsAny(pattern, `*?[\`) {
		return pattern == name && ctx.Err() == nil
	}
	tokens, ok := globTokens(ctx, pattern, pathname, fold)
	if !ok {
		return false
	}
	next, current := make([]bool, len(name)+1), make([]bool, len(name)+1)
	next[len(name)] = true
	for n := len(tokens) - 1; n >= 0; n-- {
		if ctx.Err() != nil {
			return false
		}
		token := tokens[n]
		star := token.kind == segmentStar || token.kind == treeStar || token.kind == directoryStar
		current[len(name)] = star && next[len(name)]
		descendant := false
		for i := len(name) - 1; i >= 0; i-- {
			if i&255 == 0 && ctx.Err() != nil {
				return false
			}
			c := name[i]
			eligible := !pathname || c != '/'
			switch token.kind {
			case literal:
				want := token.char
				if fold {
					c, want = lower(c), lower(want)
				}
				current[i] = c == want && next[i+1]
			case oneByte:
				current[i] = eligible && next[i+1]
			case byteSet:
				current[i] = eligible && token.set[c] && next[i+1]
			case segmentStar:
				current[i] = next[i] || (eligible && current[i+1])
			case treeStar:
				current[i] = next[i] || current[i+1]
			case directoryStar:
				descendant = descendant || (c == '/' && next[i+1])
				current[i] = next[i] || descendant
			}
		}
		next, current = current, next
	}
	return next[0] && ctx.Err() == nil
}

func globTokens(ctx context.Context, pattern string, pathname, fold bool) ([]globToken, bool) {
	var tokens []globToken
	for i := 0; i < len(pattern); i++ {
		if len(tokens)&255 == 0 && ctx.Err() != nil {
			return nil, false
		}
		t := globToken{kind: literal, char: pattern[i]}
		switch pattern[i] {
		case '\\':
			i++
			if i == len(pattern) {
				return nil, false
			}
			t.char = pattern[i]
		case '?':
			t.kind = oneByte
		case '*':
			end := i + 1
			for end < len(pattern) && pattern[end] == '*' {
				end++
			}
			t.kind = segmentStar
			if !pathname {
				t.kind = treeStar
			} else if end-i >= 2 && (i == 0 || pattern[i-1] == '/') {
				switch {
				case end == len(pattern), strings.HasPrefix(pattern[end:], `\/`):
					t.kind = treeStar
				case pattern[end] == '/':
					t.kind = directoryStar
					end++
				}
			}
			i = end - 1
		case '[':
			set, width := bracketSet(ctx, pattern[i+1:], fold)
			if width == 0 {
				return nil, false
			}
			t.kind, t.set = byteSet, set
			i += width
		}
		tokens = append(tokens, t)
	}
	return tokens, true
}

// bracketSet builds a byte set for a bracket expression. Keeping the
// complement separate until after case folding preserves negated ranges.
func bracketSet(ctx context.Context, body string, fold bool) (*[256]bool, int) {
	negated := strings.HasPrefix(body, "!") || strings.HasPrefix(body, "^")
	start := 0
	if negated {
		start++
	}
	set := new([256]bool)
	for i := start; i < len(body); {
		if ctx.Err() != nil {
			return nil, 0
		}
		if i > start && body[i] == ']' {
			if fold {
				for c := byte('A'); c <= 'Z'; c++ {
					either := set[c] || set[lower(c)]
					set[c], set[lower(c)] = either, either
				}
			}
			if negated {
				for c := range set {
					set[c] = !set[c]
				}
			}
			return set, i + 1
		}
		if strings.HasPrefix(body[i:], "[:") {
			closing := strings.IndexByte(body[i+2:], ']')
			if closing < 0 {
				return nil, 0
			}
			if closing > 0 && body[i+1+closing] == ':' {
				if !addNamedClass(set, body[i+2:i+1+closing]) {
					return nil, 0
				}
				i += closing + 3
				continue
			}
		}
		first, end, ok := bracketByte(body, i)
		if !ok {
			return nil, 0
		}
		set[first] = true
		if end+1 < len(body) && body[end] == '-' && body[end+1] != ']' {
			last, after, ok := bracketByte(body, end+1)
			if !ok {
				return nil, 0
			}
			for c := int(first); c <= int(last); c++ {
				set[c] = true
			}
			end = after
		}
		i = end
	}
	return nil, 0
}

func bracketByte(body string, i int) (byte, int, bool) {
	if body[i] == '\\' {
		i++
		if i == len(body) {
			return 0, 0, false
		}
	}
	return body[i], i + 1, true
}

func addNamedClass(set *[256]bool, name string) bool {
	for i := range 128 {
		c := byte(i)
		alpha, digit := isAlpha(c), isDigit(c)
		var in bool
		switch name {
		case "alnum":
			in = alpha || digit
		case "alpha":
			in = alpha
		case "blank":
			in = c == ' ' || c == '\t'
		case "cntrl":
			in = c < ' ' || c == 127
		case "digit":
			in = digit
		case "graph":
			in = c > ' ' && c < 127
		case "lower":
			in = 'a' <= c && c <= 'z'
		case "print":
			in = ' ' <= c && c < 127
		case "punct":
			in = c > ' ' && c < 127 && !alpha && !digit
		case "space":
			in = c == ' ' || ('\t' <= c && c <= '\r')
		case "upper":
			in = 'A' <= c && c <= 'Z'
		case "xdigit":
			in = digit || ('a' <= lower(c) && lower(c) <= 'f')
		default:
			return false
		}
		set[c] = set[c] || in
	}
	return true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
