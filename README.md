<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/busboy-mark-dark.svg">
    <img src="assets/brand/busboy-mark.svg" alt="busboy logo" width="160">
  </picture>
</p>

<h1 align="center">busboy</h1>

<p align="center">
  <a href="https://busboy.sh">Website</a> ·
  <a href="https://busboy.sh/docs/#commands">Commands</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

busboy finds the disk space AI coding agents leave behind on your Mac, and clears it with undo.

busboy cleans up your disk after agentic development: open worktrees with replicated node_modules and similar artifacts take up space on macOS, and a lot of that data is stale and redundant after you've shipped.

## Why

Coding agents such as Claude Code, Codex and Cursor create git worktrees, install packages and fill caches and build folders. Over time those leftovers take a lot of disk space, and it's hard to tell which ones are safe to remove.

busboy scans for them and checks each one: unpushed commits, uncommitted or untracked files, stashes, locks, running processes, and recent activity. It labels every item with a verdict and the reason for it. Cleaning moves items to a holding folder instead of deleting them, so you can put them back.

busboy runs on macOS 13 and later, on Apple silicon and Intel. The program is called `busboy`. The examples below use `bb`, a short alias for it. Homebrew, the install script and `make install` create the `bb` alias; after `go install` you can run `busboy`, or add `alias bb=busboy` to your shell.

## Install

These are the install methods for busboy v1.0.0 and later releases:

```sh
brew install burgoa-labs/tap/busboy                          # Homebrew
curl -fsSL https://busboy.sh/install | sh                    # install script
go install github.com/burgoa-labs/busboy/cmd/busboy@latest   # Go
```

From a checkout:

```sh
git clone https://github.com/burgoa-labs/busboy
cd busboy
make install    # builds busboy into ~/go/bin and adds the bb symlink next to it
```

Check the install:

```sh
bb --version
```

## Quickstart

```sh
bb now        # free disk, what's safe to clear, what's in holding, and the next step
bb review     # numbered list of items, with ids, sizes, paths and reasons
bb rm 3 7 --review 7f3a2c   # move items 3 and 7 from that bb review list to holding (asks first)
bb rm ~/notes/old-export    # move something busboy didn't flag, on purpose (asks first; bb undo puts it back)
bb undo       # put back the last batch that was moved to holding
bb status     # what's in holding, and what has expired
```

`bb now` doesn't move or delete your files. If an earlier move to holding was interrupted, it first settles that move.

`bb review` prints a review id with its numbered list (`review 7f3a2c`). Numbers go to `bb rm` together with that id; a stale id, or a number the list didn't show, is refused. Big cache, temp and log groups show their 5 largest items and a `+ N more` line; those items get no number until you list them with `bb review --all` (every item; with `--tier T`, every item in that section) or `bb review --category X`. The `+ N more` line prints the command to run, with the same `--config`, `--roots` and `--budget`.

Bare `bb` (no arguments, in a terminal) opens the full-screen app. With `--no-ui`, `BUSBOY_NO_UI=1` or no terminal it prints help instead.

## Verdicts

Every item `bb scan` lists gets one verdict, with the reasons for it:

| Verdict | Meaning |
| --- | --- |
| removable | busboy has proof it is safe to clear, for example every commit is on a remote and the tree is clean |
| review | probably fine, but a person should look first |
| keep | something says it holds work only you have: unpushed commits, uncommitted files, a lock, a running process |
| report_only | shown so you know about it; busboy never offers to remove it |

Decisions are deny-by-default: missing evidence or a check that failed means keep.

## Safety model

- **Holding, not deletion.** Cleaning moves items to `~/.busboy/holding` and keeps their original paths. Cleaning doesn't delete the items it moves.
- **Undo and restore.** `bb undo` puts back the last batch that was moved to holding. `bb restore <path>` puts back one item, and `bb restore` with no argument restores the newest batch. Neither asks, and neither overwrites: a path that is taken keeps the item in holding and is reported.
- **Only holding is ever deleted.** `bb empty` permanently deletes what is in `~/.busboy/holding`. It lists every batch and item it will delete, including interrupted deletes, and asks first (`--yes` skips the question). Items that have been emptied can't be brought back.
- **Expiry.** Batches in holding expire after 14 days (`holding_days`). Expired batches stay in holding until you run `bb empty --expired` or `bb empty`. With `"auto_empty_expired": true`, `bb quick` and `bb done` remind you about them; they never delete. An expired worktree that changed while it was held is kept.
- **Confirmation.** `bb clean`, `bb quick`, `bb rm` and `bb empty` show their plan and ask. Without a terminal and without `--yes` they print the plan and refuse with exit code 2, and with `--json` they never ask, even at a terminal (the plan is in the JSON; pass `--yes`); `--dry-run` only prints the plan. The only unattended move is `bb auto run` with `auto_quick` on, and it never deletes.
- **Checks right before each move.** busboy takes its lock before it builds the plan and holds it while it asks. Right before each item moves it checks again: the item is still the same file or folder with the same contents, and no pin or open dev session was added since the plan. Anything that changed is skipped and named, and the command exits 1.
- **Protection.** A project is protected while a dev session is open on it (`bb start` until `bb done`), or when it had a commit in the last 14 days or a change to a file or folder at its top level, not counting folders like `node_modules` (`protect_days`). Its linked worktrees are protected too. You can protect any path yourself with `bb protect <path>`. By default, `bb rm`, `bb clean` and `bb quick` refuse protected items. In a terminal, `bb rm` and `bb clean` can override protection for named paths with `--override-protection`, which asks you to type each path.
- **Recent worktrees.** A worktree created or changed in the last 7 days is kept (`worktree_recent_days`).
- **Dependency folders.** `node_modules`, `.venv`, `venv`, `vendor`, `Pods`, `.gradle` and Rust `target` are never part of `bb quick`, `bb clean` or `bb done`. They are removed only when you name them with `bb rm`, and the plan shows the reinstall command.
- **Space comes back in two steps.** Moving to holding is instant, but disk space is freed only when `bb empty` deletes the batch. Output says which: "moved to holding (space freed after bb empty)" or "deleted for good". Sizes are what busboy itself moved or deleted; `df` can differ because of APFS snapshots and clones, purgeable space, other programs and macOS temp cleanup.
- **Any path, on purpose.** `bb rm PATH` also takes a file or folder inside your home folder that no rule flags. The plan says "PATH (SIZE): busboy didn't flag this; you are choosing it." and asks first (no terminal: it needs `--yes`). It moves to holding, so `bb undo` and `bb restore` bring it back; only `bb empty` deletes it. A git repo with uncommitted or unpushed work gets a rescue bundle or patch first, and a symlink moves as the link itself (`LINK/.` or `LINK/` names the folder it points to). Always refused, with the reason: anything outside your home folder (unless a rule flags it), the home folder itself and every folder directly in it (`~/Documents`, `~/code`, `~/.config`, `~/node_modules` even with `--reinstall-ok`...), `~/.busboy`, `~/.ssh`, `~/.gnupg`, `~/.aws`, system data under `~/Library` (Keychains, Preferences, Mail, Messages, Photos, Mobile Documents and the like, and each app's own folder in `Containers`), other volumes, and protected or in-use items; also a folder that holds any of these (such as `~/Library/Application Support`), and another spelling of them on a volume that ignores case (`~/.SSH`). A `~` path names what the same full path names (`.`, `..` and a trailing slash included), and a path that can't be followed is refused, by `protect`, `unprotect` and `restore` too. Plans show every path in full. `--remember` saves the path in `~/.busboy/remembered.yaml` (names matched literally), and later scans list it as a review item that only `bb rm` moves; delete its line to forget it.

- **Temp folders and app data.** busboy also lists old entries you own in `/private/tmp` (also `/tmp`) and your user temp folder under `/private/var/folders`, and large app caches and offline data (Chrome's on-device model, Notion's offline cache, any other folder of 1 GB or more in `~/Library/Application Support` or `~/Library/Caches` no rule covers). They are review items only: never moved by `bb quick`, `bb clean` or `bb auto`, only by a `bb rm` pick. macOS clears unused temp files after 3 days, so busboy lists that space apart and takes no credit for it.

## Commands

| Command | What it does |
| --- | --- |
| `bb now` | Where things are now: free disk, safe to clean, holding, next step |
| `bb quick` | Shows the safe items, asks y/N, moves them to holding |
| `bb undo` | Puts back the last batch that was moved to holding |
| `bb start` | Starts a dev session: snapshots the disk and protects this project |
| `bb check` | Shows what the dev session added, and warns if space runs low |
| `bb done` | Ends the dev session and lists what it left behind, with `bb rm` ids |
| `bb scan` | Finds what's safe to clear and labels each item |
| `bb review` | Lists items with numbers and ids, to pick what to move |
| `bb map` | Explores the treemap, opens it in the browser or shares it |
| `bb tree` | Maps where your space went, in the terminal |
| `bb storage` | Shows used and free space on every disk |
| `bb volumes` | Lists other volumes: capacity only unless you allow them |
| `bb stats` | Lifetime savings: space freed, space in holding, time and cost estimates |
| `bb docker` | What Docker uses and could reclaim (read-only) |
| `bb rm <item>...` | Moves specific items to holding, by review number, id or path, including a path in your home that busboy didn't flag (never deletes) |
| `bb clean` | Moves safe-to-clear items to holding, after showing the plan |
| `bb protect` | Protects paths so nothing removes them by accident |
| `bb unprotect` | Removes manual protection from paths |
| `bb status` | Lists what's in holding, and what has expired |
| `bb history` | What busboy moved, restored and deleted, newest first |
| `bb restore` | Puts cleaned items back |
| `bb empty` | Permanently deletes holding to free the space |
| `bb auto` | Opt-in daily check that notifies you when there's a lot to clear (off by default) |
| `bb hooks` | Claude Code hooks: `bb start` on SessionStart, `bb done` on SessionEnd |
| `bb standby` | Hourly low-space warning (never scans, moves or deletes) |
| `bb access` | Explains Full Disk Access, which lets busboy read Mail and Messages |
| `bb paths` | Every path busboy checks, with its tier and whether the rule is on |
| `bb mcp` | Runs the read-only MCP server for AI agents |
| `bb report` | Drafts a problem report and, if you agree, opens a prefilled GitHub issue |
| `bb telemetry` | Anonymous error reports: off unless you turn them on |

Run `bb help <command>` for a command's flags. Most commands accept `--json`; `bb tree` (use `bb map --json`), `bb hooks`, `bb standby`, `bb auto on` and `off`, `bb volumes allow` and `deny`, and `bb mcp` do not. With `--json`, a command prints exactly one JSON object, with `ok: false` and an `error` on any failure.

Exit codes are 0 (done, declined, or nothing to do), 1 (failed, refused, partial, or done only in part) and 2 (a usage mistake, or a confirmation nobody could give). A partial scan (time budget, cancelled, unreadable folders) is reported as partial, exits 1 and never leads to a move. `--budget 0` means no time limit.

## Using busboy with agents

`bb mcp` runs a read-only MCP server over stdio. An agent can look and explain, but it can't move or delete anything through MCP. Agents that act do it through the CLI, and `bb rm` moves nothing without `--yes` when there's no terminal.

```sh
# Claude Code
claude mcp add --scope user busboy -- bb mcp
```

```toml
# Codex: ~/.codex/config.toml
[mcp_servers.busboy]
command = "bb"
args = ["mcp"]
```

Cursor, `~/.cursor/mcp.json`:

```json
{ "mcpServers": { "busboy": { "command": "bb", "args": ["mcp"] } } }
```

Tools:

| Tool | What it returns |
| --- | --- |
| `scan` | What's safe to clear, using your rules (`~/.busboy/config.yaml`) or the built-in ones |
| `storage` | Used and free space on every disk |
| `map` | Folder sizes, one level at a time |
| `clean_plan` | A cleanup plan as a dry run; moves nothing |
| `session_status` | Open dev sessions and protection |
| `stats` | Lifetime savings |
| `docker_report` | What Docker uses and could reclaim |
| `auto_status` | Whether the daily check is on, and its last run |
| `volumes` | Other volumes and whether busboy may look inside them |
| `report_issue` | A problem report and a prefilled issue link; files and opens nothing |

For scripts, use `--json`, for example `bb review --json`.

## Configuration

Settings live in `~/.busboy/settings.json`. Every key is optional. Defaults:

```json
{
  "holding_days": 14,
  "auto_empty_expired": false,
  "protect_days": 14,
  "worktree_recent_days": 7
}
```

- `holding_days`: days before a batch in holding expires. `-1` means never.
- `auto_empty_expired`: when `true`, `bb quick` and `bb done` remind you about expired batches. It never deletes; run `bb empty --expired`.
- `protect_days`: the recent-activity window for project protection. `-1` turns it off.
- `worktree_recent_days`: worktrees created or changed within this many days are kept. `"off"` turns it off.
- `update_check`: set to `false` to turn off the daily update check.
- `error_reports`: set by `bb telemetry on` or `off`.

Your own scan rules go in `~/.busboy/config.yaml` (or a file named with `--config`); without one, busboy uses the built-in rules in [`examples/default.yaml`](examples/default.yaml). `bb paths` lists the rules busboy uses (your config if you have one); `bb paths --default` lists the built-in rules. A rules file is checked strictly:

- YAML or JSON. An unknown field, a missing or duplicate category id, or an unknown safety class or verdict is an error, and busboy stops instead of guessing.
- Each category has a safety class from `S0` (your own data) to `S4`. Only `S1` (regenerable, like caches and build output) may have the verdict `removable`; anything else is `review` or `report_only`.
- A category can only make a result more cautious. The engine's checks always win: unpushed commits, uncommitted or untracked files, stashes, locks, running processes and failed checks keep an item even when a category says `removable`.
- Config, auth and credential files are never listed as removable, whatever a rule says.

## Reference

The full command reference, every verdict and reason, and the configuration format are in the docs at [busboy.sh/docs](https://busboy.sh/docs/): [commands](https://busboy.sh/docs/#commands), [safety and undo](https://busboy.sh/docs/#safety) and [configuration](https://busboy.sh/docs/#config). `bb help <command>` prints the same command help in your terminal.

## Privacy

busboy does its work on your Mac. Scans of git worktrees ask GitHub about pull requests through the `gh` command, if `gh` is installed and signed in. They first ask `gh auth status` which hosts `gh` is signed in to (never with `--show-token`), and only ever ask those hosts, about the repos named by the checkout's remotes (every fetch and push URL), their fork parents and `GH_REPO`; `ssh -G` reads your ssh config, without connecting, to find the host behind an ssh alias. Any open pull request from a branch with the checkout's name keeps it, whoever opened it; the reason says whether it is yours. When a remote is on a host `gh` isn't signed in to, or a check can't be made, the checkout is kept and the reason says so. `bb scan --fetch` runs `git fetch` first. Three more features can touch the network:

- **Update notice.** Once a day, on an interactive run, busboy asks GitHub for the latest release and prints a one-line notice on stderr if a newer version exists. It is a notice, not a command: there is no `bb update`. It never updates itself, and it doesn't run with `--json`, in `bb mcp`, or through a pipe. Turn it off with `"update_check": false` in settings, `BUSBOY_NO_UPDATE_CHECK=1`, `DO_NOT_TRACK=1`, or in CI.
- **`bb report`.** Prints a problem report built only from fields busboy defines: its version, OS and chip, Go version, how it was installed, relevant settings, and the last error it recorded (command name, its own flag names, an error kind, exit code, time, and for a crash the function names, with source file names and line numbers). It never includes paths, URLs, folder, repo or branch names, argument values or error text. `--scan` adds a scan summary in which items and repos appear only as salted hashes. `--include-names` adds each scan item's path, branch, repo and label. busboy then asks before opening a prefilled GitHub issue in your browser. The report is part of that link, so GitHub receives it when the page opens. Nothing is posted until you submit the issue yourself. Use `--print` to only print the report.
- **Error reports (`bb telemetry`).** Off by default, and busboy never asks on its own: only `bb telemetry on` turns them on. When on, an error sends only the busboy version, OS and chip, the command name, an error kind, the exit code and a random install id. Never paths, names, flags, sizes, stack frames or error text. `DO_NOT_TRACK=1`, `BUSBOY_NO_TELEMETRY=1` or CI turns them off whatever the setting says. Builds without a report endpoint, including `go install` and builds from a checkout, never send reports.

The last error is kept on your computer only, in `~/.busboy/last-error.json`, for `bb report`.

## Contributing

Bug reports and ideas are welcome as [GitHub issues](https://github.com/burgoa-labs/busboy/issues). `bb report` drafts a report you can attach to one.

To build and test:

```sh
make build
make test     # go vet and go test
```

## License

busboy is licensed under the [Functional Source License, Version 1.1, MIT Future License (FSL-1.1-MIT)](LICENSE.md). © 2026 Burgoa Labs LLC.

You can use busboy for free, including at work. Until a release becomes available under the MIT license, you may not make busboy available to others as part of a competing commercial product or service, for example by reselling busboy or offering a product built on it, without a commercial agreement with Burgoa Labs LLC. Each release becomes available under the MIT license two years after it is released, on the second anniversary of the date that version was made available.
