package diskmap

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
)

// Group IDs of the "By type" view.
const (
	GroupCaches       = "caches"
	GroupDependencies = "dependencies"
	GroupBuild        = "build"
	GroupDockerVMs    = "docker_vms"
	GroupAIAgents     = "ai_agents"
	GroupLogsTemp     = "logs_temp"
	GroupDownloads    = "downloads"
	GroupLargeFiles   = "large_files"
	GroupAppData      = "app_data"
	GroupOther        = "other"
)

// LargeFileMin is the size from which a single unclassified file is "large".
const LargeFileMin = 500_000_000

type groupDef struct{ ID, Label string }

var groupDefs = []groupDef{
	{GroupCaches, "Caches"},
	{GroupDependencies, "Dependencies"},
	{GroupBuild, "Build output"},
	{GroupDockerVMs, "Docker and VMs"},
	{GroupAIAgents, "AI agent leftovers"},
	{GroupLogsTemp, "Logs and temp"},
	{GroupDownloads, "Old downloads"},
	{GroupLargeFiles, "Large files"},
	{GroupAppData, "App data"},
	{GroupOther, "Other"},
}

// ByType is the second view: the same bytes grouped by what they are.
type ByType struct {
	TotalSize int64   `json:"total_size"`
	Rule      string  `json:"rule"`
	Groups    []Group `json:"groups"`
}

// Group is one type bucket.
type Group struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	Size      int64            `json:"size"`
	Items     []*TypeItem      `json:"items"`
	MoreItems int              `json:"more_items,omitempty"`
	MoreBytes int64            `json:"more_bytes,omitempty"`
	ByVerdict map[string]int64 `json:"bytes_by_verdict,omitempty"`
}

// TypeItem is one real path inside a group.
type TypeItem struct {
	Path     string       `json:"path"`
	Name     string       `json:"name"`
	Size     int64        `json:"size"`
	Kind     string       `json:"kind"`
	Rule     string       `json:"rule,omitempty"`
	Verdict  string       `json:"verdict,omitempty"`
	HeldBack string       `json:"held_back,omitempty"` // see Node.HeldBack
	Category string       `json:"category,omitempty"`
	Label    string       `json:"label,omitempty"`
	Reasons  []NodeReason `json:"reasons,omitempty"`
}

// DedupRule is written into the JSON so the grouping is self-describing.
const DedupRule = "most specific wins: a byte belongs to the deepest matching path; equal depth goes to config categories over built-in rules, then to the earlier group in this list; a match nested in another match of the same group is part of that item; AI agent leftovers own their whole folder: any match inside an AI agent match belongs to the AI item; large files count only outside all matches; Other is the rest, so groups sum to the total"

type typeRule struct {
	group, name string
	config      bool
	paths       []string // absolute glob patterns
	names       []string // basenames, or parent/child suffixes
	roots       []string // for names; empty = anywhere under the map root
	exclude     []string
	gitignored  bool
	inRepo      bool
	minAgeDays  int
	suffixes    []string // file suffixes
	exact       []string // exact basenames
	children    string   // match direct children of directories ending with this suffix
}

type rawMatch struct {
	path, group, rule, kind string
	size, newest            int64
	depth                   int
	config                  bool
	order                   int
}

type classifier struct {
	rules []typeRule
	home  string
	mu    sync.Mutex
	hits  []rawMatch
	repos map[string]bool
}

func expandPat(p string) string { return filepath.Clean(core.ExpandHome(p)) }

// categoryGroup maps a config category id to a type group ("" = not grouped).
func categoryGroup(id string) string {
	id = strings.ToLower(id)
	prefix := id
	if i := strings.Index(id, "."); i > 0 {
		prefix = id[:i]
	}
	switch {
	case prefix == "caches" || prefix == "cache":
		return GroupCaches
	case strings.Contains(id, "node_modules") || prefix == "deps" || prefix == "dependencies":
		return GroupDependencies
	case strings.Contains(id, "build") || prefix == "dev":
		return GroupBuild
	case prefix == "docker" || prefix == "vms":
		return GroupDockerVMs
	case prefix == "ai" || prefix == "agents":
		return GroupAIAgents
	case prefix == "logs" || prefix == "temp" || prefix == "tmp":
		return GroupLogsTemp
	case prefix == "downloads":
		return GroupDownloads
	case prefix == "app" || prefix == "appdata":
		return GroupAppData
	}
	return ""
}

func builtinRules() []typeRule {
	return []typeRule{
		{group: GroupCaches, name: "builtin:caches", paths: []string{
			"~/Library/Caches", "~/.cache", "~/.npm", "~/.bun/install/cache", "~/Library/pnpm/store", "~/.local/share/pnpm/store",
			"~/.yarn/berry/cache", "~/Library/Caches/Yarn", "~/.gradle/caches", "~/.cargo/registry/cache",
			"~/Library/Application Support/*/Cache", "~/Library/Application Support/*/Caches", "~/Library/Application Support/*/Cache_Data",
			"~/Library/Application Support/*/*/Cache", "~/Library/Application Support/Caches",
			"~/Library/Application Support/*/Code Cache", "~/Library/Application Support/*/GPUCache", "~/Library/Application Support/*/*/Code Cache",
			"~/Library/Application Support/*/*/GPUCache", "~/Library/Application Support/*/*/*/Cache", "~/Library/Application Support/*/*/*/Code Cache",
		}},
		{group: GroupDependencies, name: "builtin:dependencies", paths: []string{"~/go/pkg/mod", "~/.venv", "*/.venv", "*/venv"},
			names: []string{"node_modules", ".venv", "venv", "site-packages"}},
		{group: GroupBuild, name: "builtin:build", names: []string{".next", ".turbo", "node_modules/.cache", "dist", "build", "target", ".parcel-cache"}, inRepo: true, gitignored: true},
		{group: GroupDockerVMs, name: "builtin:docker_vms", paths: []string{
			"~/Library/Containers/com.docker.docker", "~/.docker", "~/Library/Group Containers/group.com.docker",
			"~/Library/Developer/CoreSimulator", "~/.lima", "~/.colima", "~/.orbstack", "~/Parallels", "~/Virtual Machines.localized",
			"~/.android/avd", "~/Library/Application Support/rancher-desktop",
		}, suffixes: []string{".qcow2", ".vmdk", ".vdi"}, exact: []string{"Docker.raw"}},
		{group: GroupAIAgents, name: "builtin:ai_agents", paths: []string{
			"~/.codex", "~/.claude", "~/.cursor", "~/.antigravity", "~/.hermes", "~/.grok", "~/.gemini", "~/.aider*", "~/.continue",
		}, names: []string{"*-worktrees"}},
		{group: GroupLogsTemp, name: "builtin:logs_temp", paths: []string{"~/Library/Logs", "/private/tmp", "/tmp", "/private/var/folders/*/*/T", "~/.Trash"}},
		{group: GroupDownloads, name: "builtin:downloads", children: "~/Downloads", minAgeDays: 90},
		{group: GroupAppData, name: "builtin:app_data", children: "~/Library/Application Support"},
	}
}

func newClassifier(cfg *config.Config) *classifier {
	c := &classifier{}
	c.home, _ = os.UserHomeDir()
	if cfg != nil {
		for _, cat := range cfg.Active() {
			g := categoryGroup(cat.ID)
			if g == "" {
				continue
			}
			r := typeRule{group: g, name: "config:" + cat.ID, config: true, gitignored: cat.Match.RequireGitignored, minAgeDays: cat.Match.MinAgeDays}
			for _, p := range cat.Match.Paths {
				r.paths = append(r.paths, expandPat(p))
			}
			r.names = append(r.names, cat.Match.Names...)
			for _, x := range cat.Match.Roots {
				r.roots = append(r.roots, core.Canonical(expandPat(x)))
			}
			for _, x := range cat.Match.Exclude {
				r.exclude = append(r.exclude, expandPat(x))
			}
			c.rules = append(c.rules, r)
		}
	}
	for _, r := range builtinRules() {
		for i, p := range r.paths {
			r.paths[i] = expandPat(p)
		}
		if r.children != "" {
			r.children = expandPat(r.children)
		}
		c.rules = append(c.rules, r)
	}
	return c
}

func globMatch(pattern, path string) bool {
	if !strings.Contains(pattern, "**") {
		ok, err := filepath.Match(pattern, path)
		return err == nil && ok
	}
	return matchSegs(strings.Split(strings.TrimPrefix(pattern, "/"), "/"), strings.Split(strings.TrimPrefix(path, "/"), "/"))
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := filepath.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

func nameMatches(pat, path string) bool {
	if i := strings.Index(strings.TrimSuffix(pat, "/"), "/"); i > 0 {
		parts := strings.Split(path, "/")
		want := strings.Split(pat, "/")
		if len(parts) < len(want) {
			return false
		}
		tail := parts[len(parts)-len(want):]
		for k := range want {
			if ok, _ := filepath.Match(want[k], tail[k]); !ok {
				return false
			}
		}
		return true
	}
	ok, _ := filepath.Match(pat, filepath.Base(path))
	return ok
}

func (c *classifier) inRepo(dir string) (string, bool) {
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, true
		}
	}
	return "", false
}

func (c *classifier) ignored(repo, path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := core.RealRunner{}.Run(ctx, repo, "git", "check-ignore", "-q", "--", path)
	return err == nil
}

// consider records the best rule matching path whose conditions (age, git) hold.
func (c *classifier) consider(path string, isDir bool, size, newest int64) {
	var best *typeRule
	bestIdx := 0
	for i := range c.rules {
		r := &c.rules[i]
		if !c.matches(r, path, isDir) || !c.conditions(r, path, newest) {
			continue
		}
		if best == nil || (r.config && !best.config) {
			best, bestIdx = r, i
		}
	}
	if best == nil {
		return
	}
	kind := "file"
	if isDir {
		kind = "dir"
	}
	c.mu.Lock()
	c.hits = append(c.hits, rawMatch{path: path, group: best.group, rule: best.name, kind: kind, size: size, newest: newest,
		depth: strings.Count(path, "/"), config: best.config, order: bestIdx})
	c.mu.Unlock()
}

func (c *classifier) conditions(r *typeRule, path string, newest int64) bool {
	// Age only defines "old downloads"; for caches and build output it is a
	// cleanup threshold, not part of what the bytes are.
	if r.group == GroupDownloads && r.minAgeDays > 0 && time.Since(time.Unix(newest, 0)) < time.Duration(r.minAgeDays)*24*time.Hour {
		return false
	}
	if r.inRepo || r.gitignored {
		repo, ok := c.inRepo(filepath.Dir(path))
		if r.inRepo && !ok {
			return false
		}
		if r.gitignored && (!ok || !c.ignored(repo, path)) {
			return false
		}
	}
	return true
}

func (c *classifier) matches(r *typeRule, path string, isDir bool) bool {
	for _, ex := range r.exclude {
		if globMatch(ex, path) {
			return false
		}
	}
	if r.children != "" {
		return filepath.Dir(path) == r.children && path != r.children
	}
	for _, p := range r.paths {
		if globMatch(p, path) {
			return true
		}
	}
	if len(r.names) > 0 {
		if r.group == GroupBuild && strings.Contains(path, "/node_modules/") && !strings.HasSuffix(path, "/node_modules/.cache") {
			return false // dist/build inside installed packages is dependency content
		}
		inRoot := len(r.roots) == 0
		for _, root := range r.roots {
			if strings.HasPrefix(path, root+"/") {
				inRoot = true
			}
		}
		if inRoot {
			for _, n := range r.names {
				if nameMatches(n, path) {
					return true
				}
			}
		}
	}
	for _, x := range r.exact {
		if filepath.Base(path) == x {
			return true
		}
	}
	if !isDir {
		for _, s := range r.suffixes {
			if strings.HasSuffix(strings.ToLower(path), s) {
				return true
			}
		}
	}
	return false
}

func underPath(parent, p string) bool {
	return strings.HasPrefix(p, parent+"/")
}

// resolve applies the dedupe rule and builds the groups.
func (c *classifier) resolve(m *Map, top []*Node, big []rawMatch) *ByType {
	hits := append([]rawMatch{}, c.hits...)
	sort.Slice(hits, func(i, j int) bool { return hits[i].path < hits[j].path })
	// A match inside another match of the same group is part of that item.
	var kept []rawMatch
	for _, h := range hits {
		absorbed := false
		for _, k := range kept {
			if k.group == h.group && underPath(k.path, h.path) {
				absorbed = true
				break
			}
		}
		if !absorbed {
			kept = append(kept, h)
		}
	}
	// AI agent leftovers own their whole folder: anything matched inside an AI match
	// (for example node_modules inside an agent worktree) belongs to the AI item.
	var outer []rawMatch
	for _, h := range kept {
		inside := false
		for _, a := range kept {
			if a.group == GroupAIAgents && h.path != a.path && underPath(a.path, h.path) {
				inside = true
				break
			}
		}
		if !inside {
			outer = append(outer, h)
		}
	}
	kept = outer
	// Most specific wins: the owner of a path is the deepest kept match containing it.
	// Item size = match size minus kept matches of other groups directly inside it.
	items := map[string][]*TypeItem{}
	for i, k := range kept {
		size := k.size
		for j, o := range kept {
			if i == j || !underPath(k.path, o.path) {
				continue
			}
			nestedDeeper := false
			for l, p := range kept {
				if l != i && l != j && underPath(k.path, p.path) && underPath(p.path, o.path) {
					nestedDeeper = true
					break
				}
			}
			if !nestedDeeper {
				size -= o.size
			}
		}
		if size < 0 {
			size = 0
		}
		items[k.group] = append(items[k.group], &TypeItem{Path: k.path, Name: displayPath(k.path, m.Root), Size: size, Kind: k.kind, Rule: k.rule})
	}
	// Large files: only outside every match.
	for _, f := range big {
		inside := false
		for _, k := range kept {
			if k.path == f.path || underPath(k.path, f.path) {
				inside = true
				break
			}
		}
		if !inside {
			items[GroupLargeFiles] = append(items[GroupLargeFiles], &TypeItem{Path: f.path, Name: displayPath(f.path, m.Root), Size: f.size, Kind: "file", Rule: "builtin:large_files"})
		}
	}
	// Other: for each top-level entry of the root, its bytes not claimed above.
	claimed := func(p string) int64 {
		var s int64
		for g, list := range items {
			if g == GroupOther {
				continue
			}
			for _, it := range list {
				if it.Path == p || underPath(p, it.Path) {
					s += it.Size
				}
			}
		}
		return s
	}
	var topClaimed int64
	for _, t := range top {
		cl := claimed(t.Path)
		topClaimed += cl
		if rem := t.Size - cl; rem > 0 {
			items[GroupOther] = append(items[GroupOther], &TypeItem{Path: t.Path, Name: t.Name, Size: rem, Kind: t.Kind})
		}
	}
	bt := &ByType{TotalSize: m.TotalSize, Rule: DedupRule}
	for _, gd := range groupDefs {
		g := Group{ID: gd.ID, Label: gd.Label, Items: items[gd.ID]}
		if g.Items == nil {
			g.Items = []*TypeItem{}
		}
		sort.Slice(g.Items, func(i, j int) bool { return g.Items[i].Size > g.Items[j].Size })
		for _, it := range g.Items {
			g.Size += it.Size
		}
		bt.Groups = append(bt.Groups, g)
	}
	// Anything under the root that is not a top-level child (the root folder's own blocks)
	// lands in Other so the groups add up exactly.
	var sum int64
	for _, g := range bt.Groups {
		sum += g.Size
	}
	if diff := m.TotalSize - sum; diff != 0 {
		for i := range bt.Groups {
			if bt.Groups[i].ID == GroupOther {
				bt.Groups[i].Size += diff
				bt.Groups[i].Items = append(bt.Groups[i].Items, &TypeItem{Path: m.Root, Name: "(folder entries)", Size: diff, Kind: "other"})
			}
		}
	}
	return bt
}

func displayPath(p, root string) string {
	if strings.HasPrefix(p, root+"/") {
		return p[len(root)+1:]
	}
	return p
}

// attachVerdicts copies verdicts from scan items onto type items with the same path.
func (bt *ByType) AttachVerdicts(items []core.Item) {
	byPath := map[string]core.Item{}
	for _, it := range items {
		if it.Kind != "stale_registration" {
			byPath[filepath.Clean(it.Path)] = it
		}
	}
	for gi := range bt.Groups {
		g := &bt.Groups[gi]
		g.ByVerdict = map[string]int64{}
		for _, t := range g.Items {
			if it, ok := byPath[t.Path]; ok {
				t.Category, t.Label = it.Category, it.Label
				t.Verdict, t.HeldBack = NodeVerdict(it)
				if t.HeldBack != "" {
					t.Reasons = append(t.Reasons, heldBackReason(t.HeldBack))
				}
				for _, r := range it.Reasons {
					if r.Severity != core.Info {
						t.Reasons = append(t.Reasons, NodeReason{Code: r.Code, Severity: string(r.Severity), Message: r.Message})
					}
				}
			}
			switch {
			case t.HeldBack != "":
				g.ByVerdict["held_back"] += t.Size
			case t.Verdict != "":
				g.ByVerdict[t.Verdict] += t.Size
			}
		}
	}
}

// trim keeps the biggest items per group so the HTML stays small.
func (bt *ByType) Trim(max int) {
	for gi := range bt.Groups {
		g := &bt.Groups[gi]
		if len(g.Items) > max {
			for _, it := range g.Items[max:] {
				g.MoreBytes += it.Size
			}
			g.MoreItems = len(g.Items) - max
			g.Items = g.Items[:max]
		}
	}
}
