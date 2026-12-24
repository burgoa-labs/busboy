package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A null entry in remembered.yaml ("- ", "- null", "- ~") is a
// config error naming the file, never silently dropped.
func TestRememberedNullEntryIsConfigError(t *testing.T) {
	for _, body := range []string{
		"remembered:\n  - path: /tmp/a\n  - \n",
		"remembered:\n  - path: /tmp/a\n  - null\n",
		"remembered:\n  - ~\n  - path: /tmp/a\n",
		"remembered:\n  - path: /tmp/a\n  - just a string\n",
		// Through a merge, an alias or an anchor the decoder hides a null
		// entry, so none of them is accepted.
		"<<: {remembered: [{path: /tmp/a, added: 2026-12-21T00:00:00Z, version: x}, null]}\n",
		"<<: {remembered: [{path: /tmp/a, added: 2026-12-21T00:00:00Z, version: x}]}\n",
		"base: &b\n  - path: /tmp/a\nremembered: *b\n",
		"remembered:\n  - &e {path: /tmp/a}\n",
		"remembered:\n  - <<: {path: /tmp/a}\n    version: x\n",
	} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		if err := os.MkdirAll(filepath.Join(home, ".busboy"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".busboy", "remembered.yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadRemembered()
		if err == nil || !strings.Contains(err.Error(), "remembered.yaml") {
			t.Fatalf("%q: want a config error naming remembered.yaml, got %v", body, err)
		}
	}
	// A list with no entries is fine.
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".busboy"), 0o700)
	os.WriteFile(filepath.Join(home, ".busboy", "remembered.yaml"), []byte("remembered:\n"), 0o600)
	if _, err := LoadRemembered(); err != nil {
		t.Fatalf("empty list: %v", err)
	}
}
