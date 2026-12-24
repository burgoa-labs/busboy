package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The premise (agentic development leftovers; open worktrees with
// replicated node_modules and similar artifacts on macOS; stale and redundant
// after shipping) is in the README, the changelog, the help header and the
// website.
func TestPremiseIsKept(t *testing.T) {
	ideas := []string{"agentic development", "replicated node_modules and similar", "macOS", "stale and redundant after"}
	root := filepath.Join("..", "..")
	_, help, _ := bb(t, "--help")
	sources := map[string]string{"help": strings.Join(strings.Fields(help), " ")}
	for _, f := range []string{"README.md", "CHANGELOG.md", "site/index.html"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		sources[f] = strings.Join(strings.Fields(string(b)), " ")
	}
	for name, text := range sources {
		for _, idea := range ideas {
			if !strings.Contains(text, idea) {
				t.Errorf("%s lacks %q", name, idea)
			}
		}
	}
}
