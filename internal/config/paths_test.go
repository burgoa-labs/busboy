package config

import (
	"strings"
	"testing"
)

// Every AI rule says whether its paths are documented, has a reason, and
// unconfirmed rules ship disabled. Review rules never claim removable.
func TestPathsAIRulesDisabledUnlessConfirmed(t *testing.T) {
	n := 0
	for _, c := range Default().Categories {
		if !strings.HasPrefix(c.ID, "ai.") {
			continue
		}
		n++
		if c.Confirmed == nil || c.Reason == "" {
			t.Fatalf("%s: needs confirmed and reason", c.ID)
		}
		if !c.IsConfirmed() && c.IsEnabled() {
			t.Fatalf("%s: unconfirmed rules must ship disabled", c.ID)
		}
		for _, p := range c.Match.Paths {
			for _, bad := range []string{"auth", "config.toml", "settings.json", "credentials", ".claude.json"} {
				if strings.Contains(p, bad) {
					t.Fatalf("%s matches a config or credential path: %s", c.ID, p)
				}
			}
		}
	}
	if n < 10 {
		t.Fatalf("only %d AI rules", n)
	}
}

// Transcripts, history and anything with user content are review only.
func TestPathsUserContentIsReview(t *testing.T) {
	for _, c := range Default().Categories {
		for _, w := range []string{"transcripts", "sessions", "file_history", "todos", "openclaw", "worktrees", "workspaces"} {
			if strings.HasPrefix(c.ID, "ai.") && strings.Contains(c.ID, w) && c.Verdict != "review" {
				t.Fatalf("%s must be review, is %s", c.ID, c.Verdict)
			}
		}
	}
}
