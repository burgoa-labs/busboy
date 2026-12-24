// Package redact holds the little bb report, MCP report_issue and the error
// records still need now that they are built from an allowlist of fields
// busboy defines, instead of scrubbing free text:
//
//   - Hasher: a salted, per-install hash that stands in for something a
//     report reader needs to correlate (an item, a repo) but must not read;
//   - Tilde: the home folder shown as ~ in the structured name fields that
//     bb report --include-names adds.
//
// There is no free-text scrubbing here on purpose: free text (paths in
// messages, URLs, branch names, error bodies) is never put in a report.
package redact

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// Hasher hashes with one install's secret salt. The salt never leaves the
// machine, so a hash can't be reversed by guessing names.
type Hasher struct{ salt string }

// NewHasher returns a Hasher for salt.
func NewHasher(salt string) Hasher { return Hasher{salt: salt} }

// Hash is the short stand-in for s: "h-" and 8 hex digits. The same s hashes
// the same way on one install; kind keeps an item id from ever matching a
// repo with the same name.
func (h Hasher) Hash(kind, s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("busboy-report\x00" + h.salt + "\x00" + kind + "\x00" + s))
	return "h-" + hex.EncodeToString(sum[:4])
}

// Tilde shows p with the home folder as ~ (whole path elements only). home's
// /private and symlinked spellings count too.
func Tilde(home, p string) string {
	home = strings.TrimRight(home, "/")
	if home == "" || p == "" {
		return p
	}
	homes := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		homes = append(homes, real)
	}
	if strings.HasPrefix(home, "/private/") {
		homes = append(homes, strings.TrimPrefix(home, "/private"))
	} else if strings.HasPrefix(home, "/var/") || strings.HasPrefix(home, "/tmp/") {
		homes = append(homes, "/private"+home)
	}
	for _, h := range homes {
		if p == h {
			return "~"
		}
		if strings.HasPrefix(p, h+"/") {
			return "~" + p[len(h):]
		}
	}
	return p
}

// ReportPath redacts home and any remaining username components in a
// structured report path. Branch names and labels do not use this function.
func ReportPath(home, username, path string) string {
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if home != "" {
		home = filepath.Clean(home)
		if home == "/" && filepath.IsAbs(path) {
			path = "~" + strings.TrimSuffix(path, "/")
		} else {
			path = Tilde(home, path)
		}
	}
	if username == "" {
		return path
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if part == username {
			parts[i] = "<user>"
		}
	}
	return strings.Join(parts, "/")
}
