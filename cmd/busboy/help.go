package main

import (
	"fmt"
	"io"
	"regexp"
	"runtime/debug"
	"strings"
)

// version is set at release time with -ldflags "-X main.version=...".
// Without that, "go install …/cmd/busboy@v1.0.0" still reports 1.0.0: the
// module version Go recorded is used when it is a tagged release.
var version = devVersion

const devVersion = "1.0.0-dev"

func init() {
	if bi, ok := debug.ReadBuildInfo(); ok {
		version = moduleVersion(version, bi.Main.Version)
	}
}

// pseudoVersion matches Go's pseudo-versions (v0.0.0-20261216120000-abcdef123456,
// v0.8.1-0.20261216120000-abcdef123456): a commit, not a release.
var pseudoVersion = regexp.MustCompile(`(^|[-.])\d{14}-[0-9a-f]{12}$`)

// moduleVersion is the version to report: cur when ldflags set it (or the
// module version isn't a clean tagged release), else the module version.
func moduleVersion(cur, mod string) string {
	if cur != devVersion || mod == "" || mod == "(devel)" || strings.Contains(mod, "+") || pseudoVersion.MatchString(mod) {
		return cur
	}
	if !strings.HasPrefix(mod, "v") || parseVersion(mod) == nil {
		return cur
	}
	return strings.TrimPrefix(mod, "v")
}

// strictVersion is the only version shape busboy shares (reports, MCP,
// last-error.json, error reports, User-Agent): x.y.z with an optional
// dev/alpha/beta/rc/next pre-release number. No build metadata, commit or
// arbitrary suffix.
var strictVersion = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-(dev|alpha|beta|rc|next)(\.?[0-9]{1,4})?)?$`)

// canonicalVersion is the version every shared field uses: the version
// constant when it is strictly shaped, else "unknown". Never versionString's
// checkout revision or "modified" flag, never an ldflags or module suffix.
func canonicalVersion() string { return sharedVersion(version) }

func sharedVersion(v string) string {
	if strictVersion.MatchString(v) {
		return v
	}
	return "unknown"
}

// goVersionOnly is the Go version as major.minor.patch ("go1.26.0"), or a
// release candidate or beta as Go names it ("go1.26rc1"), whatever suffix a
// development toolchain adds (commit, date). Anything else is unknown.
func goVersionOnly(v string) string {
	m := goVersionRE.FindStringSubmatch(v)
	switch {
	case m == nil:
		return "unknown"
	case m[3] != "":
		return m[1] + m[3]
	case m[2] == "":
		return m[1] + ".0"
	}
	return m[1] + "." + m[2]
}

var goVersionRE = regexp.MustCompile(`^(go[0-9]+\.[0-9]+)(?:\.([0-9]+)|((?:rc|beta)[0-9]+))?(?:[^0-9.a-z]|$)`)

// versionString is what busboy version prints (on this machine only): the
// version and the checkout it was built from.
func versionString() string {
	v := "busboy " + version
	if bi, ok := debug.ReadBuildInfo(); ok {
		rev, dirty := "", false
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if len(rev) >= 7 {
			v += " (" + rev[:7]
			if dirty {
				v += ", modified"
			}
			v += ")"
		}
	}
	return v
}

// helpGroups orders the main help. Every command appears exactly once.
var helpGroups = []struct {
	title string
	cmds  []string
}{
	{"Everyday", []string{"now", "quick", "undo"}},
	{"Dev sessions", []string{"start", "check", "done"}},
	{"Look around", []string{"scan", "review", "map", "tree", "storage", "volumes", "stats", "docker"}},
	{"Clean up", []string{"rm", "clean", "protect", "unprotect", "status", "history", "restore", "empty"}},
	{"Setup", []string{"auto", "hooks", "standby", "access", "paths", "mcp", "report", "telemetry", "help"}},
}

var commands = []string{"now", "scan", "review", "check", "start", "done", "map", "tree", "storage", "volumes", "stats", "docker", "quick", "clean", "rm", "protect", "unprotect", "status", "history", "undo", "restore", "empty", "auto", "hooks", "standby", "access", "paths", "mcp", "help", "report", "telemetry"}

// helpStyle colours help text on a terminal and stays plain when piped or NO_COLOR is set.
type helpStyle struct{ on bool }

func (h helpStyle) b(s string) string   { return h.wrap("\x1b[1m", s) }
func (h helpStyle) dim(s string) string { return h.wrap("\x1b[2m", s) }
func (h helpStyle) cmd(s string) string { return h.wrap("\x1b[36m", s) }
func (h helpStyle) wrap(code, s string) string {
	if !h.on {
		return s
	}
	return code + s + "\x1b[0m"
}

// cmdDoc is one command's help. Every command uses the same layout.
type cmdDoc struct {
	usage    string      // after "busboy "
	short    string      // one line, used in the command list
	long     []string    // a few plain lines
	flags    [][2]string // flag, meaning
	examples []string
}

var cmdHelp = map[string]*cmdDoc{
	"now": {usage: "now [flags]", short: "Where things are now: free disk, safe to clean, holding, next step",
		long:     []string{"A short report, about ten lines. Read-only."},
		flags:    [][2]string{{"--json", "machine-readable output"}, {"--budget duration", "time limit for the scan (default 90s; 0 for no limit)"}, {"--config file", "use a custom rule file"}, {"--roots a,b", "folders to search for worktrees"}},
		examples: []string{"bb now", "bb now --json"}},
	"quick": {usage: "quick [flags]", short: "Clean the safe items: shows the plan, asks y/N, moves them to holding",
		long: []string{"Only safe-to-clear items move. Review items, temp folders and app data are left alone (use bb review and bb rm).", "Undo with bb undo.",
			"Moving to holding frees no space yet: the space is freed when bb empty deletes the batch.",
			"Without a terminal and without --yes it prints the plan and refuses (exit 2). With --json it never asks, even at a terminal: it needs --yes.",
			"With \"auto_empty_expired\": true it reminds you about expired batches (a reminder only; it never deletes)."},
		flags:    [][2]string{{"--yes", "move without asking"}, {"--dry-run", "only show the plan"}, {"--json", "machine-readable plan or result"}, {"--roots a,b", "folders to search for worktrees"}, {"--config file", "use a custom rule file"}},
		examples: []string{"bb quick", "bb quick --dry-run"}},
	"review": {usage: "review [flags]", short: "List items with numbers and ids, to pick what to remove",
		long: []string{"Each line has a number, a stable id, the size, the path and the category or reason.",
			"It prints a review id with the list: numbers go to bb rm with it (bb rm 3 7 --review ID), and only the numbers shown are saved.",
			"Ids work with bb rm while the item is unchanged. A partial scan keeps the last saved list and exits 1.",
			"It also lists old entries in /private/tmp (also /tmp) and your user temp folder, and large app caches, as review items.",
			"Worktrees, project folders and AI-tool work (sessions, transcripts, checkpoints, agent worktrees) are listed first in each section, one per line. A big cache, temp, log or download category (AI-tool caches and logs too) shows its 5 largest items in that section and one \"+ N more\" line with the count and size of the rest and the command that lists them (with the same --config, --roots and --budget).",
			"Items in a \"+ N more\" line get no number and are not saved with the review id; list them with --all, or --category X for one category, to pick them. --all lists every item that passes the other filters: with --tier T, every item in that section only. --json always lists every item."},
		flags:    [][2]string{{"--all", "list every item, one per line (no \"+ N more\" lines); with --tier, every item in that section"}, {"--category X", "only this category, listed in full (e.g. logs.old)"}, {"--tier T", "only removable, review, protected, reinstall, report or keep"}, {"--json", "machine-readable output"}, {"--budget duration", "time limit for the scan (default 90s; 0 for no limit)"}, {"--config file", "use a custom rule file"}, {"--roots a,b", "folders to search for worktrees"}},
		examples: []string{"bb review", "bb review --all", "bb review --tier review --category temp.old", "bb review --json"}},
	"rm": {usage: "rm <number|id|path>... [flags]", short: "Move specific items to holding (never deletes)",
		long: []string{"Takes numbers or ids from bb review, or paths. Shows the plan and asks first.",
			"Numbers need the review id printed with the list: bb rm 3 7 --review ID. A stale or unknown review id is refused.",
			"A path (absolute, ~, ./ or ../) is scanned on the spot with the same rules.",
			"Any path: a file or folder inside your home folder that no rule flags can still be moved when you name it.",
			"The plan says \"PATH (SIZE): busboy didn't flag this; you are choosing it.\" and asks first; it goes to holding, so undo and restore bring it back.",
			"A git repo with uncommitted or unpushed work gets a rescue bundle or patch in ~/.busboy/rescue first. A symlink moves as the link itself;",
			"LINK/. or LINK/ names the folder it points to, as the system reads it.",
			"Always refused, with the reason: anything outside your home folder (unless a rule flags it), the home folder itself and every folder directly in it",
			"(~/node_modules too, even with --reinstall-ok),",
			"~/.busboy, ~/.ssh, ~/.gnupg, ~/.aws, system data under ~/Library (Keychains, Preferences, Mail, Messages, Photos, Mobile Documents and the like,",
			"and each app's own folder in Containers and Group Containers), other volumes, pinned or protected items, open sessions, and items in use.",
			"A folder that holds any of these is refused too (for example ~/Library/Application Support, which holds the privacy database),",
			"as is another spelling of them on a volume that ignores case (~/.SSH is ~/.ssh) and wherever one that is a symlink points. A ~ path names what the same full path names,",
			"with ., .. and a trailing slash followed like the system follows them; a path that can't be followed is refused. A path ending in / or /.",
			"must reach a real folder: on a file, a dangling symlink or nothing it is refused, in rm, clean, protect, unprotect and restore alike. Plans show every path in full.",
			"A bare name that is both a file or folder here and a review item id is refused as ambiguous: write ./NAME for the path or --id NAME for the item.",
			"--remember saves a chosen path in ~/.busboy/remembered.yaml after it moved; later scans list it as a review item that only bb rm moves.",
			"Names are matched literally: report[1].txt never matches report1.txt.",
			"At a terminal it asks: the exact path, or everything with that name next to it. Delete its line in the file to forget it.",
			"Refuses keep and report items, anything on another volume, and items that changed since bb review.",
			"Without --yes it refuses when there is no terminal or with --json (even at a terminal), so scripts and agents must pass --yes on purpose.",
			"Dependency folders (node_modules, .venv, venv, vendor, Pods, .gradle, Rust target) need a reinstall to come back.",
			"They are removed only on purpose, by naming them here. The plan shows the reinstall command.",
			"Without a terminal or with --json, --yes also needs --reinstall-ok for them; otherwise rm refuses with exit code 2.",
			"Protection still applies on top.",
			"Nothing is deleted: items go to ~/.busboy/holding. Only bb empty deletes, and only from holding."},
		flags:    [][2]string{{"--review ID", "the review id the numbers come from (printed by bb review)"}, {"--yes", "move without asking"}, {"--dry-run", "only show what would move"}, {"--reinstall-ok", "state that you mean to remove a dependency folder (needed with --yes outside a terminal or with --json)"}, {"--json", "machine-readable output"}, {"--budget duration", "time limit for the scan (default 90s; 0 for no limit)"}, {"--config file", "use a custom rule file"}, {"--roots a,b", "folders to search for worktrees"}, {"--override-protection", "allow explicitly named protected items after typing each path at a terminal"}, {"--remember", "after moving a path busboy didn't flag, list it in later scans (saved in ~/.busboy/remembered.yaml); paths only"}, {"--id ID", "a review item id, never read as a path (repeatable); use it when a file here has the same name"}},
		examples: []string{"bb rm 3 7 --review 7f3a2c", "bb rm 3a9f01c2 --dry-run --json", "bb rm ~/code/app/.next --yes", "bb rm ~/notes/old-export --dry-run", "bb rm ~/notes/old-export --yes --remember"}},
	"undo": {usage: "undo [batch] [flags]", short: "Put back the last batch that was moved to holding",
		long:     []string{"Same as bb restore with no argument. Never overwrites: if something is already at the old path, the item stays in holding.", "With a batch id (or --batch ID) it puts back only that batch, and fails if it is no longer in holding. Batch ids look like 20260105T100000Z; bb status lists them."},
		flags:    [][2]string{{"--batch ID", "put back only this batch, and fail if it is no longer in holding"}, {"--json", "machine-readable output"}},
		examples: []string{"bb undo", "bb undo --json"}},
	"check": {usage: "check [flags]", short: "See what the dev session added, and warn if space runs low",
		long:     []string{"Compares now with the snapshot from bb start. Read-only."},
		flags:    [][2]string{{"--project path", "which open session (default: this project)"}, {"--quiet", "say nothing unless free space is low (for the hourly check)"}, {"--json", "machine-readable output"}},
		examples: []string{"bb check"}},
	"start": {usage: "start [label] [flags]", short: "Start a dev session: snapshot the disk and protect this project",
		long:     []string{"The project is the git root of the current folder, or --project. One open session per project.", "While it is open, everything under the project is protected."},
		flags:    [][2]string{{"--project path", "project folder"}, {"--json", "machine-readable output"}},
		examples: []string{"bb start", "bb start \"adding payments\""}},
	"done": {usage: "done [flags]", short: "End the dev session: what it left behind and what's safe to clear",
		long:     []string{"Lists new or grown items with their bb rm ids. Never moves anything, and closes the session."},
		flags:    [][2]string{{"--project path", "which open session"}, {"--keep-open", "don't close the session"}, {"--json", "machine-readable output"}},
		examples: []string{"bb done"}},
	"protect": {usage: "protect [path...] [--list]", short: "Protect paths so nothing removes them by accident",
		long: []string{"Protected items stay out of cleanup plans. See bb help rm or bb help clean for the interactive override.",
			"Projects with an open session, or with commits or file changes in the last 14 days, are protected automatically.",
			"Change the window with \"protect_days\" in ~/.busboy/settings.json (-1 turns it off).",
			"Separately, a worktree created or changed in the last 7 days is always Keep. Change that with \"worktree_recent_days\"",
			"(1 or more; only the string \"off\" turns it off; 0, negative or unreadable values fall back to 1 day or the default).",
			"bb unprotect <path> removes a manual protection.",
			"A path is followed like the system follows it (.. after symlinks); one that can't be followed is refused and nothing changes.",
			"Automatic cleanup never moves a pinned path; an explicit bb rm may, only with --override-protection at a terminal.",
			"protect --list --json prints its own shape: schema busboy.protect.v1, ok, pinned (path, added), open_sessions,",
			"protect_days and worktree_recent_days; empty lists are [] and an unreadable pin or session file is an error (exit 1)."},
		flags:    [][2]string{{"--list", "show pinned paths and open sessions"}, {"--json", "machine-readable output"}},
		examples: []string{"bb protect ~/code/app", "bb protect --list"}},
	"unprotect": {usage: "unprotect <path>... [flags]", short: "Remove manual protection from paths",
		long:     []string{"Removes pins set with bb protect. Automatic project protections still apply.", "Every path is checked first: if any of them is not pinned, or can't be followed (a missing folder before ..), nothing changes and it exits 1."},
		flags:    [][2]string{{"--json", "machine-readable output"}},
		examples: []string{"bb unprotect ~/code/app", "bb unprotect ~/code/app --json"}},
	"scan": {usage: "scan [flags]", short: "Find what's safe to clear",
		long: []string{
			"Finds old agent worktrees, caches, build output and old downloads, and labels each one:",
			"  safe to clear     proven rebuildable, or its work is already on GitHub",
			"  held back         removable items protected from cleanup",
			"  review            probably fine; check first",
			"  just so you know  shown for awareness; never cleaned",
			"  keep              holds work that exists nowhere else",
		},
		flags: [][2]string{{"--all", "also list empty (0 B) items"}, {"--json", "machine-readable output"}, {"--fetch", "run git fetch first; this writes git remote-tracking refs in each repo"},
			{"--roots a,b", "folders to search for worktrees"}, {"--config file", "your own rules (see examples/default.yaml)"}, {"--budget duration", "time limit for the scan (default 90s; 0 for no limit)"}, {"--lang en|es", "language for scan labels and messages"}},
		examples: []string{"busboy scan", "busboy scan --json | jq ."}},
	"map": {usage: "map [folder] [flags]", short: "Explore the treemap, open it in the browser or share it",
		long: []string{"In a terminal: the treemap (arrows move, Enter or click opens, Esc back) with o open in browser,",
			"s share (PNG, HTML for a friend, copy for an agent), r reveal in Finder, d move to holding, q quit. Shares go to ~/.busboy/share.",
			"o and --open serve a live page on 127.0.0.1 while busboy runs: tick green or amber blocks and Move to holding",
			"(you type remove N items; same rules and undo as busboy rm). Saved pages and shares are read-only.",
			"Piped: prints the text treemap and the page path, opens nothing."},
		flags: [][2]string{{"--open", "open the live page in the browser now; Enter or Ctrl+C stops it"}, {"--png file", "save a PNG of the treemap, no UI"},
			{"--html file", "save an offline page to share, no UI (home shown as ~)"}, {"--no-redact", "keep full paths and usernames in shares"},
			{"--out file", "write the page here and print its path"}, {"--no-scan", "faster, without safe-to-clear labels"}, {"--depth N", "folder levels to keep (default 6)"}, {"--no-open", "write the local HTML page without opening the interactive screen"}, {"--json", "print the map as JSON"}, {"--budget duration", "time limit for the folder walk and scan (default 90s; 0 for no limit)"}, {"--lang en|es", "language for scan labels and messages"}, {"--config file", "use a custom rule file"}, {"--roots a,b", "folders to search for worktrees"}, {"--frame WxH", "print one terminal frame and exit"}, {"--keys keys", `with --frame, apply keys first (\r for Enter, \e for Esc)`}},
		examples: []string{"busboy map", "busboy map ~/code --open", "busboy map --png ~/Desktop/disk.png"}},
	"tree": {usage: "tree [folder] [flags]", short: "Map where your space went, in the terminal",
		long: []string{"Keys: arrows/hjkl move, Enter opens, Esc goes back, Tab or 1 2 3 switch views, q quits.",
			"Prints a ranked list instead when the output isn't a terminal. No --json: busboy map --json prints the same tree as JSON.",
			"tree uses the built-in rules; map --json loads your config (~/.busboy/config.yaml or --config)."},
		flags:    [][2]string{{"--budget duration", "time limit for the folder walk and scan (default 90s; 0 for no limit)"}, {"--rows N", "treemap height in lines, in the interactive view and with --frame"}, {"--frame WxH", "print one terminal frame and exit"}, {"--keys keys", `with --frame, apply keys first (\r for Enter, \e for Esc)`}},
		examples: []string{"busboy tree", "busboy tree ~/code"}},
	"stats": {usage: "stats [flags]", short: "Lifetime savings: space freed, in holding, time and cost estimates",
		long: []string{"Built from holding manifests and the append-only event log in ~/.busboy/clean.log. Read-only.",
			"Freed for good (emptied) and in holding are kept separate. Time saved and storage cost are estimates.",
			"Storage cost stays unset until you set a price: bb stats --price-per-gb 0.02, or stats_price_per_gb in ~/.busboy/settings.json.",
			"Time per item defaults to 2 minutes; change stats_minutes_per_item in settings.json.",
			"Temp items are listed apart as \"may be cleared by macOS\". Sizes are what busboy removed; df can differ because of",
			"snapshots, clones, purgeable space and other activity. --png and --html never replace a file without --force, and never write through a symlink."},
		flags:    [][2]string{{"--json", "machine-readable output"}, {"--open", "open the HTML Stats view in the browser"}, {"--html file", "save the HTML Stats view"}, {"--png file", "save a PNG of the stats"}, {"--force", "replace an existing --png or --html file (never a symlink)"}, {"--price-per-gb X", "set your storage price per GB"}},
		examples: []string{"bb stats", "bb stats --json", "bb stats --open"}},
	"storage": {usage: "storage [flags]", short: "Show used and free space on every disk",
		long:     []string{"Other disks only get their size read. ≈ marks busboy's own count of the files."},
		flags:    [][2]string{{"--quick", "skip the safety scan and the home treemap (faster); category folders may still be measured. Works with --by-type"}, {"--by-type", "chart caches, dependencies, Docker… with the biggest items"}, {"--json", "machine-readable output"}, {"--lang en|es", "language for scan labels and messages"}, {"--config file", "use a custom rule file"}},
		examples: []string{"busboy storage", "busboy storage --by-type"}},
	"clean": {usage: "clean [path...] [flags]", short: "Move safe-to-clear items to holding (plan first)",
		long: []string{"Prints the plan by default; in a terminal it then asks you to type \"remove N items\" before moving anything.",
			"Without a terminal, or with --json (even at a terminal), it never asks: without --yes it prints the plan and refuses (exit 2).",
			"A worktree or repo with unpushed commits or uncommitted changes gets a rescue bundle or patch in ~/.busboy/rescue first.",
			"Each item is re-checked right before it moves; anything that changed is skipped.",
			"Items go to ~/.busboy/holding on the same disk: instant, undoable, and no space freed until empty."},
		flags:    [][2]string{{"--yes", "move without asking"}, {"--dry-run", "only print the plan, never ask"}, {"--include-review", "also move review items"}, {"--json", "machine-readable plan or result"}, {"--budget duration", "time limit for the scan (default 90s; 0 for no limit)"}, {"--config file", "use a custom rule file"}, {"--roots a,b", "folders to search for worktrees"}, {"--override-protection", "allow explicitly named protected items after typing each path at a terminal"}, {"--lang en|es", "language for scan labels and messages"}},
		examples: []string{"busboy clean", "busboy clean --yes"}},
	"access": {usage: "access [--check] [--json]", short: "Let busboy read Mail and Messages: Full Disk Access for your terminal",
		long: []string{"macOS hides Mail, Messages, Safari and a few other folders unless the terminal app running busboy has Full Disk Access.",
			"bb access explains this and opens System Settings > Privacy & Security > Full Disk Access.",
			"Full Disk Access applies to everything run in that terminal app, not just busboy.",
			"bb access --check reports granted or not by trying to read those folders. It opens nothing and never reads the TCC database."},
		flags:    [][2]string{{"--check", "report granted or not, without opening anything"}, {"--json", "machine-readable output"}},
		examples: []string{"bb access", "bb access --check --json"}},
	"status": {usage: "status [flags]", short: "List what's in holding, and what has expired",
		long: []string{"Batches expire after holding_days (default 14) in ~/.busboy/settings.json. Expired batches stay until you run bb empty --expired.",
			"Nothing is ever deleted automatically: only bb empty deletes. With \"auto_empty_expired\": true, bb quick and bb done remind you about expired batches (a reminder only).",
			"A batch whose manifest can't be read is listed as unreadable, and status exits 1."},
		flags: [][2]string{{"--json", "machine-readable output"}}, examples: []string{"bb status", "bb status --json"}},
	"history": {usage: "history [flags]", short: "What busboy moved, restored and deleted, newest first",
		long:     []string{"Read from the append-only log ~/.busboy/clean.log. Read-only."},
		flags:    [][2]string{{"--limit N", "how many events (default 30, 0 = all)"}, {"--all", "also show skips, warnings and crash-recovery notes"}, {"--json", "machine-readable output"}},
		examples: []string{"bb history", "bb history --all --limit 0 --json"}},
	"docker": {usage: "docker [flags]", short: "What Docker uses and could reclaim (read-only)",
		long: []string{"Asks the docker CLI (docker info, docker system df, compose labels). Never prunes.",
			"Shows the status (not installed, daemon not running, not responding, running), the disk image size vs limit,",
			"and usage by compose project. Every docker call has a hard timeout that kills its process group.",
			"Reclaimable uses Docker's own prune estimates. Compose Unused sums full object sizes, including shared image layers.",
			"Exit 0 for a complete report, also when Docker is not installed or not running (the state says which).",
			"Exit 1 when talking to Docker failed or timed out, docker system df failed, or Compose details are missing:",
			"the report is still printed, marked incomplete."},
		flags:    [][2]string{{"--all", "list every image, container and volume"}, {"--timeout 15s", "how long to wait for each Docker call (per call, not in total)"}, {"--json", "machine-readable output"}},
		examples: []string{"bb docker", "bb docker --json"}},
	"auto": {usage: "auto [status|on|off|run] [flags]", short: "Opt-in daily check: notify when there's a lot to clear (off by default)",
		long: []string{"on writes ~/Library/LaunchAgents/sh.busboy.auto.plist and loads it: a check every day at auto_time (default 10:00).",
			"A run notifies when safe to clear is over auto_notify_safe_gb (1 GB) or free space is under auto_low_free_pct (10%) or",
			"auto_low_free_gb (20 GB), and writes ~/.busboy/auto/last.json. With auto_quick: true in ~/.busboy/settings.json it also",
			"moves safe-to-clear items to holding (undo with bb undo); never review items, dependency folders, or emptying holding."},
		flags:    [][2]string{{"--time HH:MM", "with on: the daily time (saved as auto_time)"}, {"--dry-run", "with on/off: print the plist and launchctl step, change nothing; with run: check only"}, {"--json", "with status/run: machine-readable output"}},
		examples: []string{"bb auto on --time 09:30", "bb auto on --dry-run", "bb auto status", "bb auto run", "bb auto off"}},
	"hooks": {usage: "hooks install [--apply]", short: "Track Claude Code sessions: start on SessionStart, done on SessionEnd",
		long: []string{"Prints the Claude Code hooks for ~/.claude/settings.json; --apply merges them into that file.",
			"SessionStart runs bb start --json and SessionEnd runs bb done --json for that session. Nothing runs on Stop (after each reply).",
			"Overlapping Claude sessions in one project are tracked separately; the project stays protected until every one is closed.",
			"--apply keeps your other settings, writes a backup first, and refuses a settings file that is not a JSON object.",
			"The hook runs this busboy by its absolute path. No --json."},
		flags:    [][2]string{{"--apply", "write the hooks into ~/.claude/settings.json instead of printing them"}},
		examples: []string{"bb hooks install", "bb hooks install --apply"}},
	"standby": {usage: "standby install [--apply]", short: "Hourly low-space warning (never scans, moves or deletes)",
		long: []string{"Prints a launchd job that runs bb check --quiet every hour and warns when free space is low, whatever the cause;",
			"--apply writes it to ~/Library/LaunchAgents/com.busboy.check.plist and never replaces an existing file.",
			"How it differs from bb auto on: standby only warns about low space; it never scans for leftovers, never moves and never deletes.",
			"auto on is a daily scan for agent leftovers that notifies about them, and moves safe items only with auto_quick on.",
			"Both can be installed together. No --json."},
		flags:    [][2]string{{"--apply", "write the plist instead of printing it"}},
		examples: []string{"bb standby install", "bb standby install --apply"}},
	"version": {usage: "version", short: "Print the version",
		long:     []string{"Same as bb --version. A newer release is mentioned at most once a day, as one line on stderr (see bb help tips)."},
		examples: []string{"bb version"}},
	"volumes": {usage: "volumes [--json] | volumes (allow|deny) <path>", short: "Other volumes: capacity only unless you allow them (report only)",
		long: []string{"Lists every mounted volume with its capacity and whether busboy may walk it. Allowed volumes (settings key volumes)",
			"are walked by map, scan and storage as report only. Cleaning other volumes is coming later; busboy refuses it.",
			"The list covers the mounts macOS reports under /Volumes, excluding hidden helper mounts."},
		flags:    [][2]string{{"--json", "machine-readable output"}},
		examples: []string{"bb volumes", "bb volumes allow '/Volumes/External'", "bb volumes deny '/Volumes/External'"}},
	"paths": {usage: "paths [flags]", short: "Every path busboy checks, with tier and on/off state",
		long: []string{"Lists the rules busboy uses, each with its paths, tier and on/off state: ~/.busboy/config.yaml if you have one, otherwise the built-in rules.",
			"--default lists the built-in rules even when you have a config file. Rules that ship off can be turned on in ~/.busboy/config.yaml."},
		flags:    [][2]string{{"--json", "machine-readable output"}, {"--markdown", "print the list as a Markdown table"}, {"--default", "list the built-in rules, not your config file"}, {"--config file", "list the rules in this file"}},
		examples: []string{"bb paths", "bb paths --default", "bb paths --json"}},
	"restore": {usage: "restore [batch|path]", short: "Put cleaned items back",
		long: []string{"With no argument it restores the newest batch. It never overwrites anything.",
			"It takes one batch id or one path. Quote a path with spaces: busboy restore \"~/code/my app/node_modules\".",
			"It never asks: an item whose old path is taken stays in holding and is reported (exit 1).",
			"A path is followed like the system follows it; one that can't be followed, or that matches more than one held item, restores nothing (exit 1)."},
		flags:    [][2]string{{"--json", "machine-readable output"}},
		examples: []string{"busboy restore", "busboy restore ~/code/app-worktrees/feat-x", "busboy restore \"~/code/my app/node_modules\""}},
	"empty": {usage: "empty [batch...] [flags]", short: "Permanently delete holding to free the space",
		long: []string{"The only command that deletes, and only inside ~/.busboy/holding. Asks first.",
			"Batches named must all be in holding (see bb status); otherwise nothing is deleted. Naming a batch an interrupted empty left half deleted finishes it.",
			"--expired deletes only batches past holding_days; a held worktree that changed while held is kept.",
			"It lists every batch and held item it will delete, including interrupted deletes, then asks y/N.",
			"Without a terminal and without --yes it prints the list and refuses (exit 2). With --json it never asks, even at a terminal: it needs --yes.",
			"Sizes are what busboy deleted for good, as disk space used. df can differ because of snapshots, clones, purgeable space and other activity."},
		flags:    [][2]string{{"--expired", "only expired batches (holding_days, default 14)"}, {"--older 7d", "only batches older than this (7d, 12h, 2w)"}, {"--yes", "don't ask"}, {"--dry-run", "only print the list; never ask or delete"}, {"--json", "machine-readable output"}},
		examples: []string{"busboy empty --expired", "busboy empty --older 7d"}},
	"mcp": {usage: "mcp", short: "Run the MCP server for AI agents (read-only)",
		long: []string{"Gives Claude Code, Codex, Cursor and Claude Desktop the scan, storage, map and",
			"clean_plan tools, with text and image charts. It never moves or deletes anything.",
			"",
			"Setup:",
			"  Claude Code     claude mcp add --scope user busboy -- busboy mcp",
			"  Codex           ~/.codex/config.toml:  [mcp_servers.busboy]  command = \"busboy\"  args = [\"mcp\"]",
			"  Cursor          ~/.cursor/mcp.json:  {\"mcpServers\": {\"busboy\": {\"command\": \"busboy\", \"args\": [\"mcp\"]}}}",
			"  Claude Desktop  same block in ~/Library/Application Support/Claude/claude_desktop_config.json,",
			"                  with the full path, e.g. \"/Users/you/go/bin/busboy\""}},
	"report": {usage: "report [flags]", short: "Draft a redacted problem report and, if you say so, a prefilled GitHub issue",
		long: []string{"Shows busboy's version, OS, chip, Go version, settings and the last error busboy recorded (~/.busboy/last-error.json):",
			"the command and busboy's own flag names, an error kind, the exit code, and for a crash its function names.",
			"Only fields busboy defines: never paths, URLs, folder, repo or branch names, argument values or error text.",
			"--scan adds the items bb scan would list, with reason codes, sizes and counts, items and repos as salted hashes.",
			"Stale registration IDs are salted hashes of the owner repository path plus the registered worktree path.",
			"It runs offline from the filesystem alone (no git, no GitHub), so every verdict in it is \"unknown\":",
			"Run bb scan for real verdicts.",
			"Categories that require gitignored paths omit candidates whose ignore status is unknown offline.",
			"The warning code report_scan_gitignore_unknown indicates that candidates were omitted.",
			"--include-names adds each item's path, branch, repo and label, and never error text or evidence.",
			"Prints the whole report, then asks before opening a prefilled issue in the browser. Nothing is sent by busboy;",
			"you read it and submit it. A report too long for a link is cut, and the full one is saved in ~/.busboy/reports to attach.",
			"Without a terminal it prints the report and the link and opens nothing."},
		flags: [][2]string{{"--print", "just print the report: no question, no browser"}, {"--yes", "open the prefilled issue without asking (terminal only)"},
			{"--scan", "include a scan summary (codes, sizes, counts, hashes; verdicts are always \"unknown\")"}, {"--include-names", "add each scan item's path, branch, repo and label"}, {"--json", "machine-readable output; opens nothing"}},
		examples: []string{"bb report", "bb report --print", "bb report --scan --json"}},
	"telemetry": {usage: "telemetry [on|off|status] [--json]", short: "Anonymous error reports: off unless you turn them on",
		long: []string{"On an error, a report holds only the busboy version, OS and chip, the command name (no arguments),",
			"an error kind, the exit code and a random install id. Never paths, names, flags, sizes, stack frames or error text.",
			"Off by default, and busboy never asks on its own: only bb telemetry on turns them on. Stored as error_reports in ~/.busboy/settings.json.",
			"DO_NOT_TRACK=1, BUSBOY_NO_TELEMETRY=1 or CI turns reports off whatever the setting. Builds without a report endpoint never send.",
			"The last error is always kept on this computer only (~/.busboy/last-error.json) for bb report."},
		flags:    [][2]string{{"--json", "machine-readable status"}},
		examples: []string{"bb telemetry", "bb telemetry off", "bb telemetry on"}},
	"help": {usage: "help [command|tips]", short: "Show help for a command, or 'busboy help tips'",
		examples: []string{"busboy help clean", "busboy help tips"}},
}

func printHelp(w io.Writer) {
	h := helpStyle{fancy(w)}
	p := func(s string) { fmt.Fprintln(w, s) }
	n := prog()
	p(h.b("busboy") + " finds the disk space AI coding agents leave behind on your Mac, and clears it with undo.")
	p("It cleans up after agentic development: open worktrees with replicated node_modules and similar")
	p("artifacts take up space on macOS, and a lot of that data is stale and redundant after you've shipped.")
	p("")
	p(h.b("Usage:") + " " + n + " <command> [flags]" + aliasNote(n))
	p("")
	for _, g := range helpGroups {
		p(h.b(g.title + ":"))
		for _, c := range g.cmds {
			p("  " + h.cmd(fmt.Sprintf("%-9s", c)) + " " + cmdHelp[c].short)
		}
		p("")
	}
	p(h.b("Flags:"))
	for _, f := range [][2]string{{"--json", "Machine-readable output (now, quick, undo, start, check, done, scan, review, map, storage, stats, rm, clean, protect, unprotect, status, restore, empty, access, docker, history, paths, auto, volumes, report, telemetry)"}, {"--no-ui", "Bare " + n + " prints this help instead of opening the app (or set BUSBOY_NO_UI=1)"}, {"--version", "Print the version"}, {"-h, --help", "Show help"}} {
		p("  " + h.cmd(fmt.Sprintf("%-11s", f[0])) + " " + f[1])
	}
	p("")
	p("Tip: run " + h.cmd(n) + " with no arguments in a terminal to open the full-screen app (/ lists commands).")
	p("Run " + h.cmd("'"+n+" help <command>'") + " for details.")
}

// aliasNote mentions the bb short name when called as busboy.
func aliasNote(n string) string {
	if n == "bb" {
		return "   (bb is short for busboy)"
	}
	return "   (bb works too: bb is short for busboy)"
}

func printTips(w io.Writer) {
	n := prog()
	h := helpStyle{fancy(w)}
	fmt.Fprintln(w, h.b("Tips:"))
	for _, t := range [][3]string{
		{"Before a session", "busboy storage", "check there's room for new worktrees and installs"},
		{"During a session", "busboy tree", "keep it open in a side terminal while agents work"},
		{"After a session", "busboy clean", "once your PRs merge: check the plan, then --yes"},
		{"Two weeks later", "busboy empty --expired", "free holding older than holding_days (14) once nothing is missed"},
		{"Docker", "busboy docker", "what Docker could reclaim, with the prune commands to run yourself"},
		{"Quick check", "busboy now", "free disk, safe to clean, holding, and what to do next"},
		{"Quick clean", "busboy quick", "plan of the safe items, y/N, moved to holding"},
		{"Oops", "busboy undo", "put the last batch back"},
		{"Dependencies", "busboy rm <path>", "node_modules and friends go only when you name them; the plan shows the reinstall command"},
		{"Anything else", "busboy rm ~/some/path", "a file or folder in your home that busboy didn't flag: named on purpose, confirmed, undoable"},
		{"Locked folders", "busboy access", "Mail and Messages show a lock until your terminal has Full Disk Access"},
		{"Something wrong?", "busboy report", "a problem report (no paths, names or error text); asks before opening an issue"},
	} {
		fmt.Fprintf(w, "  %-17s %s  %s\n", t[0], h.cmd(fmt.Sprintf("%-24s", strings.Replace(t[1], "busboy", n, 1))), h.dim(t[2]))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, h.b("Updates:"))
	fmt.Fprintln(w, "  "+h.dim("Once a day, in a terminal, busboy asks GitHub for the latest release and prints one line on stderr when"))
	fmt.Fprintln(w, "  "+h.dim("there is a newer one. Never with --json or in mcp, and it never updates itself. Off: \"update_check\": false"))
	fmt.Fprintln(w, "  "+h.dim("in ~/.busboy/settings.json, BUSBOY_NO_UPDATE_CHECK=1, DO_NOT_TRACK=1, or CI=true."))
	fmt.Fprintln(w)
	fmt.Fprintln(w, h.b("Dev sessions:"))
	for _, t := range [][2]string{{n + " start \"label\"", "snapshot now and protect this project"}, {n + " check", "what grew since start, and low-space warning"}, {n + " done", "what the session left behind, with rm ids; moves nothing"}} {
		fmt.Fprintf(w, "  %s  %s\n", h.cmd(fmt.Sprintf("%-28s", t[0])), h.dim(t[1]))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, h.b("Snippet for AGENTS.md / CLAUDE.md:"))
	for _, l := range agentSnippet {
		fmt.Fprintln(w, "  "+l)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, h.b("Using busboy from an agent:"))
	for _, t := range [][2]string{
		{"bb now --json", "where things are now"},
		{"bb review --json", "numbered list with stable ids, tier, size, path, reason"},
		{"bb rm 3 7 --review ID --dry-run --json", "check exactly what would move (ID from bb review)"},
		{"bb rm 3 7 --review ID --yes --json", "move those items to holding, only after the user agrees to that list"},
		{"bb undo --json", "put the last batch back"},
		{"bb status --json", "what's in holding, and what has expired"},
		{"bb docker --json", "Docker disk use and reclaimable space (read-only)"},
		{"bb history --json", "what was moved, restored and deleted"},
	} {
		fmt.Fprintf(w, "  %s  %s\n", h.cmd(fmt.Sprintf("%-28s", strings.Replace(t[0], "bb", n, 1))), h.dim(t[1]))
	}
	for _, l := range []string{
		"Without a terminal, rm moves nothing unless --yes is given. Exit codes are non-zero on any error or refusal.",
		"If an item changed since review, rm refuses it; run review again and show the user the new list.",
		"Agents never delete for good: only the user runs bb empty, the one command that frees the space.",
		"The MCP server (bb mcp) stays read-only; agents act through the CLI.",
		"Dependency folders are never in quick, clean or done. Only bb rm <path> --yes --reinstall-ok removes one, and only when the user asked.",
	} {
		fmt.Fprintln(w, "  "+h.dim(l))
	}
}

func printCmdHelp(w io.Writer, name string) bool {
	if name == "tips" {
		printTips(w)
		return true
	}
	d, ok := cmdHelp[name]
	if !ok {
		return false
	}
	h := helpStyle{fancy(w)}
	p := func(s string) { fmt.Fprintln(w, s) }
	p(d.short + ".")
	p("")
	p(h.b("Usage:") + " " + prog() + " " + d.usage)
	if len(d.long) > 0 {
		p("")
		for _, l := range d.long {
			p(l)
		}
	}
	if len(d.flags) > 0 {
		p("")
		p(h.b("Flags:"))
		for _, f := range d.flags {
			p("  " + h.cmd(fmt.Sprintf("%-17s", f[0])) + " " + f[1])
		}
	}
	if len(d.examples) > 0 {
		p("")
		p(h.b("Examples:"))
		for _, e := range d.examples {
			p("  " + h.cmd(strings.Replace(e, "busboy", prog(), 1)))
		}
	}
	return true
}

// suggest returns the closest known command, or "".
func suggest(name string) string {
	best, bd := "", 99
	for _, c := range commands {
		if d := editDistance(strings.ToLower(name), c); d < bd {
			best, bd = c, d
		}
		if strings.HasPrefix(c, strings.ToLower(name)) && len(name) >= 2 {
			return c
		}
	}
	if bd <= 2 || (bd <= 3 && len(name) >= 6) {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev[j-1]) // transposition (approx.)
			}
		}
		prev = cur
	}
	return prev[len(rb)]
}

// unknownCommand reports a command (or, for cmd "help", a help topic) that
// doesn't exist, as a usage mistake, and returns 2.
func unknownCommand(w io.Writer, cmd, name string) int {
	what := "command"
	if cmd == "help" {
		what = "help topic"
	}
	msg := fmt.Sprintf("unknown %s %q", what, name)
	if s := suggest(name); s != "" {
		if cmd != "" {
			s = cmd + " " + s
		}
		msg += fmt.Sprintf(". Did you mean %s?", helpStyle{fancy(w)}.cmd(prog()+" "+s))
	}
	return usageErr(w, cmd, msg)
}

func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "help" && len(args) == 1 {
			return true
		}
		// Every spelling the flag package reads as a request for help:
		// -h, --h, -help, --help, also with "=value".
		if t := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"); t != a {
			if name, _, _ := strings.Cut(t, "="); name == "h" || name == "help" {
				return true
			}
		}
	}
	return false
}

// agentSnippet is the text to paste into AGENTS.md or CLAUDE.md.
var agentSnippet = []string{
	"## Disk space (busboy)",
	"- Before big installs, new worktrees or builds, run `bb check` (or `bb now`) to see free space and what the session added.",
	"- Never override busboy protection (`--override-protection` is for the human only). Protected items are in use.",
	"- To clean up, list items with `bb review --json` and propose `bb rm <id>... --dry-run --json`; run `bb rm <id>... --yes` only after the user agrees to that exact list.",
	"- Never remove dependency folders (node_modules, .venv, vendor, Pods, target) unless the user explicitly asks; pass --reinstall-ok only then.",
	"- Never run `bb empty`; only the user frees space for good.",
}
