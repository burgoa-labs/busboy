package core

import (
	"path/filepath"
	"strings"
)

// sensitiveNames are config, auth and credential files. busboy never lists,
// moves or prints them, whatever a category says. Matching is on the base
// name, case-insensitive.
var sensitiveNames = map[string]bool{
	"auth.json": true, "auth.json.lock": true, "credentials": true, "credentials.json": true, ".credentials.json": true,
	"config.toml": true, "config.json": true, "config.yaml": true, "config.yml": true,
	"settings.json": true, "settings.local.json": true, ".claude.json": true, "claude_desktop_config.json": true,
	"mcp.json": true, "hosts.json": true, "apps.json": true, "cookies": true, "cookies-journal": true,
	"login data": true, "local state": true, "installation_id": true, "machineid": true,
	".netrc": true, ".npmrc": true, ".pypirc": true, ".env": true, "id_rsa": true, "id_ed25519": true,
}

// sensitivePatterns catch the rest by shape (filepath.Match on the lower-cased base name).
var sensitivePatterns = []string{
	"*.pem", "*.key", "*.p12", "*.keychain*", "*token*", "*secret*", "*credential*", "*password*",
	"auth.*", ".env.*", "id_rsa*", "id_ed25519*",
}

// SensitiveNames returns the exact names and patterns, for docs.
func SensitiveNames() (names, patterns []string) {
	for n := range sensitiveNames {
		names = append(names, n)
	}
	return names, append([]string(nil), sensitivePatterns...)
}

// Sensitive reports whether p's base name looks like config, auth or credentials.
func Sensitive(p string) bool {
	base := strings.ToLower(filepath.Base(p))
	if sensitiveNames[base] {
		return true
	}
	for _, pat := range sensitivePatterns {
		if ok, _ := filepath.Match(pat, base); ok {
			return true
		}
	}
	return false
}
