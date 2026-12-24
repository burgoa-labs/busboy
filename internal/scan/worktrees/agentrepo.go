package worktrees

import (
	"os"
	"path/filepath"

	"github.com/burgoa-labs/busboy/internal/core"
)

// agentToolDirs are folders that belong to coding agents and their plugin
// marketplaces, relative to the home folder. A git clone inside one of them is
// the tool's own cache (for example ~/.codex/.tmp/plugins, a clone of
// openai/plugins), not a project the user works in.
var agentToolDirs = []string{
	".codex",
	".claude",
	".cursor",
	"Library/Application Support/Cursor",
	"Library/Application Support/Claude",
	"Library/Application Support/Codex",
}

// AgentToolRepo reports whether dir is a git checkout kept inside an agent
// tool's own folder. Such a checkout still gets the full git safety checks
// (uncommitted changes, commits that exist only here, open PRs, stashes);
// it is only no longer kept just for being a main checkout.
func AgentToolRepo(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	home = core.Canonical(home)
	dir = core.Canonical(dir)
	for _, rel := range agentToolDirs {
		root := filepath.Join(home, rel)
		if dir != root && core.Within(dir, root) {
			return true
		}
	}
	return false
}
