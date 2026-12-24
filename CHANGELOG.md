# busboy changelog

What changed in each release. `make site` builds busboy.sh/changelog from this file.

## First public release (1.0.0)

busboy cleans up your disk after agentic development: open worktrees with replicated node_modules and similar artifacts take up space on macOS, and a lot of that data is stale and redundant after you've shipped.

- **One engine for every move.** `clean`, `rm`, `quick`, `auto run`, both maps and the app move items through the same engine. It takes the lock before it builds the plan and holds it while it asks; a second busboy stops with "another busboy is working". Right before each move it checks the item is the same file or folder (device and inode) with the same contents, and re-reads pins and open sessions: a pin added after the plan stops that item ("protected since the plan").
- **Review numbers are bound to a list.** `bb review` (and `done`) print a review id. `bb rm 3 7 --review ID` moves those numbers; without `--review` it exits 2, and a stale or unknown id, or a number the list didn't show, moves nothing. `bb rm PATH` scans that path on the spot with the same rules.
- **rm any path.** `bb rm PATH` also takes a file or folder inside your home folder that no rule flags, when you name it on purpose. The plan says "PATH (SIZE): busboy didn't flag this; you are choosing it." and asks first; with no terminal it needs `--yes`, and `--dry-run` only shows it. It moves to holding like everything else, so `undo` and `restore` bring it back, and `status` and `history` show it as "chosen by you"; only `bb empty` deletes it. A git repo with uncommitted or unpushed work gets a rescue bundle or patch in `~/.busboy/rescue` first, and a symlink moves as the link itself (`LINK/.` or `LINK/` names the folder it points to). Always refused, with the reason: anything outside your home folder (unless a rule flags it), the home folder itself and every folder directly in it (`~/node_modules` too, even with `--reinstall-ok`), `~/.busboy`, `~/.ssh`, `~/.gnupg`, `~/.aws`, system data under `~/Library` (Keychains, Preferences, LaunchAgents, Mail, Messages, Photos, Mobile Documents, CloudStorage, Safari, Cookies and the rest of the list in `bb help rm`, and each app's own folder in `Containers` and `Group Containers`), other volumes, pinned or protected items, open sessions, and items in use (a running process working in the folder, or with a file in it open). A folder that holds any of these is refused too (such as `~/Library/Application Support`, which holds the privacy database), and so is another spelling of them on a volume that ignores case (`~/.SSH`, `~/Library/keychains`). A `~` path names what the same full path names: `.`, `..` and a trailing slash are followed after symlinks, and a path that can't be followed is refused; `protect`, `unprotect` and `restore` refuse it too and change nothing, and a `restore` path that matches more than one held item restores nothing. Plans and listings show every path in full. `--remember` saves the path in `~/.busboy/remembered.yaml` after it moved; later scans list it as a review item ("you asked busboy to remember this") that only `bb rm` moves. Names are matched literally, so `report[1].txt` never matches `report1.txt`. Delete its line to forget it; `bb paths` says how many entries the file has. A `remembered.yaml` with a second or malformed document, or with YAML anchors, aliases or merge keys, is a config error (exit 2) and is never rewritten. A remembered path stays a review item even when a rule reaches it by another spelling. If `~/.ssh` or another refused folder is a symlink, where it points is refused too. MCP stays read-only.
- **Confirmation.** No terminal and no `--yes`: `clean`, `quick`, `rm` and `empty` print the plan and exit 2. With `--json` they never ask, even at a terminal: the plan is in the JSON object and they need `--yes`. A mistyped `remove N items` phrase is a no (exit 0); exit code 3 is gone. `undo` and `restore` never ask and never overwrite: they use a rename that fails if the destination exists, even one created a moment before.
- **empty lists what it deletes.** Every batch and held item, including interrupted deletes, before it asks; it never finishes an interrupted delete that wasn't on the list you confirmed, and checks each item is still the one it held. Its counts are exact: a failed deletion exits 1.
- **Auto-empty is a reminder.** With `auto_empty_expired`, `quick` and `done` say how much has expired and to run `bb empty --expired`; they never delete. `done` no longer deletes anything.
- **Partial scans are partial.** A scan that ran out of time, was cancelled, or couldn't read or fetch something is marked partial in `scan`, `check`, `now`, `review`, `start`, `done`, `map`, `tree` and `storage`, exits 1, and never leads to a move. That includes a scan that stopped or couldn't read a folder while it checked remembered paths. JSON and the MCP tools say `incomplete: true` with `ok: false` and the error. `--budget 0` means no time limit everywhere.
- **Temp folders and app data.** `/private/tmp` (also `/tmp`), your user temp folder under `/private/var/folders`, and large app caches and offline data are listed as review items, never moved without a `bb rm` pick. Temp items say macOS clears unused temp files after 3 days, and totals list them apart.
- **Freed space is explained.** Output says "moved to holding (space freed after bb empty)" or "deleted for good", with a note on why `df` can differ.
- **Output files never overwrite.** `stats --png/--html` and `map --png/--html/--out` refuse an existing file or any symlink unless `--force` (which still never writes through a symlink). The path is checked before anything is written: a missing or unsearchable folder before `..`, a symlink anywhere on the way (even one a later `..` steps out of), or a path ending in `/`, is refused even with `--force`.
- **One path checker.** `rm`, `clean`, `protect`, `unprotect`, `restore` and the output files resolve a path the same way: `PATH/` and `PATH/.` must be a real folder (never a file or a dangling link), and a path that can't be followed is refused. `bb rm NAME` refuses a bare name that is both a file here and a review id; write `./NAME` or `--id NAME`. A dry run of `bb clean PATH` suggests `bb clean PATH --yes`, never the broader `bb clean --yes`, with the path written from `~` (or in full) and quoted, so the command moves the same thing wherever you paste it; MCP `clean_plan` does the same. busboy walks each path itself, one part at a time, so a folder it may not search before `..` is refused too, and `volumes`, `start --config` and remembered `PARENT/*/NAME` entries use the same checker.
- **Strict input.** Blank paths and values, malformed root lists and usage mistakes before `--help` exit 2 and change nothing. `--json` prints exactly one JSON object, with `ok: false` and `error` on every failure.
- **The app.** Input is parsed like a shell: an unfinished quote or a trailing backslash runs nothing (`undo \` never becomes `undo`). One command runs at a time. Leaving `bb map` or `bb tree` hands every key back to the app.
- **Hooks and standby.** `bb hooks install` runs `bb start` on Claude Code's SessionStart and `bb done` on SessionEnd (nothing on Stop), tracks overlapping sessions in one project separately, and writes a backup before it edits settings. `bb standby install` is an hourly low-space warning. Both are listed in `bb help`.
- **Commands.** `quick` gets `--json`. `docker` exits 1 when Docker fails, times out or Compose details are missing. `unprotect` changes nothing unless every path is pinned. `access` says "unknown" when no folder it checks exists. `report` names a bad flag or word. `ui` and `update` are not commands; the update check is a stderr notice.
- **Privacy.** Error reports are off by default and busboy never asks about them on its own.
- **AI rules follow upstream docs.** An `ai.*` rule is confirmed only when every path in it is documented by the tool's vendor (in its docs, or in its source code for open source tools), or is a standard folder of the framework the app is built on (Electron, VS Code); `bb paths` says *not documented* otherwise. Rules that aren't confirmed ship off. `ai.conductor_workspaces` is now on (review only). `ai.claude_code_todos`, `ai.codex_logs` and `ai.windsurf_cache` are confirmed but stay off (legacy folders the tools no longer write or clean up themselves; no per-folder age limits yet for Windsurf).

- **License.** busboy is licensed under the Functional Source License, Version 1.1, MIT Future License (FSL-1.1-MIT). Every release archive carries `LICENSE.md` and `README.md`.
- **Install.** Homebrew (`brew install burgoa-labs/tap/busboy`), the install script and `go install github.com/burgoa-labs/busboy/cmd/busboy@latest`. Builds from a checkout report `1.0.0-dev`.
- **Problem reports match the scan.** `bb report --scan` and the MCP `report_issue` tool (with `include_scan`) now list exactly the worktrees, orphaned worktree folders, stale registrations and category items `bb scan` lists, found the same way, still without running git, `gh` or anything else. Main checkouts are no longer listed as items, so categories inside them count in the totals again.
- **Map.** `bb map` of a folder busboy can't list now fails with a permission error, as `bb map --json` does, instead of drawing an empty map. A mistyped folder is a usage mistake again and is never sent as an error report.
- **Settings.** busboy no longer asks the error-report question while `~/.busboy/settings.json` can't be parsed (the answer couldn't be saved). A `settings.json` that is a symlink, for example into a dotfiles repo, stays a symlink when busboy saves a setting. Two `bb volumes allow` runs at once both keep their volume.
- **Report scans, closer still.** The report decides which build-output matches `bb scan` would list (`require_gitignored`) from git's own ignore files and index, without running git: tracked build output and folders a `!` rule re-includes are left out, as in `bb scan`. Where that can't be decided offline (a conditional config include that may set `core.excludesFile`, a symlinked or unreadable `.gitignore`, a split or sparse index over the path, a git environment override), the match is left out and the summary carries one more warning. Every verdict in a report scan is `unknown`; `bb help report` and the MCP tool now say so. Sizes are measured with the same per-folder time limits as `bb scan`, and a folder with an entry busboy couldn't read is marked as a partial size.
- **Worktrees.** A folder whose `.git` file can't be read (no permission, a special or oversized file, no `gitdir:` line, a target busboy can't check) is kept instead of being called an orphaned worktree; only a `.git` file that names a folder that is gone makes one. Two repos' records of the same gone worktree path, and a gone worktree's record at a path another rule lists, are no longer merged into one item.
- **Command lines.** Every command now refuses words and flags it doesn't take, before it does anything: `bb auto run dry-run` (no dashes) is a usage mistake, not a real run, and the same holds for `undo`, `done`, `restore`, `empty`, `access`, `mcp`, `telemetry`, `hooks`, `standby`, `help`, `version` and the rest. A usage mistake prints the command's usage line (named `bb` or `busboy`, as you called it, never both) on stderr and exits 2; an unknown flag no longer prints Go's "Usage of …" list. Flags may follow arguments, and `--` ends the flags. A flag that takes a value never takes `--` or another flag as its value: `bb map . --out` is a usage mistake, not a file named `--` (give a value that starts with a dash as `--out=-x.html`; negative numbers work as they are). With `--json`, every usage mistake is the command's JSON error on stdout and nothing on stderr, and `--json` and `--help` are read the same way the flags are (the last `--json=` wins; nothing after `--` counts). `bb undo <batch>` is the same as `bb undo --batch <batch>`; an empty or malformed batch id (`bb undo ""`, `bb restore ""`) is a usage mistake and never puts back the newest batch. `bb empty` refuses a batch id that isn't in holding instead of skipping it, and naming a batch an interrupted empty left half deleted finishes it. Bad values (`bb stats --price-per-gb bogus`, a bad `--project`) are refused before holding's crash recovery runs.
- **Smaller fixes.** The detached update check is reaped like the error sender. `bb map` of a root that fails for another reason than not existing or not being a folder (a symlink loop, an I/O error) records that kind instead of a usage mistake.
- **Reports.** Release-candidate Go versions show as such (`go1.26rc1`). Error reports stay off unless a release is built with a report endpoint, and v1.0.0 sets none.

## v3: friendlier terminal output, terminal treemap, Storage view

### busboy scan

On a terminal, `busboy scan` shows a live spinner on stderr ("🔍 Sizing ~/Library/Caches…") and then groups
items under coloured verdict headers with a count and total: 🧹 Removable (green), 👀 Review (amber),
📄 Report only (dim gray), 🔒 Keep (blue). Sizes are bold, long paths are cut in the middle to fit the
terminal width, and the reason sits on a dim second line. Empty (0 B) items collapse into one line
(`--all` lists them). It ends with a summary that has a mini bar per verdict.

When stdout is not a terminal, or `NO_COLOR` is set, it prints the same layout as plain text with no
colour, emoji or spinner. `--json` output is unchanged (schema busboy.scan.v1, nothing on stderr).
`BUSBOY_COLOR=always` forces colour (used for screenshots).

### busboy tree (terminal treemap)

```sh
busboy tree              # interactive treemap of ~ (arrow keys or hjkl, Enter, Esc/Backspace, g, q)
busboy tree ~/code       # any folder
busboy tree | less       # not a terminal: a plain ranked list with size bars
busboy tree --frame 120x34 --keys '
'   # print one colour frame after pressing keys (screenshots, tests)
```

It draws the current level as a squarified treemap with the same Go code (`internal/layout`,
`diskmap.LevelTiles`) whose JavaScript port draws the HTML page; a parity test keeps them identical.
The top line is the breadcrumb, the second line the selected tile's path, and the bottom bar lists the keys.
It runs in raw mode on the alternate screen with a small x/term key loop (no Bubble Tea dependency).

### busboy storage

```sh
busboy storage           # every volume + macOS-style categories + busboy categories
busboy storage --quick   # volumes and macOS categories only (no safety scan)
busboy storage --json
```

Every mounted volume (💻 internal, 💽 external, 💿 disk image) shows capacity, used and one free number (the space macOS
calls available, purgeable included; no separate purgeable figure), read from the system only (getfsstat, `diskutil info -plist`, `diskutil apfs list -plist`, and
Foundation's "available for important usage" through `osascript`). **busboy never walks, indexes or opens
files on any volume other than the startup disk**; a deep walk of another volume only happens with
`busboy map /Volumes/<name>`.

For the startup disk it estimates the categories from System Settings: 🧩 Applications, 📄 Documents
(Documents, Desktop, Downloads), 🛠️ Developer, ✉️ Mail, 💬 Messages, 🖼️ Photos, ☁️ iCloud Drive, 🍎 macOS
(the APFS System, Preboot, Recovery and Update volumes, measured) and ⚙️ System Data (the remainder, so the
list always adds up to used space). Every number is labelled measured, estimated, remainder or protected.
Folders macOS protects (Mail, Messages without Full Disk Access) are called out, not counted, and their
bytes fall into System Data. busboy's own categories (Caches, Dependencies, Docker, AI agent leftovers…)
follow, with how much of each is safe to clear or needs review.

### busboy map

In a terminal, `busboy map` (and the picker's map item) no longer opens the browser by itself. It shows
the same interactive treemap as `busboy tree` (arrows or hjkl move, Enter or a click opens a folder,
Esc goes back, Tab or 1 2 3 switch views) with a clickable action bar at the bottom:

| Key | What it does |
| --- | --- |
| `o` | Write the HTML page and open it in the browser **at the folder you're in** (the page reads `#path=<folder>` or its embedded start folder) |
| `s` | Share menu: `p` PNG of this view, `h` HTML for a friend (one offline file), `c` copy for an agent |
| `r` | Reveal the last file in Finder (`open -R`, macOS) |
| `q` | Quit (prints the paths of everything you saved) |

Shared files go to `~/.busboy/share/map-<folder>-<timestamp>.png|.html` and never overwrite. Share exports
show your home folder as `~` (no `/Users/<name>`); `--no-redact` keeps full paths. "Copy for an agent" saves
the PNG and puts a short markdown summary on the clipboard with `pbcopy`: the biggest items with sizes and
percentages, what busboy marks safe to clear or review, and the PNG path. Pages opened with `o` stay on your
Mac, so they keep full paths, in `~/.busboy/maps/`.

Flags: `--open` (old behaviour), `--png <file>` and `--html <file>` (export without the UI), `--no-open` or
`--out <file>` (write the page and print its path), `--json`. When the output is piped or not a terminal,
`busboy map` prints the text treemap and the page path and opens nothing.

The `map` MCP tool returns the same treemap PNG as an image (so it shows in the chat), the text chart, and
the folder paths to drill into. `path` picks the folder, `depth` (1-3) also lists the biggest grandchildren.


The page now opens on a 💾 Storage tab (the same report), then 🗂️ Everything and 🏷️ By type. Navigation:
← Back (history, also the B key), ↑ Up, 🏠 Home, and clickable breadcrumb pills. The header and favicon use
the busboy mark from `assets/brand/` (inline SVG, favicon as a base64 data: URI, so still no URLs).

Opening "Other · N items" now spreads it into real tiles. The walk keeps the `ShallowKeep` (24) biggest
rolled-up items inside each roll-up by name and size, and anything left after 12 tiles folds into
"More · N items" (smaller every time) or a non-openable "N tiny items" tile, never another "Other".

## Cleaning: clean, status, restore, empty

- `busboy clean` prints a plan only. In a terminal it then asks you to type `remove N items` (0.6.0);
  `--yes` skips the question. Piped or in scripts, nothing moves without `--yes`.
- Only 🧹 removable items move. 👀 review items move only when named (`busboy clean <path>`) or with
  `--include-review`. 🔒 keep and 📄 report-only items never move, even when named.
- Right before each move busboy re-runs the scan checks for that item (HEAD, git status hash, stashes,
  folder mtime, size, worktree lock, running processes). Any change or probe error skips it, with the reason.
- Items are renamed into `~/.busboy/holding/<UTC timestamp>/` with a `manifest.json` (original path, size,
  kind, fingerprint). Items on another volume are skipped, never copied. Moving frees no space until
  `busboy empty`.
- Git worktrees move with `git worktree move` and are then locked (`git worktree lock`), so git keeps them
  registered and `git worktree prune` leaves them alone. `restore` unlocks and moves them back.
- `busboy restore` never overwrites: if something exists at the original path, the item stays in holding.
- `busboy empty [batch...] [--older 7d] [--yes]` is the only command that deletes, and only batch folders
  directly inside `~/.busboy/holding` (held worktrees are unregistered with `git worktree remove` first).
- Every move, skip, restore and empty is logged as JSON lines in `~/.busboy/clean.log`.

## Charts in agent chats: busboy mcp

`busboy mcp` is an MCP server over stdio (built on the official `modelcontextprotocol/go-sdk` v1). It is
read-only: the tools are `scan`, `storage`, `map` (one folder level; call again with a child path to drill in)
and `clean_plan` (dry run). Clean, empty and restore are not exposed in this version.

Every tool returns:
1. a compact text chart (Unicode blocks, no ANSI codes) for terminal agents like Claude Code and Codex,
2. a PNG chart (MCP image content, drawn in pure Go) for chat apps that show images,
3. structured JSON (`structuredContent`),
4. for hosts that support MCP Apps (SEP-1865, stable 2026-01-26), an interactive view: every tool links
   `_meta.ui.resourceUri = "ui://busboy/view.html"` (`text/html;profile=mcp-app`); the map view drills in on click.

Setup (`busboy` must be on your PATH, e.g. `~/go/bin`):

```sh
# Claude Code (user scope; undo with: claude mcp remove --scope user busboy)
claude mcp add --scope user busboy -- busboy mcp
```

Codex, `~/.codex/config.toml`:

```toml
[mcp_servers.busboy]
command = "busboy"
args = ["mcp"]
```

Cursor, `~/.cursor/mcp.json` (or `.cursor/mcp.json` in a project):

```json
{ "mcpServers": { "busboy": { "command": "busboy", "args": ["mcp"] } } }
```

Claude Desktop, `~/Library/Application Support/Claude/claude_desktop_config.json` (use the full path; the app
doesn't read your shell PATH):

```json
{ "mcpServers": { "busboy": { "command": "/Users/you/go/bin/busboy", "args": ["mcp"] } } }
```

The storage tool walks your home folder and runs the safety scan (about a minute); pass `quick: true` for
volume numbers only.

## Quick actions and picking items (v4.3)

- `bb` is a symlink to `busboy` in `~/go/bin`. Every command works with either name.
- `bb now` is read-only and prints about ten lines: free disk, what is safe to clean (size and count),
  what needs review, what is in holding, and one suggested next command.
- `bb quick` shows the plan of safe-to-clear items only, asks `y/N`, and moves them to holding.
  Off a terminal it moves nothing unless `--yes` is given. `--dry-run` only shows the plan.
- `bb undo` restores the newest holding batch. It never overwrites (same as `bb restore`).
- `bb review [--category X] [--tier removable|review|report|keep] [--json]` lists every top-level item
  with a number, a stable id, size, path and category or reason. The id is a short hash of the path and
  the item's fingerprint, so an unchanged item keeps its id and number across reviews. The list is saved
  in `~/.busboy/review.json`.
- `bb rm <number|id|path>... [--yes] [--dry-run] [--json]` moves exactly those items to holding.
  Numbers and ids come from the last `bb review`. It shows the plan and asks first; off a terminal and
  without `--yes` it refuses (exit 2). If any item is refused, nothing moves (exit 1): keep and
  report-only items, anything under `/Volumes/`, and items that changed since the last review.
  Each item is re-checked again right before it moves, as with `clean`.
- Nothing is deleted by `rm`, `quick` or `undo`. `bb empty [batch...] [--older 7d]` is still the only
  command that deletes, and only inside holding.
- `--json` on `now`, `review`, `rm`, `status` and `undo` prints stable JSON; errors come back as
  `{"ok": false, "error": ...}` with a non-zero exit code.
- `bb` with no arguments opens the full-screen app (0.7.0; it replaced the 4.3 menu).
- In `bb scan`, a reason shared by several items (such as "Category logs.old is set to review") is shown
  once above that group, and each item stays on one line.

### Using busboy from an agent

Agents use the CLI; the MCP server stays read-only.

```sh
bb now --json                 # where things are now
bb review --json              # numbered list with stable ids, tier, size, path, reason
bb rm 3 7 --dry-run --json    # check exactly what would move
bb rm 3 7 --yes --json        # move those items to holding, only after the user agrees to that list
bb undo --json                # put the last batch back
bb status --json              # what's in holding
```

Without a terminal, `rm` moves nothing unless `--yes` is given. If an item changed since `review`,
`rm` refuses it; run `review` again and show the user the new list. Agents never delete for good:
only the user runs `bb empty`.

## Dev sessions and protection (v4.4)

- Free space is shown as one number everywhere (now, storage, check, the MCP): the space macOS Settings
  calls available, which includes purgeable space. If macOS can't report it, busboy falls back to statfs.
- `bb start [label] [--project path] [--json]` saves a snapshot of the scan and free space for a project (the git
  root of the current folder by default). One open session per project; `bb now` and `bb status` list open sessions.
- `bb check [--project path] [--json]` shows what is new or grew since start, free space, and warns when free
  space is under 15 GB (change with `low_space_gb` in `~/.busboy/settings.json`).
- `bb done [--project path] [--json]` shows what the session left behind, which of it is safe to clear, and the
  exact `bb rm` ids. It never moves anything, and it closes the session (`--keep-open` keeps it).
- Protected (in use): items under a project with an open session, under a project with commits or git/file
  changes in the last 14 days (`protect_days` in settings, `-1` turns it off), or pinned with `bb protect <path>`.
  `bb unprotect <path>` removes a pin; `bb protect --list` shows pins and open sessions.
- Separately, a worktree created or changed in the last 7 days is always Keep (`RECENT_ACTIVITY`). Change the window
  with `"worktree_recent_days"` in `~/.busboy/settings.json` (whole days, 1 or more). Only `"off"` turns it off;
  0 or negative values mean 1 day, and empty or unreadable values mean 7, with a warning.
- `bb now` shows Keep (the same count as `bb scan`) and Protected (pinned, open session or recently active
  project) as separate lines; an item can be in both.
- `bb rm`, `clean` and `quick` refuse protected items even with `--yes`. Only a person at a real terminal can use
  `--override-protection`, and must type each protected path to confirm. Without a terminal it is always refused.
- `bb hooks install` prints Claude Code hooks (SessionStart runs `bb start --json`, Stop runs `bb done --json`);
  `--apply` merges them into `~/.claude/settings.json` (backup kept).
- `bb standby install` prints a launchd plist that runs `bb check --quiet` hourly and notifies only when space is low;
  `--apply` writes it to `~/Library/LaunchAgents`.
- The MCP server adds a read-only `session_status` tool.

### Snippet for AGENTS.md / CLAUDE.md

```md
## Disk space (busboy)
- Before big installs, new worktrees or builds, run `bb check` (or `bb now`) to see free space and what the session added.
- Never override busboy protection (`--override-protection` is for the human only). Protected items are in use.
- To clean up, list items with `bb review --json` and propose `bb rm <id>... --dry-run --json`; run `bb rm <id>... --yes` only after the user agrees to that exact list.
- Never remove dependency folders (node_modules, .venv, vendor, Pods, target) unless the user explicitly asks; pass --reinstall-ok only then.
- Never run `bb empty`; only the user frees space for good.
```

## Dependency folders, one free number, Full Disk Access (v4.5)

**Dependency folders are on-purpose only.** `node_modules` (not `node_modules/.cache`, which rebuilds
itself), `.venv`/`venv`, `vendor` (next to `composer.json` or `go.mod`), `Pods`, a project's `.gradle`,
and Rust `target` need a reinstall to come back. They never appear in the removable plan, `bb quick`,
`bb clean` (even when named) or `bb done` suggestions, whatever their age or session state.
`bb review` lists them under **Reinstall needed (on purpose only)** with the reinstall command.

The only way to remove one is to name it with `bb rm <id|path>`. The plan shows the reinstall command,
detected from the lockfile (`npm i`, `pnpm i`, `yarn`, `bun i`, `uv sync`, `pip install -r requirements.txt`,
`pod install`, `cargo build`, `go mod vendor`, `composer install`), and notes that `bb undo` puts it back
instantly with no reinstall while it is still in holding. Without a terminal or with `--json`,
`bb rm --yes` on one of them also needs `--reinstall-ok`; otherwise it refuses with exit code 2.
Protection from v4.4 still applies on top.

**One free-space number everywhere.** The storage card in the HTML map, the MCP Storage view, PNGs,
`bb storage` and share exports show one free number: the space macOS calls available.

**Locked folders and Full Disk Access.** Mail, Messages and similar folders show a lock until the
terminal app running busboy has Full Disk Access. `bb access` explains this and opens
System Settings > Privacy & Security > Full Disk Access; `bb access --check [--json]` reports granted or
not without opening anything, by trying to read those folders. busboy never reads or edits the TCC
database. Full Disk Access applies to everything run in that terminal app, not just busboy.
In the HTML, click a lock icon to read this; in `bb storage`, locked rows get a hint pointing to `bb access`.

## Lifetime stats (0.5.0)

`bb stats` shows what busboy has saved over time: space freed for good (emptied) and space still in
holding, kept separate; items cleaned and cleanups; the biggest single win; a breakdown by category and
by tier with bars; reinstalls avoided (dependency folders brought back with undo or restore); time saved
(estimate, 2 minutes per item by default, `stats_minutes_per_item` in `~/.busboy/settings.json`); storage
cost saved (estimate, only once you set a price with `bb stats --price-per-gb X` or `stats_price_per_gb`);
and a weekly timeline.

The data comes from the holding manifests and the append-only event log `~/.busboy/clean.log`, which now
records category, tier and which command moved each item. Older events are read as they are; categories
for them come from the folder name, and nothing is invented. The header says "tracking since <date>".

`--json` prints the same numbers. `--open` opens the HTML Stats tab, and `--html file` / `--png file`
save it to share, like the map. The MCP `stats` tool returns the text chart and a PNG, read-only.

The main help is grouped: Everyday, Dev sessions, Look around, Clean up, Setup.

## Updates, problem reports and error reports (0.8.0)

```sh
bb report                         # print a problem report, then ask: open a prefilled GitHub issue? y/N
bb report --print                 # just print it (no question, no browser)
bb report --scan --json           # add a structured scan summary; JSON with the prefilled issue link
bb report --scan --include-names  # also each scan item's path, branch, repo and category label
bb telemetry                      # status: on, off or not asked, and exactly what would be sent
bb telemetry on                   # turn anonymous error reports on (or off)
```

All three features are read-only: none of them moves, deletes or changes what busboy decides about a
folder. Verdicts, keep reasons and protection are untouched.

**Update notice.** Once a day, on an interactive run, busboy asks GitHub for the latest release
(`api.github.com/repos/burgoa-labs/busboy/releases/latest`) in the background with a 1.5-second timeout, and caches
the answer in `~/.busboy/update-check.json`. When a newer version is known it prints one line on stderr, at most
once a day: `busboy 0.8.1 is available (you have 0.8.0): run `brew upgrade busboy`` (or the `go install ... @latest`
command when busboy wasn't installed with Homebrew). It never updates itself and never prints with `--json` (any
spelling), in `bb mcp`, through a pipe, with stdin that isn't a terminal, or inside the full-screen app's commands.
The run that starts the day's check claims it first (with a random token in the cache), so runs at the same time
ask once and print the notice once. No command waits for the check: it runs in a separate background copy of
busboy (`busboy --update-fetch <token>`) that keeps going after the command exits, and a later run shows the
answer. That copy asks GitHub only if the token matches a claim under 10 minutes old, and uses it up, so
replaying it (or an expired token) asks nothing; it writes its answer only while the claim is still its own, so a
late answer never overwrites a newer run's claim. Run by hand without a token, it asks only when the cache is a
day old and no other run holds a fresh claim, and takes its own claim first. If that copy can't start, the check
runs inside the command and is dropped if the command exits first. If a claim can't be saved (a read-only
`~/.busboy`), no request is sent, and the notice is printed only once it has been saved as shown.
Off with any of:

| Setting or variable | Effect |
| --- | --- |
| `"update_check": false` in `~/.busboy/settings.json` | no check, no notice |
| `BUSBOY_NO_UPDATE_CHECK=1` | same |
| `DO_NOT_TRACK=1` | same (and no error reports) |
| `CI=true` (or `GITHUB_ACTIONS`, `GITLAB_CI`, `BUILDKITE`, `CIRCLECI`, `TF_BUILD`, `JENKINS_URL`, `TEAMCITY_VERSION`) | same |

**`bb report`** is built from an allowlist: it holds only fields busboy itself defines, never free text. That is:
busboy's version (only a plain `x.y.z[-pre]` version, never a commit or build suffix; anything else shows as
`unknown`), OS and chip, Go version and how it was installed; the error-report setting (on, off, not asked), the
update check (on, or off and what turned it off) and fixed codes for settings busboy had to ignore
(`worktree_recent_days_invalid`); and the last error busboy recorded: the command name, busboy's own flag names
(never their values; other flags and arguments are only counted, and everything after `--` is an argument), an
error kind, the exit code, the time, and for a crash the stack's function names and file base names with line
numbers. Those frames are rebuilt by the running busboy from what it saved, and only when it is the same binary
that recorded the crash; otherwise the report says how many frames there were and shows none. Paths, URLs,
folder, repo and branch names, argument values, error messages, warnings and your config's labels are not in it
at all, so there is nothing to scrub.

`--scan` adds a structured summary of an offline scan (GitHub isn't asked): per item a hashed id, its kind, rule
and category (busboy's built-in ids; your own categories as hashes), safety class, verdict, size, age in days,
a unique-commit count (always null in this offline scan), its reasons as codes with only each code's own numeric argument (a count, days or a PR
number) and how many pieces of evidence each has, plus totals and how many warnings. The scan never runs git
(or gh, or anything over the network): it lists candidates from the filesystem and reads repository state
straight from `.git` (HEAD, refs, packed-refs and the worktrees list). Each item's verdict is `unknown` with
reason `GIT_STATE_UNKNOWN`, and the summary warns `report_scan_git_not_run`; commit counts are not computed. Hashes (`h-1a2b3c4d`) use a secret random
salt kept in `~/.busboy/report-salt` that never leaves your computer: the same folder or repo hashes the same way
in every report from your computer (items of one repo share its `repo_id`), but nobody can reverse a hash
by guessing names. `--include-names` adds each scan item's path (home as `~`, and your username replaced wherever it appears
as a folder name), branch, repo and category label as fields of their own. It never brings back error text, evidence (file names, commit ids, stash messages), reason
messages, warnings or argument values.

It prints the whole report, then asks "Open a prefilled GitHub issue? y/N". Yes opens
`github.com/burgoa-labs/busboy/issues/new` with the title and body filled in; you read it and submit it
yourself. busboy sends nothing. Links are kept under 6,000 characters: a longer report is cut in the link,
and the full one is saved in `~/.busboy/reports/report-<time>.txt` for you to attach (busboy says where; the
issue itself names only the file). Without a terminal (stdin from a pipe or `/dev/null` counts as none) it
prints the report and the link and opens nothing, even with `--yes`. On Linux the browser is started without
waiting and the link is printed too. `--json` opens nothing either (schema: `schema/report.v1.json`). The
saved report and `~/.busboy/last-error.json` are readable by you only (0600; the reports folder is 0700,
tightened if it existed). busboy won't save into a reports folder that is a symlink or isn't yours, and never
writes through a link or over an existing file (map export folders are never changed).

**The last error** is always kept on this computer only, in `~/.busboy/last-error.json`, whatever the
error-report choice. It holds the same fields the report shows (time, version, OS, chip, the command name, its
flag names, how many other flags and arguments, exit code, error kind, a crash's frames) and nothing else: no
argument values and no message text. It is written whenever a command exits non-zero. An older or edited file is
read back through the same allowlist, so its extra fields never reach a report.

**Error kinds** are decided where the error happens, from its type, never from the text busboy printed, so
`BUSBOY_LANG=es` gives the same kind as English: `config`, `permission`, `not_found`, `disk_full`, `timeout`,
`network`, `locked`, `bad_json`, `incomplete`, `usage`, `refused`, `panic`, and `usage_or_refused` or `other`
when a command only returned an exit code.

**Anonymous error reports** are off by default. On the first interactive run of a build that can send them,
busboy asks once: "Share anonymous error reports to help fix busboy? y/N". Enter means no. Runs without a
terminal, with `--json`, in CI or in `bb mcp` never ask. They stay off until you opt in, on the first interactive
run or with `bb telemetry on`. The answer is `error_reports` in `~/.busboy/settings.json`; `bb telemetry
on|off|status` changes or shows it. An explicit `bb telemetry on` or `off` always wins: the question's answer is
saved only if nothing set `error_reports` while it was open (checked in the same locked write).

When on, an error sends exactly this (`schema/error-report.v1.json`) and nothing else; `bb telemetry status`
lists the same fields under "sends":

```json
{"schema":"busboy.error.v1","install_id":"<random, 32 hex>","version":"0.8.0","os":"darwin","arch":"arm64",
 "command":"scan","kind":"timeout","exit_code":1}
```

Never paths, folder or repo names, user or host names, sizes, flags, arguments, stack frames or the error text.
Usage mistakes and refusals (exit 2 for a bad flag, or rm refusing a protected item) are not sent. The install id
is random; `bb telemetry off` deletes it. A report is sent once, by a small background copy of busboy, so busboy
never waits for it when it exits; that copy checks again that reports are still on (settings, `DO_NOT_TRACK`,
CI) and sends the same fields, with a 2-second timeout. A crash is reported once even when it passes two of
busboy's panic handlers.
`DO_NOT_TRACK=1`, `BUSBOY_NO_TELEMETRY=1` or a CI environment turns reports off whatever the setting says. Once
you turn reports on, they are also sent for failures in non-interactive runs (scripts, pipes), like other CLI
telemetry. Reports go only to an https endpoint, and no redirect is followed. A crash (a Go
panic) is recorded as kind `panic` like any other error, then busboy crashes as before.

The endpoint is set when a release is built (`-ldflags "-X main.telemetryEndpoint=https://..."`, from
`BUSBOY_TELEMETRY_ENDPOINT` in the release workflow). Builds without one, including `go install` and every
build from a checkout, never send anything and never ask.

**MCP.** `bb mcp` has a read-only `report_issue` tool: it returns the same allowlisted report (never with names)
and the prefilled issue link, files nothing, opens nothing and writes nothing (without a saved salt it uses a
one-off one, so its hashes match only within that report). Its description tells the agent to show the report to
the user and ask before filing.

**Releases and CI.** `.github/workflows/ci.yml` runs `gofmt -l`, `go vet` and `go test -race` on macOS and
Linux for every push and pull request, and a GoReleaser snapshot that checks the four archives and
`checksums.txt` exist in `dist/`. Tags `v*` run `.github/workflows/release.yml`, which runs GoReleaser
(`.goreleaser.yaml`): darwin and linux, amd64 and arm64, a `checksums.txt`, the version set with
`-X main.version`, and a Homebrew cask pushed to `burgoa-labs/homebrew-tap` (needs that repo and a
`HOMEBREW_TAP_GITHUB_TOKEN` secret). Both workflows pin the same GoReleaser (`v2.12.7`) and
`goreleaser-action` (`v6.4.0`) versions.

## Stress-tested (0.7.5)

```sh
make stress-quick                 # every area at small sizes, no real-machine soak (under 15 minutes)
make stress                       # full run: 100k files, 60 worktrees, 12 kills, 25 sessions, 20-run soak (~50 min)
make stress AREAS="crash mcp"     # just some areas
STRESS_KEEP=1 make stress-quick   # keep the fixture worlds to look around
```

scripts/stress.sh builds a fake world in a temp HOME (git repos, 60 worktrees in six states, node_modules,
caches, symlink loops, hardlinks, unreadable folders, odd names) and runs busboy against it: scale, concurrent
commands, SIGKILL in the middle of moves and empties, real dev cycles (start, worktree, install, build, push,
done, quick, undo), docker, git and gh missing, failing or hung, a flood of MCP calls and bad input, the live map
server, `go test -race` and fuzzing. Mutating commands only ever run inside that temp HOME, with a config
that looks nowhere else; the soak area runs only read-only commands (scan, now, storage, docker, map --png) on
the real machine and checks your real ~/.busboy didn't change.

Fixed in 0.7.5, each with a test:

- **No lost pins or settings.** Concurrent `protect` and settings changes share a lock, and every state
  file (protected.json, settings.json, last.json, review, sessions, prices) is written atomically.
- **An unreadable protected.json protects everything** instead of silently dropping your protections, and
  `protect` refuses to overwrite it.
- **Empty survives a kill.** A killed `bb empty` is finished by the next one instead of leaving a half-deleted
  batch; empty also deletes read-only folders (Go's module cache), and `empty --expired` no longer keeps a
  partly deleted batch forever.
- **A hung git or gh can't hang busboy.** Every command busboy runs is killed with its children on timeout.
- **MCP stays up** after a malformed line and under concurrent calls (a shared font face could panic).
- **Live map Undo only puts back what that page moved** (`bb undo --batch ID`), the server finishes a move
  in progress before closing, and Ctrl+C closes it cleanly.
- **Other volumes stay off limits** for the MCP map tool and `bb tree`, as for `bb map`.
- `bb scan` says when git is missing (worktrees and build output weren't checked), and `--older` rejects
  negative ages (`empty --older -1m` used to select every batch).

## Docker hardening (0.7.4)

```sh
bb docker                 # Docker status, disk image size vs limit, usage by type and by compose project
```

- **Docker status** is one of: not installed, daemon not running, not responding (with a hint to restart
  Docker Desktop), or running. `bb docker`, the `bb now` Docker line, the app and MCP `docker_report`
  all use it. When running, `bb docker` shows the Docker version, the disk image location and its size
  on disk against its limit (busboy stats only that one file).
- **Compose projects.** When Docker is running, `bb docker` groups images, containers and volumes by the
  `com.docker.compose.project` label, with totals and reclaimable space. Build cache has no project label, so it stays in the totals. All calls are read-only.
- **No leftover docker processes.** Every docker call has a hard timeout that kills the whole process
  group, so a hung docker CLI or its plugins can't outlive busboy. A test runs a fake docker that hangs
  and checks no child survives.
- **Docker's own data is kept.** Docker Desktop's container and group container, `~/.docker`, Docker
  Desktop's caches, any `Docker.raw` and Docker's data folder are marked keep (`DOCKER_DATA`) if a scan
  category matches them, so they are never treated as removable app data.
- busboy still never runs prune. The prune commands it shows are for you to run.

## Holding expiry, history, Docker, AI leftovers (0.6.0)

```sh
bb status                 # what's in holding, which batches expired, and what bb empty --expired frees
bb empty --expired        # permanently delete only expired batches (asks first; --yes outside a terminal)
bb history                # what busboy moved, restored and deleted, newest first (--all, --json)
bb docker                 # Docker disk use and reclaimable space, read-only, with prune commands to run yourself
bb paths                  # every rule busboy checks, with tier and on/off state (`--markdown` for a Markdown table)
```

- **Holding expiry.** Batches expire after `holding_days` (default 14) in `~/.busboy/settings.json`;
  `-1` means never. `bb status` and `bb now` show how much has expired and how much `bb empty --expired` frees.
  Nothing is deleted automatically unless you set `"auto_empty_expired": true`; then `bb quick` and
  `bb done` empty expired batches first and say what they freed. `--expired` removes held worktrees with
  `git worktree remove` (no `--force`), so a worktree that changed while held stays in holding.
- **Typed confirmation.** In a terminal, `busboy clean` asks you to type `remove N items`; anything else
  moves nothing (exit 3). `--yes` still exists for scripts on purpose. `bb quick` and `bb rm` keep their y/N.
- **Rescue bundles.** Before a worktree or repo with commits that are on no remote, or with uncommitted
  changes, moves to holding, busboy saves a verified `git bundle` (only the unpushed commits), a patch of
  tracked changes and a list of untracked files in `~/.busboy/rescue/<batch>/`. If that fails, the item
  doesn't move. `empty` never touches `~/.busboy/rescue`.
- **Crash recovery and lock.** Each move is journaled in the batch manifest before it happens. If busboy is
  killed mid-move, the next `status`, `now`, `quick`, `clean`, `rm`, `undo`, `restore`, `empty`,
  `done`, `history` or `stats` finishes the move or rolls it back and says so. `~/.busboy/lock` (flock)
  lets only one clean, restore or empty run at a time.
- **Docker** is read through the docker CLI only (`docker info`, `docker system df -v`). busboy never runs
  prune or rm and never reads Docker's files or the external volume they live on. Missing, stopped or
  unresponsive Docker is reported plainly. `bb now` has a Docker line; the MCP server has `docker_report`.
- **AI tool leftovers.** New `ai.*` rules for Claude Code, the Claude desktop app, Codex, Cursor, Conductor,
  Windsurf and OpenClaw. Caches and logs are safe to clear; transcripts, chat history and checkpoints are
  review only and never in quick, clean or done. Config, auth and credential files are never matched or
  listed. Rules whose paths haven't been confirmed against the tool's docs ship disabled. `bb now` shows an AI tool leftovers
  section. Details: `bb paths`.

## Automations and other volumes (0.7.3)

Both are **off until you turn them on**.

**bb auto: a daily check.** `bb auto on` installs a LaunchAgent at
`~/Library/LaunchAgents/sh.busboy.auto.plist` that runs `bb auto run` once a day.

```
bb auto status                 # off by default; shows the thresholds and the last run
bb auto on --time 09:30        # install and load the LaunchAgent (default 10:00)
bb auto on --dry-run           # print the plist and the launchctl step, write nothing
bb auto run --dry-run          # what a run would do right now, no notification, nothing moved
bb auto off                    # unload and delete the LaunchAgent
```

A run scans, then sends one macOS notification when safe to clear is over 1 GB, or free space is under
10% or 20 GB. It writes `~/.busboy/auto/last.json` and appends to `~/.busboy/auto/runs.jsonl`.
To also move the safe-to-clear items on each run, add `"auto_quick": true` to `~/.busboy/settings.json`.
That is the same move as `bb quick`: items go to holding, `bb undo` brings them back. It never touches
dependency folders or review items, never empties holding, and respects sessions, protected paths and
the lock. Other settings: `auto_time`, `auto_notify_safe_gb`, `auto_low_free_pct`, `auto_low_free_gb`.

**bb volumes: report on other drives.** Other volumes stay capacity only until you allow them.

```
bb volumes                               # every mounted volume and its state
bb volumes allow "/Volumes/External"     # map, scan and storage now show what's there
bb volumes deny "/Volumes/External"      # back to capacity only
```

The allowlist is the `"volumes"` key in `~/.busboy/settings.json`. Allowed volumes are report only:
`bb map "/Volumes/External"` maps it with no verdicts, `bb scan` and `bb storage` list its top
folders, and rm, quick or clean on a path there are refused ("cleaning other volumes is coming later").
The MCP server gets two read-only tools, `auto_status` and `volumes`; it can't turn auto on or allow a volume.

## Colour, live map actions, bytes read (0.7.2)

**More colour, no fake window.** The browser views drop the macOS window chrome (traffic lights, title bar,
pastel field) and keep the busboy.sh layout, tabs, pills and type. Colour now carries meaning:

- **Treemap by verdict:** green = removable, amber (dashed) = needs review, calm blue with hatching = keep,
  violet = already in holding, neutral grey = no verdict or report only (bigger blocks are a deeper grey).
  Dotted blocks group the smaller items. Every label stays at WCAG AA in light and dark mode.
- **By type:** each group has its own muted colour, matching the busboy category colours.
- **Storage:** one colour per category: System Data grey, macOS slate, Applications blue, Documents amber,
  Developer violet, Photos pink, iCloud cyan, Mail and Messages teal. The same colours appear in the bar,
  the swatches and the busboy categories list, and every colour has a dark-mode value.

**Move to holding from the live map.** `bb map` (o in the terminal treemap) and `bb map --open` serve the
page from busboy itself on `127.0.0.1` with a random port and a random per-session token. On that page,
green and amber blocks get a ✓ to pick them (several at once), and **Move to holding** asks you to type
`remove N items`. It is the same code path as `bb rm`: items go to holding with the 14-day undo, dependency
folders need the "reinstall is OK" tick, and busboy refuses /Volumes, items that changed since the map was
made, protected paths and open dev sessions, and anything while another busboy holds the lock. After a move
the page shows what moved and an **Undo** button (the same as `bb undo`). The server takes only requests
with its own Host, its own Origin and the token, and it stops when the command exits (`bb map --open`
waits until you press Enter or Ctrl+C).

Saved pages (`--html`, shares, `--out`) and the MCP view stay read-only: they have no buttons.

In the terminal treemap, **d** moves the selected removable or review block to holding after you type
`remove 1 item` (Tab ticks "reinstall ok" for dependency folders, Esc cancels).

**Bytes read.** The scan and map spinners and the app's activity line now show files counted, bytes and
the rate (for example `12,345 files · 3.21 GB · 410 MB/s`). The file count no longer sits at 0 while busboy
sizes a big folder during the safety scan. Sizes come from file metadata (blocks on disk); busboy doesn't
read file contents.

## HTML views match busboy.sh (0.7.1)

The browser views now share one stylesheet, `assets/brand/theme.css`, inlined at render time into the map
page (Storage, Everything, By type and Stats tabs, `bb map --html`, `bb stats --html`) and into the MCP Apps
view (`ui://busboy/view.html`). It matches the busboy.sh landing page: white page, #111111 text, light
Geist-style type (font stacks only, nothing fetched), pill buttons and tabs. (0.7.2 removed the dark
window and pastel field and brought colour back; see above.)

The treemap uses four states taken straight from busboy's verdicts: solid grey for removable, a dashed
outline for needs review, white hatching on black for keep, and plain dark grey for anything busboy gives no
verdict (report-only included). Dotted tiles group the smaller items, and the selected tile turns white.
Green and amber appear only as the "safe to clear" and "to review" markers. Shared pages still redact the
home folder and still work offline.

The MCP Apps view also works again. Its script tag was never closed, so hosts showed "Waiting for busboy…".
It also shadowed `window.history`, which broke clicking into a folder.

## The full-screen app (0.7.0)

Run `bb` (or `busboy`) with no arguments in a terminal and busboy opens its own full-screen app, the way
Claude Code does:

- A header with the busboy mark, the version, a live line ("567.4 MB safe to clear · 500.0 MB in holding")
  and the folder you're in.
- A scrolling output area. Commands typed at the `❯` prompt run in-process and print exactly what the CLI
  prints: same output, same flags (`--json` too).
- `/` or Tab opens the Commands menu: help's groups and descriptions, fuzzy-filtered as you type,
  arrows and Enter to run. `rm` and `protect` fill the input so you can add a path.
- A few plain phrases work too, and the app shows what each one ran: "how much can I free?" is `now`,
  "clean up" is `quick --dry-run`, "what's in holding" is `status`, "what did you do" is `history`.
  This is a fixed list, not a model.
- The status line shows what's in holding, when it expires, when you last cleaned, and the keys.

Safety is the CLI's, unchanged. When `quick`, `clean`, `rm`, `restore`, `undo` or `empty` asks a
question, the question appears in the output and the input line answers it. `clean` still wants the typed
`remove N items`. Esc (or ctrl+c) while a command runs cancels it: a pending question is answered "no" and
a scan stops. Once you have confirmed a move, Esc does not interrupt it. `map` and `tree` open their own
full-screen views, and the app comes back when you quit them.

Keys: `/` or Tab commands · ↑↓ history (or move in the menu) · PgUp/PgDn or the wheel scroll ·
Esc cancel/close · ctrl+l clear · ctrl+c quit (when nothing is running).

Plain output stays the default everywhere else. The app opens only when stdin **and** stdout are terminals,
`TERM` isn't `dumb`, and there are no arguments. Every subcommand, `--json`, pipes and scripts behave exactly
as before. `bb --no-ui` or `BUSBOY_NO_UI=1` prints help instead of opening the app. `NO_COLOR` turns the app's
colours off. The smallest window it draws in is 56×14.

For docs and screenshots, `bb --app-frame 100x30 --keys 'now\r'` draws one frame after the keys and exits.
The keys really run, so use read-only commands on a real machine.
