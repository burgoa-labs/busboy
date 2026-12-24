package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
)

// PathsMarkdown renders the rule list as Markdown (bb paths --markdown): every
// category with its paths, tier, enabled state, reason and whether its paths
// are documented upstream.
func PathsMarkdown(c *Config) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# Paths busboy checks\n\n")
	if c.Source == "embedded:default.yaml" || c.Source == "" {
		w("Generated from `internal/config/default.yaml` by `bb paths --default --markdown`.\n\n")
	} else {
		// --markdown names the config it really read.
		w("Generated from `%s` by `bb paths --markdown`.\n\n", c.Source)
	}
	if len(c.WorktreeRoots) > 0 {
		w("Worktree roots (searched for git worktrees): %s.\n\n", codeList(c.WorktreeRoots))
	}
	w("- **Tier**: *safe to clear* items can go to holding with `bb quick`; *review* items move only when you name them with `bb rm`; *just so you know* items are never moved.\n")
	w("- **Enabled**: rules whose paths are not confirmed are off by default. Turn one on in `~/.busboy/config.yaml` with `enabled: true`.\n")
	w("- **Confirmed**: whether every path in the rule is documented upstream, by the tool's vendor (docs, or source code for open source tools) or as a standard folder of the framework the app is built on (Electron, VS Code). *not documented* means at least one path is not.\n")
	w("- Engine checks run on top of every rule: git state, live processes, protection (open dev sessions, recent commits, pinned paths) and dependency-folder rules. A rule can only make busboy more careful, never less.\n\n")

	w("## Summary\n\n")
	w("| Category | Tier | Enabled | Confirmed |\n|---|---|---|---|\n")
	for _, cat := range c.Categories {
		w("| `%s` %s | %s | %s | %s |\n", cat.ID, cat.Label("en"), cat.Tier(), yesNo(cat.IsEnabled(), "yes", "**no**"), confirmedText(cat))
	}
	w("\n## Categories\n")
	for _, cat := range c.Categories {
		m := cat.Match
		w("\n### `%s` · %s\n\n", cat.ID, cat.Label("en"))
		if cat.Reason != "" {
			w("%s\n\n", cat.Reason)
		}
		w("- Tier: %s (`%s`, safety class %s)\n", cat.Tier(), cat.Verdict, cat.SafetyClass)
		w("- Enabled: %s\n", yesNo(cat.IsEnabled(), "yes", "no (off by default; opt in with enabled: true)"))
		w("- Confirmed: %s\n", confirmedText(cat))
		for _, p := range m.Paths {
			w("- Path: `%s`\n", p)
		}
		if len(m.Names) > 0 {
			w("- Names: %s under %s (up to %d levels deep)\n", codeList(m.Names), codeList(m.Roots), m.MaxDepth)
		}
		for _, p := range m.Exclude {
			w("- Except: `%s`\n", p)
		}
		if m.MinAgeDays > 0 {
			w("- Only when untouched for %d days\n", m.MinAgeDays)
		}
		if m.RequireGitignored {
			w("- Only when gitignored\n")
		}
		if len(cat.BlockIfRunning) > 0 {
			w("- Kept while running: %s\n", codeList(cat.BlockIfRunning))
		}
	}

	w("\n## Git worktrees\n\n")
	w("Worktree roots searched (two-way discovery; every worktree gets the full git and GitHub checks):\n\n")
	for _, r := range c.WorktreeRoots {
		w("- `%s`\n", r)
	}

	w("\n## Docker\n\n")
	w("`bb docker` reads Docker only through the docker CLI (`docker info`, `docker system df` and `docker system df -v`). ")
	w("Since 0.7.4 it also stats Docker Desktop's one disk image file (Docker.raw) to show its size on disk against its limit, reading Docker Desktop's settings only to find where that file is; it never lists or walks that folder, and never touches the rest of an external volume that holds Docker's data (only its capacity is read, by `bb storage`), ")
	w("and never runs prune or rm. It prints the prune commands for you to run yourself.\n")

	names, pats := core.SensitiveNames()
	sort.Strings(names)
	w("\n## Never touched\n\n")
	w("Config, auth and credential files are never matched, listed as removable, or printed, whatever a rule says. Matching is on the file or folder name, case-insensitive.\n\n")
	w("- Names: %s\n", codeList(names))
	w("- Patterns: %s\n", codeList(pats))
	return b.String()
}

func yesNo(v bool, y, n string) string {
	if v {
		return y
	}
	return n
}

func confirmedText(c Category) string {
	switch {
	case c.Confirmed == nil:
		return "not recorded"
	case *c.Confirmed:
		return "yes"
	}
	return "not documented"
}

func codeList(xs []string) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = "`" + x + "`"
	}
	return strings.Join(out, ", ")
}
