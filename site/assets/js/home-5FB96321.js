import{a as W,b as e,c as fe,d as ye,e as me}from"./shared-WSDYC33V.js";var i=n=>n==null||n===!1?"":String(n),f=n=>n==null?void 0:n===!0||n===!1?String(n):n,A=n=>Array.isArray(n)?n:[],k="#EDEDED",F="#9A9A9A",Ue={light:{bg:"#FFFFFF",fg:"#111111",muted:"#5C5C5C",line:"#E8E8E8",wash:"#F2F2F2",card:"#FAFAFA",ctl:"#8A8A8A",pill:"#EDEDED",dot:"#A8A8A8",inv:"#111111",invFg:"#FFFFFF",scheme:"light"},dark:{bg:"#111111",fg:"#F2F2F2",muted:"#A3A3A3",line:"#262626",wash:"#1E1E1E",card:"#161616",ctl:"#6B6B6B",pill:"#242424",dot:"#5E5E5E",inv:"#F2F2F2",invFg:"#111111",scheme:"dark"}},G=[{id:"brew",label:"Homebrew",cmd:"brew install burgoa-labs/tap/busboy"},{id:"curl",label:"curl",cmd:"curl -fsSL https://busboy.sh/install | sh"},{id:"go",label:"Go",cmd:"go install github.com/burgoa-labs/busboy/cmd/busboy@latest"}];var m="#FFFFFF",oe="#E6E7EA",c="#878A94",we="#7FD3A4",U="#E3B26A",O=n=>n?[n[0],n[1]||oe,n[2]?600:400]:["",oe,400],p=(...n)=>{let[o,t,s]=O(n[0]),[r,l,g]=O(n[1]),[d,x,u]=O(n[2]),[b,v,E]=O(n[3]),[Q,D,J]=O(n[4]),[fA,fB,fC]=O(n[5]);return{a:o,ca:t,wa:s,b:r,cb:l,wb:g,c:d,cc:x,wc:u,d:b,cd:v,wd:E,e:Q,ce:D,we:J,f:fA,cf:fB,wf:fC}},T=()=>p(),
BParts=["a","b","c","d","e","f"],
BHang=(row, valuePart)=>{
  const prefix=BParts.slice(0,BParts.indexOf(valuePart)).map(part=>row[part]).join("");
  return Object.assign(row,{indent:prefix.length});
},
BPath=(row, part, path, {hang,shortPath,pathWidth=35,labelPart,layout}={})=>Object.assign(hang?BHang(row,part):row,{pathPart:part,path,shortPath,pathWidth,labelPart,layout}),
BPathTail=(path,width)=>{
  if(path.length<=width)return path;
  const [parent,name]=path.split("/").slice(-2);
  const tail="…/"+parent+"/"+name;
  if(tail.length<=width)return tail;
  if(name.length+2<=width)return "…/"+name;
  const prefix="…/"+parent+"/…";
  return prefix.length<width/2?prefix+name.slice(-(width-prefix.length)).replace(/^-+/,""):BMiddle(path,width);
},
BHelpColumns=(prefix,description)=>Object.assign(BHang(p(prefix,description),"b"),{
  layout:prefix[0].length>25?"help-columns bb-demo-help-wide":"help-columns"
}),
BHelpLine=(line)=>{
  // The longest flag labels have only one space before the description.
  const prefix=line.match(/^  \S.*? {2,}busboy .*? {2,}(?=\S)|^  \S.*? {2,}(?=\S)|^  --(?:budget duration|override-protection) |^Usage: |^  - |^ {3,}(?=\S)/)?.[0];
  return prefix?BHelpColumns([prefix],[line.slice(prefix.length)]):p([line]);
},
BMiddle=(value, width)=>{
  const chars=Array.from(value);
  if(chars.length<=width)return value;
  const left=Math.floor(width/2);
  return chars.slice(0,left).join("")+"…"+chars.slice(-(width-left-1)).join("");
},
BEmoji=(value)=>value.replace(/^(📋|🧹|👀|✅|📦|🔒) /u,""),
BRenderText=(value)=>/^(📋|🧹|👀|✅|📦|🔒) /u.test(value||"")
  ? [e("span",{class:"bb-emoji"},Array.from(value)[0])," ",BEmoji(value)]
  : i(value),
C=n=>n>=1e3?(n/1e3).toFixed(1)+" GB":n.toFixed(1)+" MB",P=n=>n+(n===1?" item":" items"),BBI=[{k:"cdc",mb:231.5,p:"~/Library/Application Support/Claude/Cache",c:"ai.claude_desktop_cache",l:"Claude desktop app cache",v:"r",id:"8c41f0a2"},{k:"cdcc",mb:118.2,p:"~/Library/Application Support/Claude/Code Cache",c:"ai.claude_desktop_cache",l:"Claude desktop app cache",v:"r",id:"e07b93d5"},{k:"cxc",mb:96.7,p:"~/.codex/cache/blob",c:"ai.codex_cache",l:"Codex cache and temp",v:"r",id:"5d2ac618"},{k:"cl1",mb:64.3,p:"~/Library/Logs/Claude/mcp-server-github.log",c:"ai.claude_desktop_logs",l:"Claude desktop app logs",v:"r",id:"b96f0e47"},{k:"cl2",mb:29.8,p:"~/Library/Logs/Claude/mcp-server-filesystem.log",c:"ai.claude_desktop_logs",l:"Claude desktop app logs",v:"r",id:"31e8d7ac"},{k:"cul",mb:17.4,p:"~/Library/Application Support/Cursor/logs/20260101T090000",c:"ai.cursor_logs",l:"Cursor logs",v:"r",id:"f4a1263b"},{k:"cdg",mb:9.5,p:"~/Library/Application Support/Claude/GPUCache",c:"ai.claude_desktop_cache",l:"Claude desktop app cache",v:"r",id:"7a3c5e90"},{k:"go",mb:287.3,p:"~/Library/Caches/go-build",c:"caches.go_build",l:"Go build cache",v:"r",id:"0e6b4d1f"},{k:"pnpm",mb:168.9,p:"~/Library/pnpm/store",c:"caches.pnpm",l:"pnpm store",v:"r",id:"a2f97c35"},{k:"bun",mb:43.8,p:"~/.bun/install/cache",c:"caches.bun",l:"Bun install cache",v:"r",id:"6c08e2b4"},{k:"pw",mb:1624.3,p:"~/Library/Caches/ms-playwright",c:"caches.user",v:"v",id:"d35a91e6"},{k:"gg",mb:1187.6,p:"~/Library/Caches/Google",c:"caches.user",v:"v",id:"49f2b70c"},{k:"hb",mb:642.1,p:"~/Library/Caches/Homebrew",c:"caches.user",v:"v",id:"c81e4a5d"},{k:"cs1",mb:4.1,p:"~/.codex/sessions/2026/01/02",c:"ai.codex_sessions",l:"Codex session transcripts",v:"v",id:"2b7d06f3"},{k:"cs2",mb:3.6,p:"~/.codex/sessions/2026/01/03",c:"ai.codex_sessions",l:"Codex session transcripts",v:"v",id:"95c3e81a"},{k:"cs3",mb:3.2,p:"~/.codex/sessions/2026/01/04",c:"ai.codex_sessions",l:"Codex session transcripts",v:"v",id:"e6a0f42c"},{k:"cs4",mb:2.6,p:"~/.codex/sessions/2026/01/05",c:"ai.codex_sessions",l:"Codex session transcripts",v:"v",id:"1f84b9d7"},{k:"wt1",mb:1231.8,p:"~/code/web-app/.worktrees/agent-billing",c:"",v:"k",pr:1,why:"PR #142 is open · project files changed in the last 14 days",id:"3e9a07c1"},{k:"npm",mb:1214.6,p:"~/.npm/_cacache",c:"caches.npm",l:"npm cache",v:"k",id:"54b2c30d"},{k:"wt2",mb:768.2,p:"~/code/web-app/.worktrees/agent-onboarding",c:"",v:"k",pr:1,why:"project files changed in the last 14 days",id:"c5d61f28"},{k:"cua",mb:96.3,p:"~/Library/Application Support/Cursor/Cache",c:"ai.cursor_app_cache",l:"Cursor app cache",v:"k",id:"8f2e5b71"},{k:"cuc",mb:61,p:"~/Library/Application Support/Cursor/Code Cache",c:"ai.cursor_app_cache",l:"Cursor app cache",v:"k",id:"0b9d4c6e"},{k:"cug",mb:28.6,p:"~/Library/Application Support/Cursor/GPUCache",c:"ai.cursor_app_cache",l:"Cursor app cache",v:"k",id:"6a13f8d2"},
{k:"cxp",mb:24.5,p:"~/.codex/cache/pinned",c:"ai.codex_cache",l:"Codex cache and temp",v:"r",pr:1,why:"protected by you (bb unprotect ~/.codex/cache/pinned)",id:"2c1ab789"},
{k:"next",mb:84.2,p:"~/code/web-app/.next",c:"dev.build_artifacts",l:"Build artifacts",v:"k",pr:1,why:"A program is running in this project (likely a dev server), so busboy won't clear this until it stops · project files changed in the last 14 days",id:"605248a1"}],BHELD0=["go","pnpm","bun"],BAI=["ai.claude_code_cache","ai.claude_code_statsig","ai.claude_code_todos","ai.claude_code_transcripts","ai.claude_code_file_history","ai.claude_desktop_cache","ai.claude_desktop_logs","ai.codex_cache","ai.codex_logs","ai.codex_sessions","ai.cursor_app_cache","ai.cursor_cached_data","ai.cursor_logs","ai.cursor_worktrees","ai.conductor_workspaces","ai.windsurf_cache","ai.openclaw_leftovers"],BHG=[["Everyday",[["now","Where things are now: free disk, safe to clean, holding, next step"],["quick","Clean the safe items: shows the plan, asks y/N, moves them to holding"],["undo","Put back the last batch that was moved to holding"]]],["Dev sessions",[["start","Start a dev session: snapshot the disk and protect this project"],["check","See what the dev session added, and warn if space runs low"],["done","End the dev session: what it left behind and what's safe to clear"]]],["Look around",[["scan","Find what's safe to clear"],["review","List items with numbers and ids, to pick what to remove"],["map","Explore the treemap, open it in the browser or share it"],["tree","Map where your space went, in the terminal"],["storage","Show used and free space on every disk"],["volumes","Other volumes: capacity only unless you allow them (report only)"],["stats","Lifetime savings: space freed, in holding, time and cost estimates"],["docker","What Docker uses and could reclaim (read-only)"]]],["Clean up",[["rm","Move specific items to holding (never deletes)"],["clean","Move safe-to-clear items to holding (plan first)"],["protect","Protect paths so nothing removes them by accident"],["unprotect","Remove manual protection from paths"],["status","List what's in holding, and what has expired"],["history","What busboy moved, restored and deleted, newest first"],["restore","Put cleaned items back"],["empty","Permanently delete holding to free the space"]]],["Setup",[["auto","Opt-in daily check: notify when there's a lot to clear (off by default)"],["access","Let busboy read Mail and Messages: Full Disk Access for your terminal"],["paths","Every path busboy checks, with tier and on/off state"],["mcp","Run the MCP server for AI agents (read-only)"],["report","Draft a redacted problem report and, if you say so, a prefilled GitHub issue"],["telemetry","Anonymous error reports: off unless you turn them on"],["help","Show help for a command, or 'busboy help tips'"]]]],
// Command help captured from bb help <command>.
BHELP={
  "access": "Let busboy read Mail and Messages: Full Disk Access for your terminal.\n\nUsage: busboy access [--check] [--json]\n\nmacOS hides Mail, Messages, Safari and a few other folders unless the terminal app running busboy has Full Disk Access.\nbb access explains this and opens System Settings > Privacy & Security > Full Disk Access.\nFull Disk Access applies to everything run in that terminal app, not just busboy.\nbb access --check reports granted or not by trying to read those folders. It opens nothing and never reads the TCC database.\n\nFlags:\n  --check           report granted or not, without opening anything\n  --json            machine-readable output\n\nExamples:\n  bb access\n  bb access --check --json",
  "auto": "Opt-in daily check: notify when there's a lot to clear (off by default).\n\nUsage: busboy auto [status|on|off|run] [flags]\n\non writes ~/Library/LaunchAgents/sh.busboy.auto.plist and loads it: a check every day at auto_time (default 10:00).\nA run notifies when safe to clear is over auto_notify_safe_gb (1 GB) or free space is under auto_low_free_pct (10%) or\nauto_low_free_gb (20 GB), and writes ~/.busboy/auto/last.json. With auto_quick: true in ~/.busboy/settings.json it also\nmoves safe-to-clear items to holding (undo with bb undo); never review items, dependency folders, or emptying holding.\n\nFlags:\n  --time HH:MM      with on: the daily time (saved as auto_time)\n  --dry-run         with on/off: print the plist and launchctl step, change nothing; with run: check only\n  --json            with status/run: machine-readable output\n\nExamples:\n  bb auto on --time 09:30\n  bb auto on --dry-run\n  bb auto status\n  bb auto run\n  bb auto off",
  "check": "See what the dev session added, and warn if space runs low.\n\nUsage: busboy check [flags]\n\nCompares now with the snapshot from bb start. Read-only.\n\nFlags:\n  --project path    which open session (default: this project)\n  --quiet           say nothing unless free space is low (for the hourly check)\n  --json            machine-readable output\n\nExamples:\n  bb check",
  "clean": "Move safe-to-clear items to holding (plan first).\n\nUsage: busboy clean [path...] [flags]\n\nPrints the plan by default; in a terminal it then asks you to type \"remove N items\" before moving anything.\nA worktree or repo with unpushed commits or uncommitted changes gets a rescue bundle or patch in ~/.busboy/rescue first.\nEach item is re-checked right before it moves; anything that changed is skipped.\nItems go to ~/.busboy/holding on the same disk: instant, undoable, and no space freed until empty.\n\nFlags:\n  --yes             move without asking\n  --dry-run         only print the plan, never ask\n  --include-review  also move review items\n  --json            machine-readable plan or result\n  --budget duration time limit for the scan (default 90s, e.g. 30s)\n  --config file     use a custom rule file\n  --roots a,b       folders to search for worktrees\n  --override-protection allow explicitly named protected items after typing each path at a terminal\n  --lang en|es      language for scan labels and messages\n\nExamples:\n  busboy clean\n  busboy clean --yes",
  "docker": "What Docker uses and could reclaim (read-only).\n\nUsage: busboy docker [flags]\n\nAsks the docker CLI (docker info, docker system df, compose labels). Never prunes.\nShows the status (not installed, daemon not running, not responding, running), the disk image size vs limit,\nand usage by compose project. Every docker call has a hard timeout that kills its process group.\nReclaimable uses Docker's own prune estimates. Compose Unused sums full object sizes, including shared image layers.\n\nFlags:\n  --all             list every image, container and volume\n  --timeout 15s     how long to wait for Docker\n  --json            machine-readable output\n\nExamples:\n  bb docker\n  bb docker --json",
  "done": "End the dev session: what it left behind and what's safe to clear.\n\nUsage: busboy done [flags]\n\nLists new or grown items with their bb rm ids. Never moves anything, and closes the session.\n\nFlags:\n  --project path    which open session\n  --keep-open       don't close the session\n  --json            machine-readable output\n\nExamples:\n  bb done",
  "empty": "Permanently delete holding to free the space.\n\nUsage: busboy empty [batch...] [flags]\n\nThe only command that deletes, and only inside ~/.busboy/holding. Asks first.\n--expired deletes only batches past holding_days; a held worktree that changed while held is kept.\n\nFlags:\n  --expired         only expired batches (holding_days, default 14)\n  --older 7d        only batches older than this (7d, 12h, 2w)\n  --yes             don't ask\n  --json            machine-readable output\n\nExamples:\n  busboy empty --expired\n  busboy empty --older 7d",
  "help": "Show help for a command, or 'busboy help tips'.\n\nUsage: busboy help [command|tips]\n\nExamples:\n  busboy help clean\n  busboy help tips",
  "history": "What busboy moved, restored and deleted, newest first.\n\nUsage: busboy history [flags]\n\nRead from the append-only log ~/.busboy/clean.log. Read-only.\n\nFlags:\n  --limit N         how many events (default 30, 0 = all)\n  --all             also show skips, warnings and crash-recovery notes\n  --json            machine-readable output\n\nExamples:\n  bb history\n  bb history --all --limit 0 --json",
  "map": "Explore the treemap, open it in the browser or share it.\n\nUsage: busboy map [folder] [flags]\n\nIn a terminal: the treemap (arrows move, Enter or click opens, Esc back) with o open in browser,\ns share (PNG, HTML for a friend, copy for an agent), r reveal in Finder, d move to holding, q quit. Shares go to ~/.busboy/share.\no and --open serve a live page on 127.0.0.1 while busboy runs: tick green or amber blocks and Move to holding\n(you type remove N items; same rules and undo as busboy rm). Saved pages and shares are read-only.\nPiped: prints the text treemap and the page path, opens nothing.\n\nFlags:\n  --open            open the live page in the browser now; Enter or Ctrl+C stops it\n  --png file        save a PNG of the treemap, no UI\n  --html file       save an offline page to share, no UI (home shown as ~)\n  --no-redact       keep full paths and usernames in shares\n  --out file        write the page here and print its path\n  --no-scan         faster, without safe-to-clear labels\n  --depth N         folder levels to keep (default 6)\n  --no-open         write the local HTML page without opening the interactive screen\n  --json            print the map as JSON\n  --budget duration time limit for the folder walk (default 90s, 0 for unlimited)\n  --lang en|es      language for scan labels and messages\n  --config file     use a custom rule file\n  --roots a,b       folders to search for worktrees\n  --frame WxH       print one terminal frame and exit\n  --keys keys       with --frame, apply keys first (\\r for Enter, \\e for Esc)\n\nExamples:\n  busboy map\n  busboy map ~/code --open\n  busboy map --png ~/Desktop/disk.png",
  "mcp": "Run the MCP server for AI agents (read-only).\n\nUsage: busboy mcp\n\nGives Claude Code, Codex, Cursor and Claude Desktop the scan, storage, map and\nclean_plan tools, with text and image charts. It never moves or deletes anything.\n\nSetup:\n  Claude Code     claude mcp add --scope user busboy -- busboy mcp\n  Codex           ~/.codex/config.toml:  [mcp_servers.busboy]  command = \"busboy\"  args = [\"mcp\"]\n  Cursor          ~/.cursor/mcp.json:  {\"mcpServers\": {\"busboy\": {\"command\": \"busboy\", \"args\": [\"mcp\"]}}}\n  Claude Desktop  same block in ~/Library/Application Support/Claude/claude_desktop_config.json,\n                  with the full path, e.g. \"/Users/you/go/bin/busboy\"",
  "now": "Where things are now: free disk, safe to clean, holding, next step.\n\nUsage: busboy now [flags]\n\nA short report, about ten lines. Read-only.\n\nFlags:\n  --json            machine-readable output\n  --budget duration time limit for the scan (default 90s, e.g. 30s)\n  --config file     use a custom rule file\n  --roots a,b       folders to search for worktrees\n\nExamples:\n  bb now\n  bb now --json",
  "paths": "Every path busboy checks, with tier and on/off state.\n\nUsage: busboy paths [flags]\n\nThe same list as docs/PATHS.md. Rules that ship off can be turned on in ~/.busboy/config.yaml.\n\nFlags:\n  --json            machine-readable output\n  --markdown        print docs/PATHS.md\n  --default         built-in rules only\n\nExamples:\n  bb paths\n  bb paths --json",
  "protect": "Protect paths so nothing removes them by accident.\n\nUsage: busboy protect [path...] [--list]\n\nProtected items stay out of cleanup plans. See bb help rm or bb help clean for the interactive override.\nProjects with an open session, or with commits or file changes in the last 14 days, are protected automatically.\nChange the window with \"protect_days\" in ~/.busboy/settings.json (-1 turns it off).\nSeparately, a worktree created or changed in the last 7 days is always Keep. Change that with \"worktree_recent_days\"\n(1 or more; only the string \"off\" turns it off; 0, negative or unreadable values fall back to 1 day or the default).\nbb unprotect <path> removes a manual protection.\n\nFlags:\n  --list            show pinned paths and open sessions\n  --json            machine-readable output\n\nExamples:\n  bb protect ~/code/app\n  bb protect --list",
  "quick": "Clean the safe items: shows the plan, asks y/N, moves them to holding.\n\nUsage: busboy quick [flags]\n\nOnly safe-to-clear items move. Review items are left alone (use bb review and bb rm).\nUndo with bb undo.\n\nFlags:\n  --yes             move without asking\n  --dry-run         only show the plan\n\nExamples:\n  bb quick\n  bb quick --dry-run",
  "report": "Draft a redacted problem report and, if you say so, a prefilled GitHub issue.\n\nUsage: busboy report [flags]\n\nShows busboy's version, OS, chip, Go version, settings and the last error busboy recorded (~/.busboy/last-error.json):\nthe command and busboy's own flag names, an error kind, the exit code, and for a crash its function names.\nOnly fields busboy defines: never paths, URLs, folder, repo or branch names, argument values or error text.\n--scan adds the items bb scan would list, with reason codes, sizes and counts, items and repos as salted hashes.\nStale registration IDs are salted hashes of the owner repository path plus the registered worktree path.\nIt runs offline from the filesystem alone (no git, no GitHub), so every verdict in it is \"unknown\":\nRun bb scan for real verdicts.\nCategories that require gitignored paths omit candidates whose ignore status is unknown offline.\nThe warning code report_scan_gitignore_unknown indicates that candidates were omitted.\n--include-names adds each item's path, branch, repo and label, and never error text or evidence.\nPrints the whole report, then asks before opening a prefilled issue in the browser. Nothing is sent by busboy;\nyou read it and submit it. A report too long for a link is cut, and the full one is saved in ~/.busboy/reports to attach.\nWithout a terminal it prints the report and the link and opens nothing.\n\nFlags:\n  --print           just print the report: no question, no browser\n  --yes             open the prefilled issue without asking (terminal only)\n  --scan            include a scan summary (codes, sizes, counts, hashes; verdicts are always \"unknown\")\n  --include-names   add each scan item's path, branch, repo and label\n  --json            machine-readable output; opens nothing\n\nExamples:\n  bb report\n  bb report --print\n  bb report --scan --json",
  "restore": "Put cleaned items back.\n\nUsage: busboy restore [batch|path]\n\nWith no argument it restores the newest batch. It never overwrites anything.\n\nExamples:\n  busboy restore\n  busboy restore ~/code/app-worktrees/feat-x",
  "review": "List items with numbers and ids, to pick what to remove.\n\nUsage: busboy review [flags]\n\nEach line has a number, a stable id, the size, the path and the category or reason.\nNumbers and ids work with bb rm while the item is unchanged. The list is saved in ~/.busboy/review.json.\n\nFlags:\n  --category X      only this category (e.g. logs.old)\n  --tier T          only removable, review, protected, reinstall, report or keep\n  --json            machine-readable output\n  --budget duration time limit for the scan (default 90s, e.g. 30s)\n  --config file     use a custom rule file\n  --roots a,b       folders to search for worktrees\n\nExamples:\n  bb review\n  bb review --tier review\n  bb review --json",
  "rm": "Move specific items to holding (never deletes).\n\nUsage: busboy rm <number|id|path>... [flags]\n\nTakes numbers or ids from bb review, or paths. Shows the plan and asks first.\nRefuses keep and report items, anything on another volume, and items that changed since bb review.\nWithout --yes and without a terminal it refuses, so scripts and agents must pass --yes on purpose.\nDependency folders (node_modules, .venv, venv, vendor, Pods, .gradle, Rust target) need a reinstall to come back.\nThey are removed only on purpose, by naming them here. The plan shows the reinstall command.\nWithout a terminal or with --json, --yes also needs --reinstall-ok for them; otherwise rm refuses with exit code 2.\nProtection still applies on top.\nNothing is deleted: items go to ~/.busboy/holding. Only bb empty deletes, and only from holding.\n\nFlags:\n  --yes             move without asking\n  --dry-run         only show what would move\n  --reinstall-ok    state that you mean to remove a dependency folder (needed with --yes outside a terminal or with --json)\n  --json            machine-readable output\n  --budget duration time limit for the scan (default 90s, e.g. 30s)\n  --config file     use a custom rule file\n  --roots a,b       folders to search for worktrees\n  --override-protection allow explicitly named protected items after typing each path at a terminal\n\nExamples:\n  bb rm 3 7\n  bb rm 3a9f01c2 --dry-run --json\n  bb rm ~/code/app/.next --yes",
  "scan": "Find what's safe to clear.\n\nUsage: busboy scan [flags]\n\nFinds old agent worktrees, caches, build output and old downloads, and labels each one:\n  safe to clear     proven rebuildable, or its work is already on GitHub\n  held back         removable items protected from cleanup\n  review            probably fine; check first\n  just so you know  shown for awareness; never cleaned\n  keep              holds work that exists nowhere else\n\nFlags:\n  --all             also list empty (0 B) items\n  --json            machine-readable output\n  --fetch           update remote branch info first\n  --roots a,b       folders to search for worktrees\n  --config file     your own rules (see examples/default.yaml)\n  --budget duration time limit for the scan (default 90s, e.g. 30s)\n  --lang en|es      language for scan labels and messages\n\nExamples:\n  busboy scan\n  busboy scan --json | jq .",
  "start": "Start a dev session: snapshot the disk and protect this project.\n\nUsage: busboy start [label] [flags]\n\nThe project is the git root of the current folder, or --project. One open session per project.\nWhile it is open, everything under the project is protected.\n\nFlags:\n  --project path    project folder\n  --json            machine-readable output\n\nExamples:\n  bb start\n  bb start \"adding payments\"",
  "stats": "Lifetime savings: space freed, in holding, time and cost estimates.\n\nUsage: busboy stats [flags]\n\nBuilt from holding manifests and the append-only event log in ~/.busboy/clean.log. Read-only.\nFreed for good (emptied) and in holding are kept separate. Time saved and storage cost are estimates.\nStorage cost stays unset until you set a price: bb stats --price-per-gb 0.02, or stats_price_per_gb in ~/.busboy/settings.json.\nTime per item defaults to 2 minutes; change stats_minutes_per_item in settings.json.\n\nFlags:\n  --json            machine-readable output\n  --open            open the HTML Stats view in the browser\n  --html file       save the HTML Stats view\n  --png file        save a PNG of the stats\n  --price-per-gb X  set your storage price per GB\n\nExamples:\n  bb stats\n  bb stats --json\n  bb stats --open",
  "status": "List what's in holding, and what has expired.\n\nUsage: busboy status [flags]\n\nBatches expire after holding_days (default 14) in ~/.busboy/settings.json. Expired batches stay until you run bb empty --expired.\nNothing is deleted automatically unless you set \"auto_empty_expired\": true (then bb quick and bb done empty expired batches first).\n\nFlags:\n  --json            machine-readable output\n\nExamples:\n  bb status\n  bb status --json",
  "storage": "Show used and free space on every disk.\n\nUsage: busboy storage [flags]\n\nOther disks only get their size read. ≈ marks busboy's own count of the files.\n\nFlags:\n  --quick           skip the safe-to-clear check (faster)\n  --by-type         chart caches, dependencies, Docker… with the biggest items\n  --json            machine-readable output\n  --lang en|es      language for scan labels and messages\n  --config file     use a custom rule file\n\nExamples:\n  busboy storage\n  busboy storage --by-type",
  "telemetry": "Anonymous error reports: off unless you turn them on.\n\nUsage: busboy telemetry [on|off|status] [--json]\n\nOn an error, a report holds only the busboy version, OS and chip, the command name (no arguments),\nan error kind, the exit code and a random install id. Never paths, names, flags, sizes, stack frames or error text.\nbusboy asks once, on the first run in a terminal; no answer means off. Stored as error_reports in ~/.busboy/settings.json.\nDO_NOT_TRACK=1, BUSBOY_NO_TELEMETRY=1 or CI turns reports off whatever the setting. Builds without a report endpoint never send.\nThe last error is always kept on this computer only (~/.busboy/last-error.json) for bb report.\n\nFlags:\n  --json            machine-readable status\n\nExamples:\n  bb telemetry\n  bb telemetry off\n  bb telemetry on",
  "tips": "Tips:\n  Before a session  busboy storage            check there's room for new worktrees and installs\n  During a session  busboy tree               keep it open in a side terminal while agents work\n  After a session   busboy clean              once your PRs merge: check the plan, then --yes\n  Two weeks later   busboy empty --expired    free holding older than holding_days (14) once nothing is missed\n  Docker            busboy docker             what Docker could reclaim, with the prune commands to run yourself\n  Quick check       busboy now                free disk, safe to clean, holding, and what to do next\n  Quick clean       busboy quick              plan of the safe items, y/N, moved to holding\n  Oops              busboy undo               put the last batch back\n  Dependencies      busboy rm <path>          node_modules and friends go only when you name them; the plan shows the reinstall command\n  Locked folders    busboy access             Mail and Messages show a lock until your terminal has Full Disk Access\n  Something wrong?  busboy report             a problem report (no paths, names or error text); asks before opening an issue\n\nUpdates:\n  Once a day, in a terminal, busboy asks GitHub for the latest release and prints one line on stderr when\n  there is a newer one. Never with --json or in mcp, and it never updates itself. Off: \"update_check\": false\n  in ~/.busboy/settings.json, BUSBOY_NO_UPDATE_CHECK=1, DO_NOT_TRACK=1, or CI=true.\n\nDev sessions:\n  busboy start \"label\"          snapshot now and protect this project\n  busboy check                  what grew since start, and low-space warning\n  busboy done                   what the session left behind, with rm ids; moves nothing\n\nSnippet for AGENTS.md / CLAUDE.md:\n  ## Disk space (busboy)\n  - Before big installs, new worktrees or builds, run `bb check` (or `bb now`) to see free space and what the session added.\n  - Never override busboy protection (`--override-protection` is for the human only). Protected items are in use.\n  - To clean up, list items with `bb review --json` and propose `bb rm <id>... --dry-run --json`; run `bb rm <id>... --yes` only after the user agrees to that exact list.\n  - Never remove dependency folders (node_modules, .venv, vendor, Pods, target) unless the user explicitly asks; pass --reinstall-ok only then.\n  - Never run `bb empty`; only the user frees space for good.\n\nUsing busboy from an agent:\n  busboy now --json             where things are now\n  busboy review --json          numbered list with stable ids, tier, size, path, reason\n  busboy rm 3 7 --dry-run --json  check exactly what would move\n  busboy rm 3 7 --yes --json    move those items to holding, only after the user agrees to that list\n  busboy undo --json            put the last batch back\n  busboy status --json          what's in holding, and what has expired\n  busboy docker --json          Docker disk use and reclaimable space (read-only)\n  busboy history --json         what was moved, restored and deleted\n  Without a terminal, rm moves nothing unless --yes is given. Exit codes are non-zero on any error or refusal.\n  If an item changed since review, rm refuses it; run review again and show the user the new list.\n  Agents never delete for good: only the user runs bb empty, the one command that frees the space.\n  The MCP server (bb mcp) stays read-only; agents act through the CLI.\n  Dependency folders are never in quick, clean or done. Only bb rm <path> --yes --reinstall-ok removes one, and only when the user asked.",
  "tree": "Map where your space went, in the terminal.\n\nUsage: busboy tree [folder] [flags]\n\nKeys: arrows/hjkl move, Enter opens, Esc goes back, Tab or 1 2 3 switch views, q quits.\nPrints a ranked list instead when the output isn't a terminal.\n\nFlags:\n  --budget duration time limit for the folder walk (default 90s, 0 for unlimited)\n  --rows N          treemap height when drawing a terminal frame\n  --frame WxH       print one terminal frame and exit\n  --keys keys       with --frame, apply keys first (\\r for Enter, \\e for Esc)\n\nExamples:\n  busboy tree\n  busboy tree ~/code",
  "undo": "Put back the last batch that was moved to holding.\n\nUsage: busboy undo [flags]\n\nSame as bb restore with no argument. Never overwrites: if something is already at the old path, the item stays in holding.\n\nFlags:\n  --batch ID        put back only this batch, and fail if it is no longer in holding\n  --json            machine-readable output\n\nExamples:\n  bb undo",
  "unprotect": "Remove manual protection from paths.\n\nUsage: busboy unprotect <path>... [flags]\n\nRemoves pins set with bb protect. Automatic project protections still apply.\n\nFlags:\n  --json            machine-readable output\n\nExamples:\n  bb unprotect ~/code/app\n  bb unprotect ~/code/app --json",
  "volumes": "Other volumes: capacity only unless you allow them (report only).\n\nUsage: busboy volumes [--json] | volumes (allow|deny) <path>\n\nLists every mounted volume with its capacity and whether busboy may walk it. Allowed volumes (settings key volumes)\nare walked by map, scan and storage as report only. Cleaning other volumes is coming later; busboy refuses it.\n\nFlags:\n  --json            machine-readable output\n\nExamples:\n  bb volumes\n  bb volumes allow '/Volumes/Local Drive'\n  bb volumes deny '/Volumes/Local Drive'"
},
BPH={"how much can i free":"now","how much disk can i free":"now","how much space can i free":"now","how much can i clear":"now","what can i free":"now","what can i clean":"now","where am i":"now","where are things":"now","clean up":"quick --dry-run","clean up my mac":"quick --dry-run","free up space":"quick --dry-run","tidy up":"quick --dry-run","what would you clean":"clean --dry-run","whats in holding":"status","what is in holding":"status","show holding":"status","whats expired":"status","what did you do":"history","what happened":"history","show history":"history","how much does docker use":"docker","docker usage":"docker","how much have i saved":"stats","lifetime savings":"stats","where did my space go":"tree","show the map":"map","put it back":"undo","undo that":"undo","what can you do":"help","commands":"help"},BCMD=BHG.reduce((n,o)=>n.concat(o[1].map(t=>t[0])),[]).concat(["hooks","standby","version","--version","-h","--help"]),BZ=n=>n>0?C(n):"0 B",BPl=(n,o)=>n===1?o:/(ch|sh|s)$/.test(o)?o+"es":o+"s",BK=(n,o,t)=>BHang(p(["  "+n.padEnd(14)+" ",c],[o,t]),"b"),BID=n=>new Date(Date.UTC(2026,11,14,11,15,2)+n*137e3).toISOString().replace(/[-:]/g,"").replace(/\.\d+/,""),BTT={removable:"Safe to clear",review:"Review first",protected:"Protected (in use) \xB7 never removed automatically",keep:"Keep (never removed)"},BTC={removable:"#7FD3A4",review:"#E3B26A",protected:"#79B8FF",keep:"#79B8FF"},BCAN="  Cancelled. Anything you had already confirmed finished first (bb status shows holding).",ve=["\u280B","\u2819","\u2839","\u2838","\u283C","\u2834","\u2826","\u2827","\u2807","\u280F"],BPHINT=['Try "how much can I free?"','Try "quick --dry-run"','Try "docker"','Try "history"','Try "what\'s in holding"'],B=[{title:"Let the agent work.",caption:"Claude Code builds a billing page. Worktrees, packages and caches pile up as it goes."},{title:"It ships, and leaves a mess.",caption:"The build passes and the pull request is open. The caches and logs it made are still on your disk."},{title:"Ask busboy.",caption:"Ask in plain words. busboy maps it to bb now and shows what is safe to clear and what needs a look."},{title:"Clear the safe items.",caption:"bb quick asks before it moves anything, and everything goes to holding, not the trash."},{title:"Change your mind any time.",caption:"bb undo puts the last batch back where it was. By default, holding keeps everything for 14 days."}],Ye={title:"An afternoon of vibecoding.",caption:"Watch busboy clean up after an agent. Pause any time and try the busboy window yourself."},Z=8e3,Ke={title:"That\u2019s the loop.",caption:"It starts over in a few seconds. Pause to try it yourself: ask \u201Chow much can I free?\u201D or type bb help."},M=[{id:"wa-wt",path:"~/code/shop-worktrees/billing",gb:11,base:"clean",kind:"worktree",proj:"shop",x:0,y:0,w:34.375,h:50,why:"An agent worktree. Its branch is merged and nothing changed for 21 days.",short:"merged worktree, idle 21 days"},{id:"wa-nm",path:"web-app/node_modules",gb:6,base:"protected",kind:"deps",proj:"web-app",x:0,y:50,w:18.75,h:50,why:"Dependencies for web-app, which changed 2 hours ago. Protected while the project is active."},{id:"wa-next",path:"web-app/.next",gb:3,base:"protected",kind:"cache",proj:"web-app",x:18.75,y:50,w:9.375,h:50,why:"Next.js build output. web-app changed 2 hours ago, so it\u2019s protected while the project is active.",short:"Next.js build output"},{id:"wa-src",path:"web-app/src",gb:2,base:"other",kind:"src",proj:"web-app",x:28.125,y:50,w:6.25,h:50,why:"Source code. busboy never cleans source."},{id:"api-wt",path:"~/code/api-server-worktrees/agent-2",gb:7,base:"clean",kind:"worktree",proj:"api-server",x:34.375,y:0,w:38.28,h:28.57,why:"A Codex worktree. Its branch is already merged into main.",short:"Codex worktree, merged"},{id:"api-tg",path:"~/.npm/_cacache",gb:5,base:"clean",kind:"cache",proj:"",x:34.375,y:28.57,w:27.34,h:28.57,why:"npm download cache. npm downloads packages again when needed.",short:"npm download cache"},{id:"api-src",path:"api-server/src",gb:2,base:"other",kind:"src",proj:"api-server",x:61.715,y:28.57,w:10.94,h:28.57,why:"Source code. busboy never cleans source."},{id:"go",path:"~/Library/Caches/go-build",gb:4,base:"clean",kind:"cache",proj:"",x:72.655,y:0,w:27.345,h:22.86,why:"Go build cache. Go rebuilds it as needed.",short:"Go build cache"},{id:"pip",path:"~/Library/Caches/Yarn",gb:3,base:"clean",kind:"cache",proj:"",x:72.655,y:22.86,w:13.67,h:34.28,why:"Yarn download cache. Yarn downloads packages again when needed.",short:"Yarn download cache"},{id:"oc",path:"other caches",gb:3,base:"other",kind:"other",proj:"",x:86.325,y:22.86,w:13.675,h:34.28,why:"Caches from other apps. busboy leaves them to their owners."},{id:"venv",path:"ml-notebooks/.venv",gb:5,base:"protected",kind:"deps",proj:"ml-notebooks",x:34.375,y:57.14,w:18.23,h:42.86,why:"Python environment for ml-notebooks, used yesterday. Protected while the project is active."},{id:"data",path:"ml-notebooks/data",gb:3,base:"other",kind:"data",proj:"ml-notebooks",x:52.605,y:57.14,w:10.94,h:42.86,why:"Data files. busboy never cleans project data."},{id:"cl",path:"~/.claude/cache",gb:2.4,base:"clean",kind:"logs",proj:"",x:63.545,y:57.14,w:14.58,h:25.72,why:"Claude Code cache older than 7 days. Claude Code recreates it.",short:"Claude Code cache, 7+ days"},{id:"cx",path:"~/.codex/cache",gb:1.6,base:"clean",kind:"logs",proj:"",x:63.545,y:82.86,w:14.58,h:17.14,why:"Codex cache and temp files older than 7 days. Codex recreates them.",short:"Codex cache, 7+ days"},{id:"else",path:"everything else",gb:6,base:"other",kind:"other",proj:"",x:78.125,y:57.14,w:21.875,h:42.86,why:"Everything else on the disk. busboy doesn\u2019t touch it."}],Se={agent:{open:!0,min:!1,zoom:!1,dx:0,dy:0,rw:0,rh:0},term:{open:!0,min:!1,zoom:!1,dx:0,dy:0,rw:0,rh:0}},K=()=>({held:[],batches:[],sessions:[],cleans:46,sel:null,unchecked:[],agentLog:[],agentState:"idle",agentTask:"",spinT0:0,ccText:"",ccBusy:!1,bbRows:[],bbText:"",bbSession:"web-app",bbDisk:BBI.filter(n=>!BHELD0.includes(n.k)).map(n=>n.k),bbBatches:[{id:"20260101T090000Z",ago:"13h ago",items:BHELD0.slice()}],bbN:0,bbPlaceholder:0,bbMenuIndex:0,bbMenuForced:!1,cardCommands:[],bbLast:"13h ago",bbAsk:!1,bbAskLabel:"",bbSpin:!1,bbSpinLabel:"",bbSpinT0:0,bbRunning:!1,step:0,showing:0,fillStep:0,fillPct:0,fillTrans:"none",paused:!1}),w=n=>n.toFixed(1)+" GB";var X=class extends ye{constructor(){super(...arguments);W(this,"state",Object.assign({w:1280,mapW:900,busy:!1,playing:!1,cmd:"",menuOpen:!1,theme:null,saved:null,sysDark:!1,inst:"brew",copied:"",revTab:"review",chat:[],win:JSON.parse(JSON.stringify(Se)),front:"term"},K()));W(this,"_alive",!0);W(this,"_fast",!1);W(this,"_token",0)}componentDidMount(){try{let t=localStorage.getItem("bb-theme");(t==="light"||t==="dark")&&this.setState({saved:t})}catch{}try{this._mq=matchMedia("(prefers-color-scheme: dark)"),this._onMq=()=>this.setState({sysDark:this._mq.matches}),this._onMq(),this._mq.addEventListener&&this._mq.addEventListener("change",this._onMq)}catch{}try{this._reduce=matchMedia("(prefers-reduced-motion: reduce)").matches}catch{}this._onStorage=t=>{t.key==="bb-theme"&&(t.newValue==="light"||t.newValue==="dark")&&this.setState({saved:t.newValue})},window.addEventListener("storage",this._onStorage),typeof ResizeObserver<"u"&&(this._ro=new ResizeObserver(()=>{let t=this._root?this._root.clientWidth:1280,s=this._map?this._map.clientWidth:900;(t!==this.state.w||s!==this.state.mapW)&&this.setState({w:t,mapW:s})}),this._root&&this._ro.observe(this._root),this._map&&this._ro.observe(this._map)),this._tick=setInterval(()=>{(this.state.agentState==="working"||this.state.bbSpin)&&!this.state.paused&&!this._reduce&&this.setState(t=>({tick:(t.tick||0)+1}))},200),this.intro()}componentWillUnmount(){this._alive=!1,clearInterval(this._tick),this._ro&&this._ro.disconnect(),window.removeEventListener("storage",this._onStorage);try{this._mq&&this._mq.removeEventListener&&this._mq.removeEventListener("change",this._onMq)}catch{}}componentDidUpdate(prevProps,prevState){this._term&&(prevState.bbRows!==this.state.bbRows||prevState.bbSpin!==this.state.bbSpin)&&(this._term.scrollTop=this._term.scrollHeight),this._agent&&(this._agent.scrollTop=this._agent.scrollHeight),this._chat&&(this._chat.scrollTop=this._chat.scrollHeight)}themeName(){let t=this.props.theme;return this.state.theme?this.state.theme:t==="light"||t==="dark"?t:this.state.saved?this.state.saved:this.state.sysDark?"dark":"light"}toggleTheme(){let t=this.themeName()==="dark"?"light":"dark";this.setState({theme:t});try{localStorage.setItem("bb-theme",t)}catch{}}status(t,s){return s=s||this.state,t.base==="other"?"other":s.held.includes(t.id)?"held":t.base==="protected"?"protected":s.sessions.includes(t.proj)?"session":"clean"}cleanable(t){return M.filter(s=>this.status(s,t)==="clean")}sum(t){return t.reduce((s,r)=>s+r.gb,0)}async sleep(t,s){let r=t;for(;;){if(!this.alive(s)||this._fast)return;if(this.state.paused){await new Promise(g=>setTimeout(g,50));continue}if(r<=0)return;let l=Math.min(50,r);await new Promise(g=>setTimeout(g,l)),r-=l}}wait(t){return this._reduce?Promise.resolve():this.sleep(t,this._token)}alive(t){return this._alive&&t===this._token}async agentSay(t,s,r){this.alive(s)&&(this.setState(l=>({agentLog:l.agentLog.concat([t])})),await this.wait(r||600))}async intro(){if(this._reduce)return;let t=this._token;await this.sleep(1200,t),this.alive(t)&&!this.state.playing&&this.state.step===0&&this.play()}async doStep(t,s){this.alive(s)&&this.setState({showing:t}),t===1?(await this.agentSay({kind:"user",text:"add a billing page with stripe checkout"},s,500),this.alive(s)&&this.setState({agentState:"working",agentTask:"Billing page with Stripe checkout",spinT0:Date.now()}),await this.agentSay({kind:"tool",text:"Finding existing billing and checkout code",sub:'$ grep -rln "checkout\\|billing" src --include=*.tsx | head -20'},s,1100),await this.agentSay({kind:"tool",text:"Setting up a worktree for this task",sub:"$ git worktree add .worktrees/agent-billing -b agent/billing"},s,1100),await this.agentSay({kind:"tool",text:"Installing Stripe",sub:"$ npm install stripe @stripe/stripe-js"},s,1100)):t===2?(await this.agentSay({kind:"tool",text:"Write(app/billing/page.tsx)",sub:"Wrote 118 lines to app/billing/page.tsx"},s,1e3),await this.agentSay({kind:"tool",text:"Checking the build",sub:"$ npm run build"},s,1e3),await this.agentSay({kind:"tool",text:"Opening a pull request",sub:"$ gh pr create --fill"},s,900),await this.agentSay({kind:"text",text:"Added /billing with Stripe Checkout. The build passes, and PR #142 is ready for review."},s,400),this.alive(s)&&this.setState({agentState:"done"})):t===3?await this.bbTypeSend("how much can i free",s):t===4?(await this.bbTypeSend("bb quick",s),await this.wait(500),await this.bbTypeSend("y",s)):t===5&&await this.bbTypeSend("bb undo",s),this.alive(s)&&this.setState({step:t})}async play(){if(this._looping)return;this._looping=!0;let t=this._token;for(this.setState({playing:!0}),await new Promise(s=>setTimeout(s,0));this.alive(t)&&this.state.playing;){if(this.state.step>=B.length){if(await this.sleep(7e3,t),!this.alive(t)||!this.state.playing)break;this.setState(Object.assign(K(),{revTab:"review"})),await this.sleep(700,t);continue}let s=this.state.step+1;if(this._elapsed=0,this._runStart=Date.now()+50,this.setState({busy:!0,fillStep:s,fillPct:0,fillTrans:"none"}),setTimeout(()=>{this.alive(t)&&this.state.fillStep===s&&!this.state.paused&&this.setState({fillPct:100,fillTrans:"width "+Z+"ms linear"})},50),await this.doStep(s,t),this._fast=!1,!this.alive(t))break;if(this.setState({busy:!1}),this._pending!=null){this.flushPending();break}let r=Z-this.activeMs();r>0&&this.state.playing&&await this.sleep(r,t)}this._looping=!1}activeMs(){return(this._elapsed||0)+(this.state.paused?0:Math.max(0,Date.now()-(this._runStart||Date.now())))}stop(){this.state.busy&&(this._fast=!0),this.setState({playing:!1,paused:!1,fillPct:0,fillTrans:"none"})}pause(){!this.state.playing||this.state.paused||(this._elapsed=this.activeMs(),this._pausedAt=Date.now(),this.setState({paused:!0,fillPct:Math.min(100,this._elapsed/Z*100),fillTrans:"none"}))}resume(){if(!this.state.paused)return;let t=Date.now()-(this._pausedAt||Date.now());this._runStart=Date.now(),this.setState(s=>({paused:!1,spinT0:s.spinT0?s.spinT0+t:0,fillPct:100,fillTrans:"width "+Math.max(0,Z-this._elapsed)+"ms linear"}))}togglePlay(){if(this.state.playing){this.state.paused?this.resume():this.pause();return}if(!this.state.busy&&this.state.step<B.length&&this.state.showing>=1&&this.state.step>=this.state.showing){let c=this.state.showing;this.restartStory();setTimeout(async()=>{c>1&&await this.fastTo(c-1);this.play()},0);return}this.state.busy||(this.state.step>=B.length&&this.setState(Object.assign(K(),{revTab:"review"})),setTimeout(()=>this.play(),0))}restartStory(){this._token++,this._pending=null,this._fast=!1,this._looping=!1,this.setState(Object.assign(K(),{busy:!1,playing:!1,cmd:"",menuOpen:!1,win:JSON.parse(JSON.stringify(Se)),revTab:"review"}))}async fastTo(t){let s=this._token;this._fast=!0,this.setState({busy:!0});for(let r=this.state.step+1;r<=t;r++)if(await this.doStep(r,s),!this.alive(s))return;this._fast=!1,this.setState({busy:!1}),this.flushPending()}flushPending(){if(this._pending==null)return;let t=this._pending;this._pending=null,setTimeout(()=>this.goStep(t),0)}goStep(t){if(t=Math.max(0,Math.min(B.length,t)),this.state.busy){this._pending=t,this.stop();return}if(t===0){this.restartStory();return}if(t<=this.state.step){this.restartStory(),setTimeout(()=>this.fastTo(t),0);return}this.setState({playing:!1,paused:!1}),this.fastTo(t)}bbItems(t){return t.map(s=>BBI.find(r=>r.k===s)).filter(Boolean)}bbMB(t){return Math.round(t.reduce((s,r)=>s+r.mb,0)*10)/10}bbPlan(t){return this.bbItems(t.bbDisk).filter(s=>s.v==="r"&&!s.pr).sort((s,r)=>r.mb-s.mb)}bbHeld(t){return this.bbItems(t.bbBatches.reduce((s,r)=>s.concat(r.items),[]))}bbHdr(t){let s=this.bbPlan(t),r=this.bbHeld(t);return(s.length?BZ(this.bbMB(s))+" safe to clear":"nothing safe to clear")+" \xB7 "+(r.length?BZ(this.bbMB(r))+" in holding":"nothing in holding")}
bbStatusL(t){
  const held=this.bbHeld(t), last=t.bbBatches[0];
  return {
    holding:held.length?"holding "+BZ(this.bbMB(held)):"holding empty",
    expiry:last?" · next expiry in "+(last.ago==="just now"?"14d":"13d"):"",
    last:" · "+(t.bbLast?"last clean "+t.bbLast:"no cleans yet")
  };
}
bbNorm(t){let s=t.toLowerCase().replace(/[’']/g,"").replace(/[?!.,"]/g," ").split(/\s+/).filter(Boolean);for(;s.length&&["please","hey","busboy","bb"].includes(s[0]);)s.shift();return s.join(" ")}
bbResolve(input){
  const text=input.trim().replace(/^\//,"");
  // Like the app, preserve quoted arguments and backslash escapes.
  const args=[];
  let word="", quote="", escaped=false, started=false;
  for(const char of text){
    if(escaped){word+=char;escaped=false;started=true}
    else if(char==="\\" && quote!=="'")escaped=true;
    else if(quote){if(char===quote)quote="";else word+=char}
    else if(char==='"' || char==="'"){quote=char;started=true}
    else if(char===" " || char==="\t"){if(started)args.push(word);word="";started=false}
    else {word+=char;started=true}
  }
  if(started)args.push(word);
  if(args[0]==="bb" || args[0]==="busboy")args.shift();
  if(!args.length)return {args:["help"],phrase:false};
  const phrase=this.bbNorm(text);
  if(Object.hasOwn(BPH,phrase))return {args:BPH[phrase].split(" "),phrase:true};
  return BCMD.includes(args[0])?{args,phrase:false}:null;
}
bbMenu(t){let s=[];BHG.forEach(l=>l[1].forEach(g=>s.push(g)));if(t=t.toLowerCase().trim(),!t)return s;let r=(l,g)=>{let d=0;for(let x of g)d<l.length&&l[d]===x&&d++;return d===l.length};return s.map(l=>({e:l,s:l[0]===t?100:l[0].startsWith(t)?80:l[0].includes(t)?60:r(t,l[0])?40:l[1].toLowerCase().includes(t)?20:0})).filter(l=>l.s).sort((l,g)=>g.s-l.s).map(l=>l.e)}
bbNowRows(state){
  const items=this.bbItems(state.bbDisk);
  const protectedItems=items.filter(item=>item.pr);
  const safe=this.bbPlan(state);
  const heldBack=protectedItems.filter(item=>item.v==="r");
  const review=items.filter(item=>item.v==="v"&&!item.pr);
  const keep=items.filter(item=>item.v==="k");
  const holding=this.bbHeld(state);
  const batches=state.bbBatches.length;
  const total=group=>BZ(this.bbMB(group))+" · "+group.length+" "+BPl(group.length,"item");
  const heldBackNote=heldBack.length
    ?" · "+BZ(this.bbMB(heldBack))+" more held back as protected ("+heldBack.length+" "+BPl(heldBack.length,"item")+")"
    :"";
  const rows=[
    p(["📋 bb · where things are now",m,1]),T(),
    BK("Disk free","67.8 GB of 245.1 GB · plus 5.2 GB purgeable (macOS can free it; 73.0 GB available in all)"),
    BK("Swap","2.1 GB used of 3.0 GB · info only, macOS manages it (busboy never touches swap)",c),
    BK("Safe to clear",total(safe)+heldBackNote),
    BK("Needs review",total(review))
  ];
  if(keep.length)rows.push(BK("Keep",total(keep)));
  if(protectedItems.length)rows.push(BK("Protected",total(protectedItems)+" in use (pinned, open dev session or recently active project) · never cleared"));
  rows.push(BK("In holding",batches?total(holding)+" in "+batches+" "+BPl(batches,"batch"):"nothing"));
  if(batches)rows.push(BK("  Expired","nothing yet (after 14 days)",c));
  rows.push(BK("Docker","running · Docker 29.0.0 · 3.5 GB reclaimable of 14.0 GB · bb docker"),T());
  const leftovers=BAI.map(category=>items.filter(item=>item.c===category))
    .filter(group=>group.length).sort((a,b)=>this.bbMB(b)-this.bbMB(a));
  rows.push(p(["  AI tool leftovers · "+BZ(this.bbMB(leftovers.flat())),m,1]));
  if(!leftovers.length)rows.push(p(["    nothing found",c]));
  for(const group of leftovers){
    const inUse=group.filter(item=>item.pr||item.v==="k");
    const tier=inUse.length?"keep":group.some(item=>item.v==="v")?"review":"safe to clear";
    let reason="";
    if(inUse.length){
      const why=inUse.some(item=>item.pr)?"protected":"app running";
      reason=" · "+(inUse.length===group.length?"all kept for now":inUse.length+" kept")+" ("+why+")";
    }
    const summary=p([group[0].l], [BZ(this.bbMB(group))+" · "+group.length+" "+BPl(group.length,"item")+" · "],
      [tier,tier==="safe to clear"?we:U],[reason,c]);
    rows.push(Object.assign(summary,{leftover:true}));
  }
  const next=safe.length?["bb quick","move the safe items to holding (asks first, undo with bb undo)"]
    :batches?["bb status","see what's in holding; bb empty --older 7d frees it for good"]
    :review.length?["bb review --tier review","look over the review items"]
    :["bb scan","nothing safe to clean right now"];
  rows.push(T(),BHang(p(["  Next: "],[next[0]+"  ",m,1],[next[1],c]),"c"),
    BHang(p(["  List items: ",c],["bb review · Undo: bb undo · All commands: bb help",c]),"b"));
  return rows;
}
bbReviewRows(state, filter){
  const verdictRank={r:0,v:1,k:3};
  const tierRank={removable:0,review:1,protected:2,keep:5};
  const entries=this.bbItems(state.bbDisk)
    .sort((a,b)=>verdictRank[a.v]-verdictRank[b.v]||b.mb-a.mb||a.p.localeCompare(b.p))
    .map((item,index)=>({item,n:index+1,tier:item.pr?"protected":{r:"removable",v:"review",k:"keep"}[item.v]}))
    .filter(entry=>!filter||entry.tier===filter).sort((a,b)=>tierRank[a.tier]-tierRank[b.tier]);
  const rows=[p(["👀 bb review · "+entries.length+" "+BPl(entries.length,"item"),m,1]),T()];
  let last="";
  for(const {item,n,tier} of entries){
    if(tier!==last){
      if(last)rows.push(T());
      rows.push(p([BTT[tier],BTC[tier],1]));
      last=tier;
    }
    rows.push(BPath(p(["  "+String(n).padStart(3)+"  "],[item.id+"  ",c],
      [BZ(item.mb).padStart(9)+"  ",m,1],[item.p],[" · "+(item.why||item.c),c]),"d",item.p,
      {hang:true,labelPart:item.why?undefined:"e",layout:"review",shortPath:BPathTail(item.p,31)}));
  }
  if(!entries.length)rows.push(p(["  Nothing matches."]));
  rows.push(T(),BHang(p(["Remove some: ",c],["bb rm <number|id>...   (moves to holding; undo with bb undo)",c]),"b"),
    BHang(p(["Numbers ",c],["and ids stay valid while the item is unchanged. keep and report items are never removed.",c]),"b"));
  return rows;
}
bbPlanRows(items, heldBack){
  const size=group=>BZ(this.bbMB(group));
  const rows=[p(["🧹 busboy clean · plan · "+items.length+" items · "+size(items),m,1]),T()];
  if(items.length){
    rows.push(p(["🧹 Safe to clear · "+items.length+" · "+size(items),we,1]));
    for(const item of items){
      rows.push(BPath(p(["  "],[BZ(item.mb).padStart(9)+"  ",m,1],[item.p],[" · "+item.l,c]),"c",item.p,
        {hang:true,pathWidth:30,labelPart:"d"}),
        BHang(p(["             ",c],["└ Regenerable data ("+item.c+")",c]),"b"));
    }
    rows.push(T());
  }
  if(heldBack.length){
    rows.push(p(["🔒 Not cleaning · "+heldBack.length,U,1]));
    for(const item of heldBack){
      rows.push(BPath(p(["  "],[item.p],["  held back as protected: "+item.why,c]),"b",item.p,{hang:true}));
    }
    rows.push(T());
  }
  return rows;
}
bbStatusRows(state){
  const batches=state.bbBatches;
  if(!batches.length)return [p(["📦 Holding is empty. busboy clean --yes moves items here first, so you can undo."])];
  const rows=[p(["📦 busboy holding · "+batches.length+" "+BPl(batches.length,"batch")+" · "+BZ(this.bbMB(this.bbHeld(state))),m,1]),
    p(["  ~/.busboy/holding",c]),T()];
  for(const batch of batches.slice().reverse()){
    const items=this.bbItems(batch.items);
    rows.push(p(["  "],[batch.id,m],["  "],[BZ(this.bbMB(items)).padStart(9),m,1],
      ["  "+items.length+" "+BPl(items.length,"item")+" · "+batch.ago+" · expires in 14d",c]));
    for(const item of items)rows.push(BPath(p(["      "+BZ(item.mb).padStart(9)+"  "],[item.p]),"b",item.p));
  }
  rows.push(T(),p(["Nothing has expired yet. Batches expire after 14 days (holding_days in ~/.busboy/settings.json).",c]),
    p(["Undo: bb restore [batch|path] · Free the space: bb empty [--expired | --older 7d]",c]));
  return rows;
}
bbHelpRows(){let t=[p(["busboy finds the disk space AI coding agents leave behind on your Mac, and clears it with undo."]),T(),p(["Usage: busboy <command> [flags]   (bb works too: bb is short for busboy)"]),T()];return BHG.forEach(s=>{t.push(p([s[0]+":",m,1])),s[1].forEach(r=>t.push(BHelpColumns(["  "+r[0].padEnd(9)+" ",m],[r[1],c]))),t.push(T())}),t.push(p(["Flags:",m,1]),BHelpColumns(["  --json      ",m],["Machine-readable output (now, undo, start, check, done, scan, review, map, storage, stats, rm, clean, protect, unprotect, status, restore, empty, access, docker, history, paths, auto, volumes, report, telemetry)",c]),BHelpColumns(["  --no-ui     ",m],["Bare busboy prints this help instead of opening the app (or set BUSBOY_NO_UI=1)",c]),BHelpColumns(["  --version   ",m],["Print the version",c]),BHelpColumns(["  -h, --help  ",m],["Show help",c]),T(),p(["Tip: run busboy with no arguments in a terminal to open the full-screen app (/ lists commands)."]),p(["Run 'busboy help <command>' for details."])),t}async bbReveal(t,s){for(let r of t){if(!this.alive(s))return;this.setState(l=>({bbRows:l.bbRows.concat([r])})),await this.wait(r.a||r.b?45:20)}}async bbTypeSend(t,s){if(!this._fast&&!this._reduce){for(let r=1;r<=t.length;r++){if(!this.alive(s))return;this.setState({bbText:t.slice(0,r)}),await this.wait(55+Math.random()*40)}await this.wait(260)}this.alive(s)&&await this.bbSend(t,s)}
bbUnknownCommandRows(command){
  const suggestion=command==="--help"?" Did you mean busboy help?":"";
  return [p(["busboy doesn't have a "+JSON.stringify(command)+" command."+suggestion]),
    p(["Run busboy help to see what it can do."])];
}
async bbSend(text, token){
  const input=text.trim(), state=this.state;
  const run=this._bbRun=(this._bbRun||0)+1;
  if(state.bbAsk){
    this.setState(current=>{
      const rows=current.bbRows.slice(), prompt=rows[rows.length-1];
      rows[rows.length-1]=p([prompt.a],[text]);
      return {bbAsk:false,bbText:"",bbRunning:true,bbRows:rows};
    });
    if(/^(y|yes)$/i.test(input))await this.bbQuickDo(token);
    else await this.bbReveal([p(["Nothing moved."])],token);
    if(this.alive(token)&&run===this._bbRun)this.setState({bbRunning:false});
    return;
  }
  if(!input)return;
  const lower=input.toLowerCase();
  if(["exit","quit",":q","/exit","/quit"].includes(lower)){
    this.setState({bbText:"",bbMenuForced:false});
    this.setWin("term",{open:false,zoom:false});
    return;
  }
  if(lower==="clear"||lower==="/clear"){
    this.setState({bbText:"",bbRows:[],bbMenuForced:false});
    return;
  }
  const resolved=this.bbResolve(input);
  this.setState(current=>({bbText:"",bbRunning:true,bbMenuForced:false,bbMenuIndex:0,
    bbPlaceholder:(current.bbPlaceholder+1)%BPHINT.length,
    bbRows:current.bbRows.concat(current.bbRows.length?[T()]:[],[p(["❯ ",m],[input])])}));
  if(!resolved){
    await this.bbReveal([p(['  Not a command or a phrase busboy knows. Press / for commands, or try "how much can I free?"',c])],token);
  }else{
    const command="bb "+resolved.args.join(" ");
    if(resolved.phrase||input.replace(/^\//,"").trim().split(/\s+/).join(" ")!==resolved.args.join(" ")){
      await this.bbReveal([p(["  → "+command,c])],token);
    }
    await this.wait(250);
    if(this.alive(token)&&run===this._bbRun)await this.bbRun(resolved.args,command,token,run);
  }
  if(this.alive(token)&&run===this._bbRun)this.setState({bbRunning:false});
}
async bbRun(args, label, token, run){
  const [command, target]=args;
  const invocation=args.join(" ");
  const helpTarget=command==="help"?target:command;
  if(["help","-h","--help"].includes(invocation))return this.bbReveal(this.bbHelpRows(),token);
  if(invocation==="undo")return this.bbUndo(token);
  if(invocation==="version"||invocation==="--version")return this.bbReveal([p(["busboy 1.0.0"])],token);
  if(invocation==="status")return this.bbReveal(this.bbStatusRows(this.state),token);

  const helpFlag=args.slice(1,args.includes("--")?args.indexOf("--"):undefined)
    .some(arg=>["-h","--help","-help"].includes(arg));
  const reviewTier=invocation==="review --tier review"?"review":null;
  const planOnly=["quick --dry-run","clean --dry-run"].includes(invocation);
  if(command==="help"||helpFlag){
    if(Object.hasOwn(BHELP,helpTarget))return this.bbReveal(BHELP[helpTarget].split("\n").map(BHelpLine),token);
    if(command==="help")return this.bbReveal(this.bbUnknownCommandRows(target),token);
    if(command==="version"||command==="--version")return this.bbReveal(this.bbHelpRows(),token);
  }
  if(!["now","review","review --tier review","quick","quick --dry-run","quick --yes","clean --dry-run"].includes(invocation)){
    return this.bbReveal([p(["  This website demo doesn't run that command. Run bb "+command+" in your terminal.",c])],token);
  }

  this.setState({bbSpin:true,bbSpinLabel:label,bbSpinT0:Date.now()});
  await this.wait(command==="quick"?2600:1200);
  if(!this.alive(token)||run!==this._bbRun)return;
  this.setState({bbSpin:false});
  const state=this.state;
  if(command==="now")return this.bbReveal(this.bbNowRows(state),token);
  if(command==="review")return this.bbReveal(this.bbReviewRows(state,reviewTier),token);

  const items=this.bbPlan(state);
  const heldBack=this.bbItems(state.bbDisk).filter(item=>item.v==="r"&&item.pr);
  const rows=this.bbPlanRows(items,heldBack);
  if(!items.length){
    rows.push(p([command==="clean"?"Nothing to clean. Run busboy scan to see why items were kept."
      :"Nothing safe to clean right now. bb review shows everything else."]));
  }else if(planOnly){
    rows.push(p([invocation==="quick --dry-run"?"Dry run: nothing moved."
      :"Dry run: nothing moved. Add --yes to move these to ~/.busboy/holding (undo with busboy restore).",c]));
  }else if(invocation!=="quick --yes"){
    rows.push(p(["Move these "+items.length+" safe "+BPl(items.length,"item")+" ("+BZ(this.bbMB(items))+") to holding? [y/N] "]));
  }

  await this.bbReveal(rows,token);
  if(!this.alive(token)||run!==this._bbRun||!items.length||planOnly)return;
  if(invocation==="quick --yes")return this.bbQuickDo(token);
  this.setState({bbAsk:true,bbAskLabel:label,bbText:""});
}
async bbQuickDo(t){let s=this.state,r=this.bbPlan(s),l=s.bbN||0,g=BID(l);r.length&&(await this.bbReveal([p(["✅ Moved "+r.length+" "+BPl(r.length,"item")+" ("+BZ(this.bbMB(r))+") to holding.",we,1],[" Run "],["busboy empty",m,1],[" to free the space, or "],["busboy restore",m,1],[" to undo."]),p(["Moving within the same disk frees no space yet. Batch: "+g,c])],t),this.alive(t)&&this.setState(d=>({bbN:l+1,bbLast:"just now",bbDisk:d.bbDisk.filter(x=>!r.some(u=>u.k===x)),bbBatches:d.bbBatches.concat([{id:g,ago:"just now",items:r.map(x=>x.k)}])})))}async bbUndo(t){let s=this.state.bbBatches,r=s[s.length-1];if(!r){await this.bbReveal([p(["bb undo: holding is empty; nothing to undo"]),p(["  exit 1",c])],t);return}await this.bbReveal(this.bbItems(r.items).map(l=>BPath(p(["restored ",we],[l.p]),"b",l.p,{hang:true,layout:"restore",shortPath:BPathTail(l.p,25)})).concat([p(["Undid batch "+r.id+".",c])]),t),this.alive(t)&&this.setState(l=>({bbBatches:l.bbBatches.slice(0,-1),bbDisk:l.bbDisk.concat(r.items)}))}
bbEsc(){
  const state=this.state;
  if(state.busy)return;
  if(state.bbSpin||state.bbAsk){
    this._bbRun=(this._bbRun||0)+1;
    const command=state.bbSpinLabel.split(" ")[1];
    const cancelled=command==="quick"||command==="clean"?BCAN:"  Cancelled.";
    const rows=state.bbAsk?[p(["Nothing moved."]),p([cancelled,c])]:[p([cancelled,c])];
    this.setState(current=>({bbAsk:false,bbSpin:false,bbRunning:false,bbText:"",bbRows:current.bbRows.concat(rows)}));
    return;
  }
  this.setState({bbText:"",bbMenuForced:false,bbMenuIndex:0});
}
bbMenuOpen(state){
  return !state.bbRunning&&!state.bbAsk&&!state.busy&&(state.bbMenuForced||state.bbText.startsWith("/"))
    &&!["/clear","/exit","/quit"].includes(state.bbText.trim().toLowerCase());
}
bbMenuQuery(state){
  return state.bbText.startsWith("/")?state.bbText.slice(1):"";
}
bbPick(command){
  if(["rm","protect"].includes(command)){
    this.setState({bbText:command+" ",bbMenuForced:false,bbMenuIndex:0},()=>this._cmd?.focus());
    return;
  }
  this.setState({bbText:command,bbMenuForced:false,bbMenuIndex:0},()=>{
    this._cmd?.focus();
    this.bbUserSend();
  });
}
bbKey(event){
  const state=this.state, menu=this.bbMenuOpen(state);
  if(event.key==="Escape"||(event.ctrlKey&&event.key==="c"&&(!window.getSelection()?.toString()&&this._cmd?.selectionStart===this._cmd?.selectionEnd))){
    event.preventDefault();
    if(event.key!=="Escape"&&!state.bbRunning&&!state.bbText&&!menu)this.setWin("term",{open:false,zoom:false});
    else this.bbEsc();
  }else if(menu&&["ArrowDown","ArrowUp"].includes(event.key)){
    event.preventDefault();
    const count=this.bbMenu(this.bbMenuQuery(state)).length;
    if(count)this.setState({bbMenuIndex:(state.bbMenuIndex+(event.key==="ArrowDown"?1:count-1))%count},
      ()=>this._cmd?.form?.querySelector("[aria-current=true]")?.scrollIntoView({block:"nearest"}));
  }else if(menu&&event.key==="Enter"){
    event.preventDefault();
    const selected=this.bbMenu(this.bbMenuQuery(state))[state.bbMenuIndex];
    if(selected)this.bbPick(selected[0]);
  }
}
bbUserSend(){let t=this.state;t.busy||t.bbRunning&&!t.bbAsk||(t.playing&&this.setState({playing:!1,paused:!1,fillPct:0,fillTrans:"none"}),this.bbSend(t.bbText,this._token))}
restore(id){
  const item=M.find(entry=>entry.id===id);
  if(!item||!this.state.held.includes(id))return;
  this.setState(state=>({
    held:state.held.filter(key=>key!==id),
    batches:state.batches.map(batch=>batch.filter(key=>key!==id)).filter(batch=>batch.length),
    cardCommands:["bb restore "+item.path]
  }));
}
restoreAll(){
  this.setState(state=>({held:[],batches:[],cardCommands:state.batches.map(()=>"bb undo")}));
}
moveMany(ids,command){
  const items=M.filter(item=>ids.includes(item.id)&&this.status(item)==="clean");
  if(!items.length)return;
  const keys=items.map(item=>item.id);
  this.setState(state=>({held:state.held.concat(keys),batches:state.batches.concat([keys]),
    cleans:state.cleans+1,cardCommands:[command]}));
}
ask(t){let{q:s,tool:r,a:l}=this.answer(t);this.setState(g=>({chat:g.chat.concat([{role:"user",text:s},{role:"tool",text:r},{role:"agent",text:l}]).slice(-9)}))}answer(t){let s=this.state,r=this.cleanable(s),l=M.filter(b=>["protected","session"].includes(this.status(b,s))),g=b=>w(this.sum(r.filter(v=>v.kind===b))),d,x,u;if(t==="space"){d="What\u2019s using my disk?",x="busboy · scan";let b=[["worktrees","worktree"],["caches","cache"],["agent caches","logs"]].filter(([,v])=>r.some(E=>E.kind===v)).map(([v,E])=>v+" "+g(E));u=r.length?w(this.sum(r))+" can be cleaned: "+b.join(", ")+". "+w(this.sum(l))+" is protected.":"Nothing can be cleaned right now. "+w(this.sum(l))+" is protected."}else if(t==="why"){let b=M.find(E=>E.id==="api-wt");d="Is ~/code/api-server-worktrees/agent-2 safe to remove?",x="busboy · scan";let v=this.status(b,s);u=v==="held"?"It\u2019s already in holding. You can restore it with bb restore "+b.path+".":v==="session"?"Not right now. A session is running in api-server, so it\u2019s protected.":"Yes. "+b.why+" It would go to holding first, so you can undo it."}else d="Delete ~/code/shop-worktrees/billing for me.",x="busboy has no delete tool",u="I can\u2019t. busboy\u2019s MCP tools are read-only. Run bb rm ~/code/shop-worktrees/billing yourself, and it will go to holding so you can undo it.";return{q:d,tool:x,a:u}}async ccSend(t){let s=t.trim();if(!s||this.state.ccBusy||this.state.busy)return;this.state.playing&&this.stop();let r=this._token,l=this.state.agentState==="working"?"idle":this.state.agentState;this.setState(x=>({ccText:"",ccBusy:!0,agentLog:x.agentLog.concat([{kind:"user",text:s}]),agentState:"working",agentTask:s.length>34?s.slice(0,33)+"\u2026":s,spinT0:Date.now()})),await this.sleep(1400,r);let g=/\b(delete|remove|rm|wipe|purge)\b/i.test(s),d=/disk|space|storage|clean|free|gb|busboy|\bbb\b|worktree|cache/i.test(s);if(this.alive(r))if(g||d){let x=this.answer(g?"rm":"space");await this.agentSay({kind:"tool",text:"busboy (MCP)",sub:x.tool},r,700),await this.agentSay({kind:"text",text:x.a},r,200)}else await this.agentSay({kind:"text",text:"This window replays a session, so I can\u2019t change code here. Ask me about disk space, or run bb in the terminal next to me."},r,200);this.alive(r)&&this.setState({ccBusy:!1,agentState:l})}setWin(t,s){let r=Object.assign({},this.state.win);r[t]=Object.assign({},r[t],s),this.setState({win:r})}dragStart(t,s,r){if(this.state.w<760||!r&&s.target.closest("button"))return;let l=this.state.win[t];if(l.zoom)return;let g=s.currentTarget.closest("section"),d=g?g.getBoundingClientRect():{width:500,height:400};this._drag={id:t,mode:r||"move",x:s.clientX,y:s.clientY,dx:l.dx,dy:l.dy,w0:d.width,h0:d.height},this.state.front!==t&&this.setState({front:t});try{s.currentTarget.setPointerCapture(s.pointerId)}catch{}s.stopPropagation()}dragMove(t){let s=this._drag;if(!s)return;let r=this._stage?this._stage.getBoundingClientRect():{width:1e3,height:600};if(s.mode==="resize"){let d=Math.round(Math.max(320,Math.min(r.width-16,s.w0+t.clientX-s.x))),x=Math.round(Math.max(220,Math.min(r.height-16,s.h0+t.clientY-s.y)));this.setWin(s.id,{rw:d,rh:x});return}let l=Math.max(-r.width*.45,Math.min(r.width*.5,s.dx+t.clientX-s.x)),g=Math.max(-r.height*.1,Math.min(r.height*.6,s.dy+t.clientY-s.y));this.setWin(s.id,{dx:Math.round(l),dy:Math.round(g)})}dragEnd(){this._drag=null}copy(t,s){let r=()=>{this.setState({copied:t}),clearTimeout(this._ct),this._ct=setTimeout(()=>this.setState({copied:""}),2e3)};try{navigator.clipboard.writeText(s).then(r,r)}catch{r()}}renderVals(){let t=this.state,s=this.themeName(),r=Ue[s],l=s==="dark",g=t.w||1280,d=g<640,x=g>=960,u=g>=760,b={agent:{l:"3.5%",t:"10%",w:"45%",h:"80%"},term:{l:"51.5%",t:"10%",w:"45%",h:"80%"}},v={l:"2%",t:"3%",w:"96%",h:"94%"},E={};["agent","term"].forEach(a=>{let h=t.win[a],y=h.zoom?v:b[a];E[a]={open:h.open,body:!h.min,minStr:h.min?"true":"false",zoomStr:h.zoom?"true":"false",l:u?y.l:"auto",t:u?y.t:"auto",w:u?h.rw&&!h.zoom?h.rw+"px":y.w:"100%",h:h.min?"auto":u?h.rh&&!h.zoom?h.rh+"px":y.h:a==="term"?"460px":"440px",dx:u&&!h.zoom?h.dx:0,dy:u&&!h.zoom?h.dy:0,z:t.front===a?3:2,front:()=>{t.front!==a&&this.setState({front:a})},drag:z=>this.dragStart(a,z),resize:z=>this.dragStart(a,z,"resize"),close:()=>this.setWin(a,{open:!1,zoom:!1}),min:()=>this.setWin(a,{min:!h.min}),zoom:()=>{this.setWin(a,{zoom:!h.zoom,min:!1}),this.setState({front:a})}}});let Q=["agent","term"].filter(a=>!t.win[a].open).map(a=>({label:a==="term"?"Terminal":"Claude Code",reopen:()=>this.setWin(a,{open:!0,min:!1})})),D=t.agentState==="working",J=t.agentLog.length-1,ze=t.agentLog.map((a,h)=>a.kind==="user"?{text:a.text,sub:"",hasSub:!1,mark:"\u276F",markColor:"#8A8A8A",color:k,bg:"#2A2A2A",margin:"0 -14px",pad:"3px 14px"}:{text:a.text,sub:a.sub||"",hasSub:a.kind==="tool",mark:"\u25CF",markColor:a.kind==="tool"?D&&h===J?"#8A8A8A":"#7BC47F":k,color:k,bg:"transparent",margin:"0",pad:"0"}),$=D&&t.spinT0?Math.max(0,Math.floor(((t.paused?this._pausedAt:Date.now())-t.spinT0)/1e3)):0,le=["\xB7","\u2722","\u2733","\u2736","\u273B","\u273D","\u273B","\u2736","\u2733","\u2722"],de=["Unraveling","Percolating","Noodling","Simmering"],ee=120+$*63,Me=this._reduce?"\u273B":le[(t.tick||0)%le.length],De=de[Math.floor($/6)%de.length],Te=$+"s \xB7 \u2193 "+(ee>=1e3?(ee/1e3).toFixed(1)+"k":ee)+" tokens",Be=(D?"\u2733 ":"")+(t.agentTask||"web-app")+" \u2014 claude",Fe=t.showing===0?Ye:t.step>=B.length&&!t.busy?Ke:B[t.showing-1],Pe=Math.max(1,t.playing&&t.fillStep?t.fillStep:t.showing),Re=B.map((a,h)=>{let y=h+1,z=y===t.fillStep&&t.playing,_=z?t.fillPct:y<=t.step?100:0,I=y===Pe;return{title:a.title,aria:"Step "+y+": "+a.title.replace(/\.$/,""),cur:y===t.showing?"step":"false",pct:I?_:0,dotW:I?36:8,trans:z?t.fillTrans:"none",go:()=>this.goStep(y)}}),te=t.step>=B.length&&!t.busy&&!t.playing,ne=t.playing&&!t.paused,He=ne?"Pause walkthrough":te?"Replay walkthrough":"Play walkthrough",pe=t.showing===0&&!t.playing,he=t.showing>=B.length,$e=t.sessions.length,Le=this.bbHdr(t),L=M.filter(a=>t.held.includes(a.id)),Ne=L.map(a=>({path:a.path,size:w(a.gb),aria:"Restore "+a.path,restore:()=>this.restore(a.id)})),N=this.cleanable(t),j=N.filter(a=>!t.unchecked.includes(a.id)),je=N.map(a=>{let h=!t.unchecked.includes(a.id);return{path:a.path,size:w(a.gb),short:a.short,on:h,checked:h?"true":"false",fg:h?k:F,boxBg:h?k:"transparent",boxBorder:h?k:"#6B6B6B",toggle:()=>this.setState({unchecked:h?t.unchecked.concat([a.id]):t.unchecked.filter(y=>y!==a.id)})}}),Ie=[["review","To review"],["holding","Holding ("+L.length+")"]].map(([a,h])=>{let y=t.revTab===a;return{label:h,sel:y?"true":"false",bg:y?"#3A3A3A":"transparent",fg:y?k:F,pick:()=>this.setState({revTab:a})}}),ce=t.chat.map(a=>a.role==="user"?{text:a.text,align:"flex-end",bg:"#2E2E2E",border:"0",pad:"7px 10px",font:"inherit",size:13,color:k}:a.role==="tool"?{text:a.text,align:"flex-start",bg:"transparent",border:"0",pad:"0 2px",font:"'Commit Mono', ui-monospace, monospace",size:11,color:F}:{text:a.text,align:"flex-start",bg:"transparent",border:"1px solid #333333",pad:"7px 10px",font:"inherit",size:13,color:k}),We=[["space","What\u2019s using my disk?"],["why","Is a worktree safe to remove?"],["delete","Delete it for me"]].map(([a,h])=>({label:h,ask:()=>this.ask(a)})),be=t.mapW||900,ge=Math.round(Math.max(260,Math.min(420,be*(d?1.2:.5)))),Oe=d,ie={clean:{bg:"#EDEDED",fg:"#1C1C1C",sub:"#5C5C5C",border:"0",chip:"transparent",chipPad:"0"},held:{bg:"#1C1C1C",fg:F,sub:F,border:"1px dashed #6B6B6B",chip:"transparent",chipPad:"0"},protected:{bg:"repeating-linear-gradient(-45deg, #EDEDED 0 1.25px, #1C1C1C 1.25px 6px)",fg:k,sub:F,border:"1px solid #EDEDED",chip:"#1C1C1C",chipPad:"1px 4px"},other:{bg:"#3A3A3A",fg:k,sub:"#B5B5B5",border:"0",chip:"transparent",chipPad:"0"}};ie.session=ie.protected;let qe=M.map(a=>{let h=this.status(a),y=Oe?{l:a.y,t:a.x,w:a.h,h:a.w}:{l:a.x,t:a.y,w:a.w,h:a.h},z=y.w/100*be,_=y.h/100*ge,I=Math.ceil((h==="held"?10:a.path.length)*6.6/Math.max(1,z-14)),xe=z>=64&&_>=14+15*I,_e=z>=44&&_>=26+(xe?15*I:0),se=t.sel===a.id,Ge={clean:"safe to clear",held:"in holding",protected:"protected",session:"protected by a session",other:"not touched"}[h];return Object.assign({},ie[h],{l:y.l,t:y.t,w:y.w,h:y.h,label:h==="held"?"in holding":a.path.replace(/\//g,"/\u200B"),sizeLabel:w(a.gb),showPath:xe,showSize:_e,ring:se?"inset 0 0 0 2px #1C1C1C, inset 0 0 0 4px #FFFFFF":"none",pressed:se?"true":"false",aria:a.path+", "+w(a.gb)+", "+Ge,pick:()=>this.setState({sel:se?null:a.id})})}),S=M.find(a=>a.id===t.sel),ue={path:"",size:"",status:"",reason:"",canClean:!1,canRestore:!1};if(S){let a=this.status(S);ue={path:S.path,size:w(S.gb),reason:a==="session"?"A session is running in "+S.proj+", so this is protected until bb done.":S.why,status:{clean:"Safe to clear",held:"In holding",protected:"Protected",session:"Protected by a session",other:"Not touched"}[a],canClean:a==="clean",canRestore:a==="held"}}let Qe={clean:w(this.sum(this.cleanable(t))),prot:w(this.sum(M.filter(a=>["protected","session"].includes(this.status(a))))),held:w(this.sum(L))},V=G.find(a=>a.id===t.inst)||G[0],Ve=G.map(a=>{let h=a.id===V.id;return{label:a.label,sel:h?"true":"false",bar:h?"var(--fg)":"transparent",color:h?"var(--fg)":"var(--muted)",chipBorder:h?"var(--fg)":"var(--line)",pick:()=>this.setState({inst:a.id})}});return{t:r,isDark:l,isLight:!l,logoBg:l?"#1E1E1E":"#FFFFFF",logoFg:l?"#FFFFFF":"#111111",themeLabel:l?"Switch to light theme":"Switch to dark theme",toggleTheme:()=>this.toggleTheme(),setRoot:a=>{this._root=a,a&&a.ownerDocument&&(a.ownerDocument.documentElement.style.background=r.bg)},setTerm:a=>{this._term=a},setAgent:a=>{this._agent=a},setStage:a=>{this._stage=a},setChat:a=>{this._chat=a},setMap:a=>{a&&a!==this._map&&this._ro&&this._ro.observe(a),this._map=a},notNarrow:!d,gut:d?20:x?40:24,heroPadTop:x?88:48,heroSize:d?28:x?36:32,stageTop:x?56:36,stageH:u?"620px":"auto",stagePad:u?"0":"16px",stageDisplay:u?"block":"flex",winPos:u?"absolute":"relative",chipPos:u?"absolute":"relative",dockPos:u?"absolute":"relative",dockShift:u?"translateX(-50%)":"none",dockLeft:u?"50%":"auto",dockBottom:u?"14px":"auto",win:E,anyClosed:Q.length>0,closedWins:Q,dragMove:a=>this.dragMove(a),dragEnd:()=>this.dragEnd(),dragCursor:u?"grab":"default",agentLog:ze,agentTitle:Be,spin:D,spinGlyph:Me,spinWord:De,spinMeta:Te,ccText:t.ccText,ccBusy:t.ccBusy||t.busy,ccType:a=>this.setState({ccText:a.target.value}),ccSubmit:a=>{a.preventDefault(),this.ccSend(t.ccText)},ccHint:D?"":'Try "how much disk can I free?"',ccRight:D?"":"\u25D0 medium \xB7 /effort",ccFoot:D?"(shift+tab to cycle) \xB7 esc to interrupt":"(shift+tab to cycle)",termSize:12,busy:t.busy,bbRows:t.bbRows,bbText:t.bbText,bbSpin:t.bbSpin,bbTitle:(t.bbSession||"~")+" \u2014 busboy",bbSpinGlyph:this._reduce?"\u283C":ve[(t.tick||0)%ve.length],bbSpinSecs:t.bbSpin?Math.max(0,Math.floor(((t.paused?this._pausedAt:Date.now())-t.bbSpinT0)/1e3)):0,bbHdr:Le,bbCwd:"~/code/web-app",bbSpinLabel:t.bbSpinLabel,bbAsk:t.bbAsk&&!t.bbSpin,bbAskLabel:t.bbAskLabel,bbPrompt:t.bbAsk?"?":"\u276F",bbRight:t.bbRunning||t.bbAsk||t.bbSpin?"esc cancel":"/ commands \xB7 ctrl+c quit",bbStatus:this.bbStatusL(t),
bbLocked:t.busy,
bbHint:t.busy?t.paused?"Paused. Press play, or skip to the next step.":"":t.bbAsk?"Type your answer, then Enter":BPHINT[t.bbPlaceholder],
bbType:event=>this.setState({bbText:event.target.value,bbMenuIndex:0}),
bbSubmit:event=>{
  event.preventDefault();
  if(this.bbMenuOpen(this.state)){
    const selected=this.bbMenu(this.bbMenuQuery(this.state))[this.state.bbMenuIndex];
    if(selected)this.bbPick(selected[0]);
  }else this.bbUserSend();
},
bbKey:event=>this.bbKey(event),
bbMenuOpen:this.bbMenuOpen(t),
bbChoices:this.bbMenuOpen(t)?this.bbMenu(this.bbMenuQuery(t)).map(([name,desc],index)=>({
  name,desc,selected:index===t.bbMenuIndex,pick:()=>this.bbPick(name)
})):[],
bbSetCmd:node=>{this._cmd=node},
bbMenuToggle:()=>{
  this.setState(state=>({bbMenuForced:!this.bbMenuOpen(state),bbText:"",bbMenuIndex:0}),()=>this._cmd?.focus());
},
cardCommands:t.cardCommands,
story:Fe,steps:Re,playLabel:He,playing:t.playing,icoPause:ne,icoPlay:!ne&&!te,icoReplay:te,atStart:pe,atEnd:he,prevOp:pe?.35:1,nextOp:he?.35:1,prevStep:()=>this.goStep(t.showing-1),nextStep:()=>this.goStep(t.showing+1),ctlKey:a=>{a.key==="ArrowLeft"?(a.preventDefault(),this.goStep(t.showing-1)):a.key==="ArrowRight"&&(a.preventDefault(),this.goStep(t.showing+1))},togglePlay:()=>this.togglePlay(),resizeDisplay:u?"flex":"none",resetStory:()=>this.restartStory(),revTabs:Ie,showReview:t.revTab==="review",showHolding:t.revTab==="holding",holdEmpty:!L.length,holdAny:L.length>0,heldList:Ne,restoreAll:()=>this.restoreAll(),revList:je,revEmpty:!N.length,revAny:N.length>0,revNone:!j.length,revOpacity:j.length?1:.4,revSummary:j.length+" of "+N.length+" picked, "+w(this.sum(j)),revMove:()=>{this.moveMany(j.map(a=>a.id),"bb rm "+j.map(a=>a.path).join(" ")),this.setState({revTab:"holding"})},chat:ce,chatEmpty:!ce.length,asks:We,mapH:ge,leaves:qe,noSel:!S,hasSel:!!S,sel:ue,tot:Qe,cleanSel:()=>S&&this.moveMany([S.id],"bb rm "+S.path),restoreSel:()=>S&&this.restore(S.id),secPad:x?120:72,h2Size:d?24:28,heroCopyLabel:t.copied==="hero"?"Copied":"Install busboy",copyInstall:()=>this.copy("hero",G[0].cmd),copyHero:()=>this.copy("hero",V.cmd),heroCopied:t.copied==="hero",heroNotCopied:t.copied!=="hero",heroCopyAria:t.copied==="hero"?"Copied install command":"Copy install command",heroCopyNote:t.copied==="hero"?"Copied. Paste it in your terminal.":"macOS 13 and later",heroCmdSize:d?12:15,heroCmdPad:d?"12px":"14px 16px",installTabs:Ve,installCmd:V.cmd,installSize:d?12:14,tabCopyLabel:t.copied==="tab"?"Copied":"Copy",copyTab:()=>this.copy("tab",V.cmd),installBoxPad:d?"20px":"32px",partyMinH:d?240:360,partyPull:d?8:16,partyCls:l?"bb-party-d":"bb-party-l"}}},Ae=n=>e("div",{ref:n.setRoot,style:"--bg: "+i(n.t?.bg)+"; --fg: "+i(n.t?.fg)+"; --muted: "+i(n.t?.muted)+"; --line: "+i(n.t?.line)+"; --wash: "+i(n.t?.wash)+"; --card: "+i(n.t?.card)+"; --ctl: "+i(n.t?.ctl)+"; --pill: "+i(n.t?.pill)+"; --dot: "+i(n.t?.dot)+"; --inv: "+i(n.t?.inv)+"; --inv-fg: "+i(n.t?.invFg)+"; color-scheme: "+i(n.t?.scheme)+"; background: var(--bg); color: var(--fg); font-family: Geist, 'Schibsted Grotesk', system-ui, -apple-system, sans-serif; font-size: 16px; line-height: 1.5; -webkit-font-smoothing: antialiased; min-height: 100vh"},`

  `,`
  `,e("header",{style:"position: sticky; top: 0; z-index: 50; background: var(--bg); border-bottom: 1px solid var(--line)"},`
    `,e("div",{style:"max-width: 1200px; margin: 0 auto; padding: 0 "+i(n.gut)+"px; height: 60px; display: flex; align-items: center; gap: 8px"},`
      `,e("a",{href:"./","aria-label":"busboy home",style:"display: inline-flex; align-items: center; gap: 10px; text-decoration: none; font-weight: 600; font-size: 19px; letter-spacing: -0.015em; margin-right: auto"},`
        `,e("svg",{width:"26",height:"26",viewBox:"0 0 1024 1024","aria-hidden":"true",style:"flex: none"},e("rect",{width:"1024",height:"1024",rx:"230",fill:f(n.logoBg)}),e("g",{transform:"translate(142.1 82.6) scale(0.8631)"},e("g",{fill:f(n.logoFg)},e("g",{transform:"rotate(24 512 600)"},e("rect",{x:"462",y:"170",width:"100",height:"400",rx:"50"}),e("rect",{x:"326",y:"520",width:"372",height:"104",rx:"52"}),e("path",{d:"M330 648H694A64 64 0 0 1 758 712V780A64 64 0 0 1 694 844H665H665V775A23 23 0 0 0 619 775V844H536V775A23 23 0 0 0 490 775V844H407V775A23 23 0 0 0 361 775V844H330A64 64 0 0 1 266 780V712A64 64 0 0 1 330 648Z"})),e("path",{d:"M250 190Q276.4 273.6 360 300Q276.4 326.4 250 410Q223.6 326.4 140 300Q223.6 273.6 250 190Z"}),e("path",{d:"M400 92Q413.92 136.08 458 150Q413.92 163.92 400 208Q386.08 163.92 342 150Q386.08 136.08 400 92Z"})))),`
        busboy
      `),`
      `,e("nav",{"aria-label":"Main",style:"display: flex; align-items: center; gap: 2px; font-size: 14px"},`
        `,e("a",{class:"bb-l",href:"docs/",style:"padding: 10px 8px; color: var(--muted); text-decoration: none"},"Docs"),`
        `,e("a",{class:"bb-l",href:"changelog/",style:"padding: 10px 8px; color: var(--muted); text-decoration: none"},"Changelog"),`
        `,n.notNarrow?[e("a",{class:"bb-l",href:"https://github.com/burgoa-labs/busboy",style:"padding: 10px 8px; color: var(--muted); text-decoration: none"},"GitHub")]:null,`
      `),`
      `,e("button",{type:"button",class:"bb-h",onclick:n.toggleTheme,"aria-label":f(n.themeLabel),title:f(n.themeLabel),style:"width: 38px; height: 38px; flex: none; display: grid; place-items: center; background: transparent; border: 1px solid var(--line); border-radius: 999px"},`
        `,n.isDark?[e("svg",{width:"17",height:"17",viewBox:"0 0 24 24",fill:"none",stroke:"currentColor","stroke-width":"1.75","stroke-linecap":"round","aria-hidden":"true"},e("circle",{cx:"12",cy:"12",r:"4"}),e("path",{d:"M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"}))]:null,`
        `,n.isLight?[e("svg",{width:"17",height:"17",viewBox:"0 0 24 24",fill:"none",stroke:"currentColor","stroke-width":"1.75","stroke-linecap":"round","stroke-linejoin":"round","aria-hidden":"true"},e("path",{d:"M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5Z"}))]:null,`
      `),`
      `,n.notNarrow?[`
        `,e("a",{class:"bb-p",href:"#install",style:"display: inline-flex; align-items: center; height: 38px; padding: 0 16px; margin-left: 4px; border-radius: 999px; background: var(--inv); color: var(--inv-fg); text-decoration: none; font-size: 14px; font-weight: 500"},"Install"),`
      `]:null,`
    `),`
  `),`

  `,e("main",{},`
    `,`
    `,e("section",{style:"max-width: 1200px; margin: 0 auto; padding: "+i(n.heroPadTop)+"px "+i(n.gut)+"px 0"},`
      `,e("h1",{style:"margin: 0 auto; max-width: 960px; text-align: center; font-size: "+i(n.heroSize)+"px; line-height: 1.2; font-weight: 400; letter-spacing: -0.02em; text-wrap: balance"},"Clean your disk after every agent session."),`
      `,e("p",{style:"margin: 16px auto 0; max-width: 680px; text-align: center; font-size: 17px; line-height: 1.45; color: var(--muted); text-wrap: pretty"},"busboy cleans up your disk after agentic development: open worktrees with replicated node_modules and similar artifacts take up space on macOS, and a lot of that data is stale and redundant after you've shipped."),`
      `,`
      `,e("div",{style:"margin: 28px auto 0; max-width: 560px"},`
        `,e("div",{style:"display: flex; align-items: stretch; background: var(--wash); border: 1px solid var(--line); border-radius: 10px; overflow: hidden"},`
          `,e("code",{style:"flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; padding: "+i(n.heroCmdPad)+"; overflow-x: auto; white-space: nowrap; font-size: "+i(n.heroCmdSize)+"px; line-height: 1.4"},e("span",{"aria-hidden":"true",style:"color: var(--muted); user-select: none"},"$"),e("span",{},i(n.installCmd))),`
          `,e("button",{type:"button",class:"bb-h",onclick:n.copyHero,"aria-label":f(n.heroCopyAria),title:"Copy",style:"flex: none; width: 52px; display: grid; place-items: center; background: transparent; border: 0; border-left: 1px solid var(--line); color: var(--fg)"},`
            `,n.heroCopied?[e("svg",{width:"16",height:"16",viewBox:"0 0 16 16",fill:"none",stroke:"currentColor","stroke-width":"1.75","stroke-linecap":"round","stroke-linejoin":"round","aria-hidden":"true"},e("path",{d:"M3 8.5l3.25 3.25L13 4.5"}))]:null,`
            `,n.heroNotCopied?[e("svg",{width:"16",height:"16",viewBox:"0 0 16 16",fill:"none",stroke:"currentColor","stroke-width":"1.5","aria-hidden":"true"},e("rect",{x:"5.25",y:"5.25",width:"8.5",height:"8.5",rx:"1.5"}),e("path",{d:"M10.75 5.25V3.75a1.5 1.5 0 0 0-1.5-1.5h-5.5a1.5 1.5 0 0 0-1.5 1.5v5.5a1.5 1.5 0 0 0 1.5 1.5h1.5"}))]:null,`
          `),`
        `),`
        `,e("div",{style:"display: flex; flex-direction: column; align-items: center; gap: 8px; margin-top: 12px"},`
          `,e("div",{role:"tablist","aria-label":"Install method",style:"display: flex; gap: 6px"},`
            `,A(n.installTabs).map(o=>[`
              `,e("button",{type:"button",role:"tab","aria-selected":f(o?.sel),onclick:o?.pick,style:"height: 28px; padding: 0 10px; font-size: 13px; border-radius: 6px; background: transparent; border: 1px solid "+i(o?.chipBorder)+"; color: "+i(o?.color)},i(o?.label)),`
            `]),`
          `),`
          `,e("span",{"aria-live":"polite",style:"font-size: 13px; color: var(--muted)"},i(n.heroCopyNote)),`
        `),`
      `),`
      `,e("div",{style:"display: flex; flex-wrap: wrap; align-items: center; justify-content: center; gap: 10px; margin-top: 24px"},`
        `,e("a",{class:"bb-p",href:"docs/#quickstart",style:"display: inline-flex; align-items: center; height: 44px; padding: 0 20px; font-size: 15px; border-radius: 999px; background: var(--inv); color: var(--inv-fg); text-decoration: none"},"Quickstart"),`
        `,e("a",{class:"bb-h",href:"docs/",style:"display: inline-flex; align-items: center; height: 44px; padding: 0 20px; font-size: 15px; border-radius: 999px; background: var(--wash); text-decoration: none"},"Read the docs"),`
      `),`

      `,`
      `,e("div",{class:"bb-grain bb-field",ref:n.setStage,style:"position: relative; margin-top: "+i(n.stageTop)+"px; height: "+i(n.stageH)+"; padding: "+i(n.stagePad)+"; display: "+i(n.stageDisplay)+"; flex-direction: column; gap: 14px; border-radius: 6px; overflow: hidden"},`

        `,`
        `,n.win?.agent?.open?[`
        `,e("section",{class:"bb-win","aria-label":"Claude Code window",onpointerdown:n.win?.agent?.front,style:"position: "+i(n.winPos)+"; left: "+i(n.win?.agent?.l)+"; top: "+i(n.win?.agent?.t)+"; width: "+i(n.win?.agent?.w)+"; height: "+i(n.win?.agent?.h)+"; transform: translate("+i(n.win?.agent?.dx)+"px, "+i(n.win?.agent?.dy)+"px); z-index: "+i(n.win?.agent?.z)+"; display: flex; flex-direction: column; background: #1C1C1C; color: #EDEDED; border-radius: 10px; overflow: hidden; box-shadow: 0 0 0 1px rgba(0,0,0,0.4), 0 30px 70px -20px rgba(40,30,60,0.45)"},`
          `,e("div",{onpointerdown:n.win?.agent?.drag,onpointermove:n.dragMove,onpointerup:n.dragEnd,style:"position: relative; flex: none; height: 34px; display: flex; align-items: center; padding: 0 12px; background: #262626; border-bottom: 1px solid #333333; cursor: "+i(n.dragCursor)+"; touch-action: none; user-select: none"},`
            `,e("div",{style:"display: flex; gap: 2px"},`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.agent?.close,"aria-label":"Close Claude Code window",style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #FF5F57; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.agent?.min,"aria-label":"Minimize Claude Code window","aria-pressed":f(n.win?.agent?.minStr),style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #FEBC2E; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.agent?.zoom,"aria-label":"Zoom Claude Code window","aria-pressed":f(n.win?.agent?.zoomStr),style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #28C840; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
            `),`
            `,e("span",{style:"position: absolute; left: 50%; transform: translateX(-50%); font-size: 12px; color: #A3A3A3; white-space: nowrap; pointer-events: none; max-width: calc(100% - 160px); overflow: hidden; text-overflow: ellipsis"},i(n.agentTitle)),`
          `),`
          `,n.win?.agent?.body?[`
            `,e("div",{ref:n.setAgent,role:"log","aria-live":"polite","aria-label":"Claude Code session",style:"flex: 1; min-height: 0; overflow-y: auto; overflow-x: hidden; padding: 14px 14px 6px; display: flex; flex-direction: column; gap: 12px; font-family: 'Commit Mono', ui-monospace, Menlo, monospace; font-size: 12px; line-height: 1.5; color: #EDEDED"},`
              `,e("div",{style:"display: flex; align-items: center; gap: 12px; padding-bottom: 2px"},`
                `,e("span",{"aria-hidden":"true",style:"flex: none; width: 34px; height: 34px; display: grid; place-items: center; border: 1px solid #3A3A3A; border-radius: 6px; font-size: 17px; color: #D7845E"},"\u273B"),`
                `,e("div",{style:"display: flex; flex-direction: column; min-width: 0"},`
                  `,e("span",{},e("b",{style:"font-weight: 600"},"Claude Code")," ",e("span",{style:"color: #8A8A8A"},"v2.1.346")),`
                  `,e("span",{style:"color: #8A8A8A"},"Opus 5.5 \xB7 Claude Pro"),`
                  `,e("span",{style:"color: #8A8A8A"},"~/code/web-app"),`
                `),`
              `),`
              `,A(n.agentLog).map(o=>[`
                `,e("div",{style:"display: flex; flex-direction: column; gap: 1px; margin: "+i(o?.margin)+"; padding: "+i(o?.pad)+"; background: "+i(o?.bg)},`
                  `,e("span",{style:"display: flex; gap: 8px"},e("span",{"aria-hidden":"true",style:"flex: none; width: 1em; color: "+i(o?.markColor)},i(o?.mark)),e("span",{style:"min-width: 0; color: "+i(o?.color)+"; white-space: pre-wrap; overflow-wrap: anywhere"},i(o?.text))),`
                  `,o?.hasSub?[e("span",{style:"display: flex; gap: 8px; padding-left: 4px; color: #8A8A8A"},e("span",{"aria-hidden":"true",style:"flex: none"},"\u23BF"),e("span",{style:"min-width: 0; white-space: pre-wrap; overflow-wrap: anywhere"},i(o?.sub)))]:null,`
                `),`
              `]),`
              `,n.spin?[`
                `,e("div",{style:"display: flex; gap: 8px; color: #D7845E"},e("span",{"aria-hidden":"true",style:"flex: none; width: 1em"},i(n.spinGlyph)),e("span",{},i(n.spinWord)+"\u2026 ",e("span",{style:"color: #8A8A8A"},"("+i(n.spinMeta)+")"))),`
              `]:null,`
            `),`
            `,e("form",{onsubmit:n.ccSubmit,style:"flex: none; padding: 0 14px 10px; font-family: 'Commit Mono', ui-monospace, Menlo, monospace; font-size: 12px; line-height: 1.5"},`
              `,e("div",{"aria-hidden":"true",style:"height: 18px; text-align: right; color: #8A8A8A"},i(n.ccRight)),`
              `,e("div",{style:"display: flex; align-items: center; gap: 8px; padding: 6px 0; border-top: 1px solid #4A4A4A; border-bottom: 1px solid #4A4A4A"},`
                `,e("span",{"aria-hidden":"true",style:"flex: none; color: #EDEDED"},"\u276F"),`
                `,e("label",{for:"bb-cc",style:"position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0)"},"Message Claude Code, then press Return"),`
                `,e("input",{id:"bb-cc",class:"bb-in",value:i(n.ccText),oninput:n.ccType,disabled:!!n.ccBusy,placeholder:f(n.ccHint),autocomplete:"off",autocapitalize:"off",spellcheck:!1,style:"flex: 1; width: 100%; min-width: 0; background: transparent; border: 0; padding: 0; color: #EDEDED; caret-color: #EDEDED; font: inherit"}),`
              `),`
              `,e("div",{style:"padding-top: 5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; color: #8A8A8A"},e("span",{style:"color: #D9A55B"},"\u25B8\u25B8 auto mode on")," "+i(n.ccFoot)),`
            `),`
          `]:null,`
                  `,e("div",{"aria-hidden":"true",onpointerdown:n.win?.agent?.resize,onpointermove:n.dragMove,onpointerup:n.dragEnd,style:"position: absolute; right: 0; bottom: 0; z-index: 4; width: 18px; height: 18px; display: "+i(n.resizeDisplay)+"; align-items: flex-end; justify-content: flex-end; padding: 3px; box-sizing: border-box; cursor: nwse-resize; touch-action: none"},e("svg",{width:"9",height:"9",viewBox:"0 0 9 9",fill:"none",stroke:"#6B6B6B","stroke-width":"1.2","stroke-linecap":"round"},e("path",{d:"M8 1 1 8M8 4.5 4.5 8"}))),`
        `),`
        `]:null,`

        `,`
        `,n.win?.term?.open?[`
        `,e("section",{class:"bb-win bb-demo","aria-label":"busboy window",onpointerdown:n.win?.term?.front,style:"position: "+i(n.winPos)+"; left: "+i(n.win?.term?.l)+"; top: "+i(n.win?.term?.t)+"; width: "+i(n.win?.term?.w)+"; height: "+i(n.win?.term?.h)+"; transform: translate("+i(n.win?.term?.dx)+"px, "+i(n.win?.term?.dy)+"px); z-index: "+i(n.win?.term?.z)+"; display: flex; flex-direction: column; background: #1E1F24; color: #E6E7EA; border-radius: 10px; overflow: hidden; box-shadow: 0 0 0 1px rgba(0,0,0,0.4), 0 30px 70px -20px rgba(40,30,60,0.45)"},`
          `,e("div",{onpointerdown:n.win?.term?.drag,onpointermove:n.dragMove,onpointerup:n.dragEnd,style:"position: relative; flex: none; height: 34px; display: flex; align-items: center; padding: 0 12px; background: #262626; border-bottom: 1px solid #333333; cursor: "+i(n.dragCursor)+"; touch-action: none; user-select: none"},`
            `,e("div",{style:"display: flex; gap: 2px"},`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.term?.close,"aria-label":"Close busboy window",style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #FF5F57; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.term?.min,"aria-label":"Minimize busboy window","aria-pressed":f(n.win?.term?.minStr),style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #FEBC2E; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
              `,e("button",{type:"button",class:"bb-tl",onclick:n.win?.term?.zoom,"aria-label":"Zoom busboy window","aria-pressed":f(n.win?.term?.zoomStr),style:"width: 20px; height: 20px; padding: 0; border: 0; background: transparent; display: grid; place-items: center"},e("span",{style:"width: 12px; height: 12px; border-radius: 50%; background: #28C840; box-shadow: inset 0 0 0 0.5px rgba(0,0,0,0.25)"})),`
            `),`
            `,e("span",{style:"position: absolute; left: 50%; transform: translateX(-50%); font-size: 12px; color: #A3A3A3; white-space: nowrap; pointer-events: none; max-width: calc(100% - 160px); overflow: hidden; text-overflow: ellipsis"},i(n.bbTitle)),`
          `),`
          `,n.win?.term?.body?[`
              `,e("div",{class:"bb-demo-header"},`
                `,e("span",{"aria-hidden":"true",style:"flex: none; width: 34px; height: 34px; box-sizing: border-box; display: block; border: 1px solid #2E2E2E; border-radius: 8px; overflow: hidden"},e("svg",{width:"32",height:"32",viewBox:"0 0 1024 1024","aria-hidden":"true",style:"display: block"},e("rect",{width:"1024",height:"1024",rx:"230",fill:"#1E1E1E"}),e("g",{transform:"translate(142.1 82.6) scale(0.8631)"},e("g",{fill:"#FFFFFF"},e("g",{transform:"rotate(24 512 600)"},e("rect",{x:"462",y:"170",width:"100",height:"400",rx:"50"}),e("rect",{x:"326",y:"520",width:"372",height:"104",rx:"52"}),e("path",{d:"M330 648H694A64 64 0 0 1 758 712V780A64 64 0 0 1 694 844H665H665V775A23 23 0 0 0 619 775V844H536V775A23 23 0 0 0 490 775V844H407V775A23 23 0 0 0 361 775V844H330A64 64 0 0 1 266 780V712A64 64 0 0 1 330 648Z"})),e("path",{d:"M250 190Q276.4 273.6 360 300Q276.4 326.4 250 410Q223.6 326.4 140 300Q223.6 273.6 250 190Z"}),e("path",{d:"M400 92Q413.92 136.08 458 150Q413.92 163.92 400 208Q386.08 163.92 342 150Q386.08 136.08 400 92Z"}))))),`
                `,e("div",{style:"display: flex; flex-direction: column; min-width: 0"},`
                  `,e("b",{style:"font-weight: 600; color: #FFFFFF"},"busboy v1.0.0"),`
                  `,e("span",{style:"color: #878A94"},i(n.bbHdr)),`
                  `,e("span",{style:"color: #878A94"},i(n.bbCwd)),`
                `),`
              `),`
            `,e("div",{ref:n.setTerm,class:"bb-demo-output",role:"log","aria-live":"polite","aria-label":"busboy",style:"flex: 1; min-height: 0; padding: 0 14px 6px; font-family: 'Commit Mono', ui-monospace, Menlo, monospace; font-size: "+i(n.termSize)+"px; line-height: 1.5"},`
              `,A(n.bbRows).map(o=>{
                const fields=BParts.map(part=>o?.[part]?e("span",{
                    class:o?.pathPart===part?"bb-demo-path":o?.labelPart===part?"bb-demo-label":undefined,
                    title:o?.pathPart===part?o.path:undefined,
                    style:"color: "+i(o["c"+part])+"; font-weight: "+i(o["w"+part])
                  },o?.pathPart===part?[e("span",{class:"bb-path-wide"},BMiddle(o.path,o.pathWidth)),e("span",{class:"bb-path-short"},o.shortPath??BMiddle(o.path,25))]:BRenderText(o[part])):null);
                const rowClass="bb-demo-row"+(o?.indent?" bb-demo-hang":o?.leftover?" bb-demo-leftover":"")+
                  (o?.layout?" bb-demo-"+o.layout:"");
                return e("div",{class:rowClass,style:o?.indent?"--bb-demo-prefix: "+o.indent+"ch":undefined},
                  o?.leftover?[fields[0],e("span",{class:"bb-demo-leftover-detail"},fields.slice(1))]:
                  o?.layout==="review"?[e("span",{class:"bb-demo-review-meta"},fields.slice(0,3)),...fields.slice(3)]:fields);
              }),`
            `),`
            `,e("form",{onsubmit:n.bbSubmit,style:"flex: none; padding: 0 14px 8px; font-family: 'Commit Mono', ui-monospace, Menlo, monospace; font-size: "+i(n.termSize)+"px; line-height: 1.5"},`
              `,e("div",{class:"bb-demo-activity"},
                n.bbSpin?[i(n.bbSpinGlyph)+" "+i(n.bbSpinLabel),e("span",{style:"color: #878A94"}," · "+i(n.bbSpinSecs)+"s · esc to cancel")]
                :n.bbAsk?["? "+i(n.bbAskLabel)+" is asking.",e("span",{style:"color: #878A94"}," Type your answer, then Enter · esc answers no")]
                :e("span",{class:"bb-demo-idle"},"◐ nothing moves until you confirm")),`
              `,e("div",{style:"display: flex; align-items: center; gap: 8px; padding: 6px 0; border-top: 1px solid #3A3B42; border-bottom: 1px solid #3A3B42"},`
                `,e("span",{"aria-hidden":"true",style:"flex: none; color: #FFFFFF"},i(n.bbPrompt)),`
                `,e("label",{for:"bb-cmd",style:"position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0)"},"Ask busboy or type a bb command, then press Return"),`
                `,e("input",{id:"bb-cmd",class:"bb-in",ref:n.bbSetCmd,value:i(n.bbText),oninput:n.bbType,onkeydown:n.bbKey,disabled:!!n.bbLocked,placeholder:f(n.bbHint),autocomplete:"off",autocapitalize:"off",spellcheck:!1,style:"flex: 1; width: 100%; min-width: 0; background: transparent; border: 0; padding: 0; color: #E6E7EA; caret-color: #E6E7EA; font: inherit"}),`
              `),`
              `,e("div",{class:"bb-demo-footer"},
                e("span",{class:"bb-demo-holding",title:i(n.bbStatus?.holding)+i(n.bbStatus?.expiry)+i(n.bbStatus?.last)},
                  e("span",{},i(n.bbStatus?.holding)),e("span",{class:"bb-demo-expiry"},i(n.bbStatus?.expiry)),e("span",{class:"bb-demo-last"},i(n.bbStatus?.last))),
                n.bbRight==="esc cancel"?e("span",{class:"bb-demo-keys"},i(n.bbRight)):
                  e("span",{class:"bb-demo-keys"},e("button",{type:"button",class:"bb-demo-menu-toggle",onclick:n.bbMenuToggle,
                    "aria-expanded":f(n.bbMenuOpen)},"/ commands"),e("span",{class:"bb-demo-quit"}," · ctrl+c quit"))),`
              `,n.bbMenuOpen?e("div",{class:"bb-demo-menu","aria-label":"busboy commands"},
                n.bbChoices.length?n.bbChoices.map(choice=>e("button",{type:"button",class:"bb-mi",
                  "aria-current":f(choice.selected),onclick:choice.pick},
                  e("span",{},choice.name),e("span",{},choice.desc))):"No matching commands."):null,`
            `),`
          `]:null,`
                  `,e("div",{"aria-hidden":"true",onpointerdown:n.win?.term?.resize,onpointermove:n.dragMove,onpointerup:n.dragEnd,style:"position: absolute; right: 0; bottom: 0; z-index: 4; width: 18px; height: 18px; display: "+i(n.resizeDisplay)+"; align-items: flex-end; justify-content: flex-end; padding: 3px; box-sizing: border-box; cursor: nwse-resize; touch-action: none"},e("svg",{width:"9",height:"9",viewBox:"0 0 9 9",fill:"none",stroke:"#6B6B6B","stroke-width":"1.2","stroke-linecap":"round"},e("path",{d:"M8 1 1 8M8 4.5 4.5 8"}))),`
        `),`
        `]:null,`

        `,n.anyClosed?[`
          `,e("div",{style:"position: "+i(n.dockPos)+"; left: "+i(n.dockLeft)+"; bottom: "+i(n.dockBottom)+"; transform: "+i(n.dockShift)+"; z-index: 20; display: flex; gap: 6px; padding: 6px; background: rgba(28,28,28,0.82); border-radius: 12px; box-shadow: 0 10px 30px -10px rgba(0,0,0,0.4); align-self: center"},`
            `,A(n.closedWins).map(o=>[`
              `,e("button",{type:"button",class:"bb-wb",onclick:o?.reopen,style:"height: 30px; padding: 0 12px; font-size: 13px; color: #EDEDED; background: transparent; border: 0; border-radius: 8px"},"Open "+i(o?.label)),`
            `]),`
          `),`
        `]:null,`
      `),`

      `,`
      `,e("div",{style:"display: flex; flex-wrap: wrap; align-items: center; gap: 16px 32px; margin-top: 20px"},`
        `,e("p",{"aria-live":"polite",style:"flex: 1 1 420px; min-width: 0; margin: 0; min-height: 50px; display: flex; align-items: center; font-size: 17px; line-height: 1.45"},e("span",{},e("span",{style:"color: var(--fg)"},i(n.story?.title))," ",e("span",{style:"color: var(--muted)"},i(n.story?.caption)))),`
        `,e("div",{role:"group","aria-label":"Walkthrough controls",onkeydown:n.ctlKey,style:"flex: none; display: flex; align-items: center; gap: 8px"},`
          `,e("ol",{"aria-label":"Walkthrough steps",style:"flex: none; list-style: none; margin: 0; padding: 0 10px; height: 40px; display: flex; align-items: center; gap: 2px; border-radius: 999px; background: var(--pill)"},`
            `,A(n.steps).map(o=>[`
              `,e("li",{style:"flex: none; display: flex"},e("button",{type:"button",onclick:o?.go,"aria-label":f(o?.aria),"aria-current":f(o?.cur),title:f(o?.title),style:"flex: none; height: 24px; padding: 0 3px; border: 0; background: transparent; display: flex; align-items: center"},e("span",{style:"position: relative; display: block; flex: none; box-sizing: border-box; width: "+i(o?.dotW)+"px; min-width: "+i(o?.dotW)+"px; height: 8px; min-height: 8px; border-radius: 4px; overflow: hidden; background: var(--dot); transition: width 0.35s ease"},e("span",{style:"position: absolute; left: 0; top: 0; bottom: 0; width: "+i(o?.pct)+"%; background: var(--fg); transition: "+i(o?.trans)})))),`
            `]),`
          `),`
          `,e("button",{type:"button",class:"bb-c",onclick:n.prevStep,disabled:!!n.atStart,"aria-label":"Previous step",style:"flex: none; width: 40px; height: 40px; padding: 0; border: 0; border-radius: 50%; background: var(--pill); color: var(--fg); display: grid; place-items: center; opacity: "+i(n.prevOp)},e("svg",{width:"14",height:"14",viewBox:"0 0 14 14",fill:"none",stroke:"currentColor","stroke-width":"1.8","stroke-linecap":"round","stroke-linejoin":"round","aria-hidden":"true"},e("path",{d:"M8.5 3 4.5 7l4 4"}))),`
          `,e("button",{type:"button",class:"bb-c",onclick:n.togglePlay,"aria-label":f(n.playLabel),style:"flex: none; width: 40px; height: 40px; padding: 0; border: 0; border-radius: 50%; background: var(--pill); color: var(--fg); display: grid; place-items: center"},`
            `,n.icoPause?[e("svg",{width:"14",height:"14",viewBox:"0 0 14 14","aria-hidden":"true"},e("rect",{x:"3",y:"2",width:"2.6",height:"10",rx:"1",fill:"currentColor"}),e("rect",{x:"8.4",y:"2",width:"2.6",height:"10",rx:"1",fill:"currentColor"}))]:null,`
            `,n.icoPlay?[e("svg",{width:"14",height:"14",viewBox:"0 0 14 14","aria-hidden":"true"},e("path",{d:"M4 2.6v8.8c0 .6.7 1 1.2.6l6.6-4.4c.5-.3.5-1 0-1.3L5.2 2C4.7 1.7 4 2 4 2.6Z",fill:"currentColor"}))]:null,`
            `,n.icoReplay?[e("svg",{width:"14",height:"14",viewBox:"0 0 14 14",fill:"none",stroke:"currentColor","stroke-width":"1.7","stroke-linecap":"round","stroke-linejoin":"round","aria-hidden":"true"},e("path",{d:"M2.5 7a4.5 4.5 0 1 0 1.4-3.3"}),e("path",{d:"M3.6 1.6v2.6h2.6"}))]:null,`
          `),`
          `,e("button",{type:"button",class:"bb-c",onclick:n.nextStep,disabled:!!n.atEnd,"aria-label":"Next step",style:"flex: none; width: 40px; height: 40px; padding: 0; border: 0; border-radius: 50%; background: var(--pill); color: var(--fg); display: grid; place-items: center; opacity: "+i(n.nextOp)},e("svg",{width:"14",height:"14",viewBox:"0 0 14 14",fill:"none",stroke:"currentColor","stroke-width":"1.8","stroke-linecap":"round","stroke-linejoin":"round","aria-hidden":"true"},e("path",{d:"M5.5 3l4 4-4 4"}))),`
        `),`
      `),`
    `),`

    `,`
    `,e("section",{style:"max-width: 1200px; margin: 0 auto; padding: "+i(n.secPad)+"px "+i(n.gut)+"px 0"},`
      `,e("h2",{style:"margin: 0 0 24px; font-size: "+i(n.h2Size)+"px; line-height: 1.25; font-weight: 400; letter-spacing: -0.015em"},"Up close"),`
      `,e("div",{style:"display: flex; flex-wrap: wrap; gap: 16px"},`
        `,`
        `,e("article",{style:"flex: 1 1 420px; min-width: 0; display: flex; flex-direction: column; padding: 20px 20px 0; background: var(--card); border: 1px solid var(--line); border-radius: 6px"},`
          `,e("h3",{style:"margin: 0; font-size: 17px; font-weight: 500; line-height: 1.4"},"Explains every item, and keeps a way back"),`
          `,e("p",{style:"margin: 2px 0 0; font-size: 17px; line-height: 1.4; color: var(--muted)"},"Untick what you want to keep. What you clean waits in holding until you\u2019re sure."),`
          `,e("div",{class:"bb-grain bb-earth",style:"position: relative; margin: 20px -20px 0; height: 360px; padding: 24px 24px 0; box-sizing: border-box; display: flex; align-items: flex-end; overflow: hidden; border-radius: 0 0 6px 6px"},`
            `,e("section",{class:"bb-win","aria-label":"bb review window",style:"position: relative; z-index: 1; width: 100%; height: 100%; display: flex; flex-direction: column; background: #1C1C1C; color: #EDEDED; border-radius: 10px 10px 0 0; overflow: hidden; box-shadow: 0 0 0 1px rgba(0,0,0,0.4), 0 20px 50px -16px rgba(40,30,60,0.4)"},`
              `,e("div",{style:"position: relative; flex: none; height: 34px; display: flex; align-items: center; gap: 7px; padding: 0 6px 0 12px; background: #262626; border-bottom: 1px solid #333333"},`
                `,e("span",{"aria-hidden":"true",style:"width: 11px; height: 11px; border-radius: 50%; background: #FF5F57"}),e("span",{"aria-hidden":"true",style:"width: 11px; height: 11px; border-radius: 50%; background: #FEBC2E"}),e("span",{"aria-hidden":"true",style:"width: 11px; height: 11px; border-radius: 50%; background: #28C840"}),`
                `,e("div",{role:"tablist","aria-label":"Review or holding",style:"margin-left: auto; display: flex; padding: 2px; background: #1C1C1C; border-radius: 6px"},`
                  `,A(n.revTabs).map(o=>[`
                    `,e("button",{type:"button",role:"tab","aria-selected":f(o?.sel),onclick:o?.pick,style:"height: 22px; padding: 0 10px; font-size: 12px; border: 0; border-radius: 4px; background: "+i(o?.bg)+"; color: "+i(o?.fg)},i(o?.label)),`
                  `]),`
                `),`
              `),`

              `,n.showReview?[`
                `,n.revEmpty?[`
                  `,e("div",{style:"flex: 1; display: grid; place-items: center; padding: 20px; text-align: center; font-size: 13px; color: #9A9A9A"},"Nothing left to review. Everything else is protected or in holding."),`
                `]:null,`
                `,n.revAny?[`
                  `,e("ul",{style:"flex: 1; min-height: 0; overflow-y: auto; list-style: none; margin: 0; padding: 4px 0"},`
                    `,A(n.revList).map(o=>[`
                      `,e("li",{},`
                        `,e("button",{type:"button",role:"checkbox",class:"bb-row","aria-checked":f(o?.checked),onclick:o?.toggle,style:"width: 100%; display: flex; align-items: flex-start; gap: 10px; padding: 7px 14px; background: transparent; border: 0; text-align: left"},`
                          `,e("span",{"aria-hidden":"true",style:"flex: none; width: 14px; height: 14px; margin-top: 2px; border-radius: 4px; display: grid; place-items: center; border: 1px solid "+i(o?.boxBorder)+"; background: "+i(o?.boxBg)+"; color: #1C1C1C"},o?.on?[e("svg",{width:"10",height:"10",viewBox:"0 0 16 16",fill:"none",stroke:"currentColor","stroke-width":"2.5","stroke-linecap":"round","stroke-linejoin":"round"},e("path",{d:"M3 8.5l3.25 3.25L13 4.5"}))]:null),`
                          `,e("span",{style:"flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 1px"},`
                            `,e("span",{style:"display: flex; justify-content: space-between; gap: 8px"},e("span",{style:"font-family: 'Commit Mono', ui-monospace, monospace; font-size: 12px; color: "+i(o?.fg)+"; overflow: hidden; text-overflow: ellipsis; white-space: nowrap"},i(o?.path)),e("span",{style:"font-size: 12px; color: #9A9A9A; font-variant-numeric: tabular-nums; flex: none"},i(o?.size))),`
                            `,e("span",{style:"font-size: 12px; color: #9A9A9A"},i(o?.short)),`
                          `),`
                        `),`
                      `),`
                    `]),`
                  `),`
                  `,e("div",{style:"flex: none; display: flex; align-items: center; gap: 10px; padding: 10px 12px 10px 14px; border-top: 1px solid #2E2E2E"},`
                    `,e("span",{style:"font-size: 12px; color: #9A9A9A"},i(n.revSummary)),`
                    `,e("button",{type:"button",onclick:n.revMove,disabled:!!n.revNone,style:"margin-left: auto; height: 28px; padding: 0 12px; font-size: 12px; font-weight: 500; color: #1C1C1C; background: #EDEDED; border: 0; border-radius: 6px; opacity: "+i(n.revOpacity)},"Move to holding"),`
                  `),`
                `]:null,`
              `]:null,`

              `,n.showHolding?[`
                `,n.holdEmpty?[`
                  `,e("div",{style:"flex: 1; display: grid; place-items: center; padding: 20px; text-align: center; font-size: 13px; color: #9A9A9A"},"Holding is empty. Anything you clean lands here first."),`
                `]:null,`
                `,n.holdAny?[`
                  `,e("ul",{style:"flex: 1; min-height: 0; overflow-y: auto; list-style: none; margin: 0; padding: 4px 0"},`
                    `,A(n.heldList).map(o=>[`
                      `,e("li",{class:"bb-row",style:"display: flex; align-items: center; gap: 10px; padding: 7px 10px 7px 14px"},`
                        `,e("span",{style:"flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: 'Commit Mono', ui-monospace, monospace; font-size: 12px"},i(o?.path)),`
                        `,e("span",{style:"font-size: 12px; color: #9A9A9A; font-variant-numeric: tabular-nums"},i(o?.size)),`
                        `,e("button",{type:"button",class:"bb-wb",onclick:o?.restore,"aria-label":f(o?.aria),style:"height: 24px; padding: 0 8px; font-size: 12px; color: #EDEDED; background: transparent; border: 1px solid #3A3A3A; border-radius: 6px"},"Restore"),`
                      `),`
                    `]),`
                  `),`
                  `,e("div",{style:"flex: none; display: flex; align-items: center; gap: 10px; padding: 10px 12px 10px 14px; border-top: 1px solid #2E2E2E"},`
                    `,e("span",{style:"font-size: 12px; color: #9A9A9A"},i(n.tot?.held)+" in ~/.busboy/holding"),`
                    `,e("button",{type:"button",class:"bb-wb",onclick:n.restoreAll,style:"margin-left: auto; height: 28px; padding: 0 10px; font-size: 12px; color: #EDEDED; background: transparent; border: 1px solid #3A3A3A; border-radius: 6px"},"Restore all"),`
                  `),`
                `]:null,`
              `]:null,`
              `,e("div",{class:"bb-card-commands",role:"status"},
                A(n.cardCommands).map(command=>e("div",{},"$ "+command))),`
            `),`
          `),`
        `),`

`,`
        `,e("article",{style:"flex: 1 1 420px; min-width: 0; display: flex; flex-direction: column; padding: 20px 20px 0; background: var(--card); border: 1px solid var(--line); border-radius: 6px"},`
          `,e("h3",{style:"margin: 0; font-size: 17px; font-weight: 500; line-height: 1.4"},"Your agent can look, not delete"),`
          `,e("p",{style:"margin: 2px 0 0; font-size: 17px; line-height: 1.4; color: var(--muted)"},"bb mcp gives Claude Code, Codex or Cursor a read-only view of your disk. Ask it something."),`
          `,e("div",{class:"bb-grain bb-flowers",style:"position: relative; margin: 20px -20px 0; height: 360px; padding: 24px 24px 0; box-sizing: border-box; display: flex; align-items: flex-end; overflow: hidden; border-radius: 0 0 6px 6px"},`
            `,e("section",{class:"bb-win","aria-label":"Agent chat window",style:"position: relative; z-index: 1; width: 100%; height: 100%; display: flex; flex-direction: column; background: #1C1C1C; color: #EDEDED; border-radius: 10px 10px 0 0; overflow: hidden; box-shadow: 0 0 0 1px rgba(0,0,0,0.4), 0 20px 50px -16px rgba(40,30,60,0.4)"},`
              `,e("div",{"aria-hidden":"true",style:"position: relative; flex: none; height: 30px; display: flex; align-items: center; gap: 7px; padding: 0 12px; background: #262626; border-bottom: 1px solid #333333"},e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #FF5F57"}),e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #FEBC2E"}),e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #28C840"}),e("span",{style:"position: absolute; left: 50%; transform: translateX(-50%); font-size: 12px; color: #A3A3A3"},"Your agent, with bb mcp")),`
              `,e("div",{ref:n.setChat,role:"log","aria-live":"polite",style:"flex: 1; min-height: 0; overflow-y: auto; padding: 12px 14px; display: flex; flex-direction: column; gap: 10px"},`
                `,n.chatEmpty?[e("p",{style:"margin: auto 0; font-size: 13px; color: #9A9A9A; text-align: center"},"Ask the agent something below.")]:null,`
                `,A(n.chat).map(o=>[`
                  `,e("div",{style:"align-self: "+i(o?.align)+"; max-width: 88%; padding: "+i(o?.pad)+"; border-radius: 10px; background: "+i(o?.bg)+"; border: "+i(o?.border)+"; font-family: "+i(o?.font)+"; font-size: "+i(o?.size)+"px; line-height: 1.5; color: "+i(o?.color)+"; white-space: pre-wrap"},i(o?.text)),`
                `]),`
              `),`
              `,e("div",{style:"flex: none; display: flex; flex-wrap: wrap; gap: 6px; padding: 10px 12px; border-top: 1px solid #2E2E2E"},`
                `,A(n.asks).map(o=>[`
                  `,e("button",{type:"button",class:"bb-wb",onclick:o?.ask,style:"height: 28px; padding: 0 10px; font-size: 12px; color: #EDEDED; background: transparent; border: 1px solid #3A3A3A; border-radius: 999px"},i(o?.label)),`
                `]),`
              `),`
            `),`
          `),`
        `),`

        `,`
        `,e("article",{style:"flex: 1 1 100%; min-width: 0; display: flex; flex-direction: column; padding: 20px 20px 0; background: var(--card); border: 1px solid var(--line); border-radius: 6px"},`
          `,e("h3",{style:"margin: 0; font-size: 17px; font-weight: 500; line-height: 1.4"},"See where the space went"),`
          `,e("p",{style:"margin: 2px 0 0; font-size: 17px; line-height: 1.4; color: var(--muted)"},"bb map draws your disk as blocks sized by bytes. Pick one to read why it can or can\u2019t go."),`
          `,e("div",{class:"bb-grain bb-sky",style:"position: relative; margin: 20px -20px 0; padding: 28px 28px 0; box-sizing: border-box; display: flex; align-items: flex-end; overflow: hidden; border-radius: 0 0 6px 6px"},`
            `,e("section",{class:"bb-win","aria-label":"bb map window",style:"position: relative; z-index: 1; width: 100%; display: flex; flex-direction: column; background: #1C1C1C; color: #EDEDED; border-radius: 10px 10px 0 0; overflow: hidden; box-shadow: 0 0 0 1px rgba(0,0,0,0.4), 0 20px 50px -16px rgba(40,30,60,0.4)"},`
              `,e("div",{"aria-hidden":"true",style:"position: relative; flex: none; height: 30px; display: flex; align-items: center; gap: 7px; padding: 0 12px; background: #262626; border-bottom: 1px solid #333333"},e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #FF5F57"}),e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #FEBC2E"}),e("span",{style:"width: 11px; height: 11px; border-radius: 50%; background: #28C840"}),e("span",{style:"position: absolute; left: 50%; transform: translateX(-50%); font-size: 12px; color: #A3A3A3; white-space: nowrap"},"bb map, 64.0 GB")),`
              `,e("div",{style:"display: flex; flex-wrap: wrap"},`
                `,e("div",{ref:n.setMap,role:"group","aria-label":"Disk map, 15 blocks. Choose one to see details.",style:"position: relative; flex: 3 1 380px; min-width: 0; height: "+i(n.mapH)+"px; background: #1C1C1C"},`
                  `,A(n.leaves).map(o=>[`
                    `,e("button",{type:"button",class:"bb-leaf",onclick:o?.pick,"aria-label":f(o?.aria),"aria-pressed":f(o?.pressed),style:"position: absolute; left: "+i(o?.l)+"%; top: "+i(o?.t)+"%; width: "+i(o?.w)+"%; height: "+i(o?.h)+"%; padding: 0; border: 0; background: transparent; text-align: left"},`
                      `,e("span",{style:"position: absolute; inset: 1px; display: flex; flex-direction: column; align-items: flex-start; gap: 2px; padding: 6px; overflow: hidden; background: "+i(o?.bg)+"; color: "+i(o?.fg)+"; border: "+i(o?.border)+"; box-shadow: "+i(o?.ring)+"; font-size: 11px; line-height: 1.35; font-family: 'Commit Mono', ui-monospace, monospace; box-sizing: border-box; border-radius: 2px"},`
                        `,o?.showPath?[e("span",{style:"background: "+i(o?.chip)+"; padding: "+i(o?.chipPad)+"; overflow-wrap: break-word; max-width: 100%"},i(o?.label))]:null,`
                        `,o?.showSize?[e("span",{style:"background: "+i(o?.chip)+"; padding: "+i(o?.chipPad)+"; color: "+i(o?.sub)},i(o?.sizeLabel))]:null,`
                      `),`
                    `),`
                  `]),`
                `),`
                `,e("div",{"aria-live":"polite",style:"flex: 1 1 220px; min-width: 0; display: flex; flex-direction: column; gap: 10px; padding: 14px 16px; border-left: 1px solid #2E2E2E; box-sizing: border-box"},`
                  `,n.noSel?[`
                    `,e("p",{style:"margin: 0; font-size: 13px; color: #9A9A9A"},"Pick a block to see what it is and why busboy would or wouldn\u2019t clean it."),`
                  `]:null,`
                  `,n.hasSel?[`
                    `,e("div",{style:"display: flex; flex-direction: column; gap: 8px"},`
                      `,e("span",{style:"font-family: 'Commit Mono', ui-monospace, monospace; font-size: 13px; overflow-wrap: anywhere"},i(n.sel?.path)),`
                      `,e("span",{style:"display: flex; flex-wrap: wrap; align-items: center; gap: 8px"},e("span",{style:"font-size: 18px; font-weight: 500"},i(n.sel?.size)),e("span",{style:"font-size: 11px; padding: 1px 7px; border: 1px solid #5A5A5A; border-radius: 999px; color: #EDEDED"},i(n.sel?.status))),`
                      `,e("span",{style:"font-size: 13px; color: #B5B5B5"},i(n.sel?.reason)),`
                      `,n.sel?.canClean?[e("button",{type:"button",onclick:n.cleanSel,title:"bb rm "+i(n.sel?.path),style:"align-self: flex-start; height: 30px; padding: 0 12px; font-size: 12px; font-weight: 500; color: #1C1C1C; background: #EDEDED; border: 0; border-radius: 6px"},"Move to holding")]:null,`
                      `,n.sel?.canRestore?[e("button",{type:"button",class:"bb-wb",onclick:n.restoreSel,title:"bb restore "+i(n.sel?.path),style:"align-self: flex-start; height: 30px; padding: 0 12px; font-size: 12px; color: #EDEDED; background: transparent; border: 1px solid #5A5A5A; border-radius: 6px"},"Restore")]:null,`
                    `),`
                  `]:null,`
                  `,e("dl",{style:"margin: auto 0 0; font-size: 12px; display: flex; flex-direction: column; gap: 6px; padding-top: 10px; border-top: 1px solid #2E2E2E"},`
                    `,e("div",{style:"display: flex; align-items: center; gap: 8px"},e("span",{"aria-hidden":"true",style:"width: 10px; height: 10px; border-radius: 2px; background: #EDEDED"}),e("dt",{style:"flex: 1; color: #9A9A9A"},"Safe to clear"),e("dd",{style:"margin: 0"},i(n.tot?.clean))),`
                    `,e("div",{style:"display: flex; align-items: center; gap: 8px"},e("span",{"aria-hidden":"true",style:"width: 10px; height: 10px; border-radius: 2px; box-sizing: border-box; border: 1px solid #EDEDED; background: repeating-linear-gradient(-45deg, #EDEDED 0 1px, #1C1C1C 1px 3px)"}),e("dt",{style:"flex: 1; color: #9A9A9A"},"Protected"),e("dd",{style:"margin: 0"},i(n.tot?.prot))),`
                    `,e("div",{style:"display: flex; align-items: center; gap: 8px"},e("span",{"aria-hidden":"true",style:"width: 10px; height: 10px; border-radius: 2px; box-sizing: border-box; border: 1px dashed #9A9A9A"}),e("dt",{style:"flex: 1; color: #9A9A9A"},"In holding"),e("dd",{style:"margin: 0"},i(n.tot?.held))),`
                    `,e("div",{style:"display: flex; align-items: center; gap: 8px"},e("span",{"aria-hidden":"true",style:"width: 10px; height: 10px; border-radius: 2px; background: #4A4A4A"}),e("dt",{style:"flex: 1; color: #9A9A9A"},"Not touched"),e("dd",{style:"margin: 0"},"16.0 GB")),`
                  `),`
                `),`
              `),`
            `),`
          `),`
        `),`

              `),`
    `),`

    `,`
    `,e("section",{id:"install","aria-labelledby":"party-h",style:"margin-top: "+i(n.secPad)+"px; overflow: hidden; scroll-margin-top: 60px"},`
      `,e("div",{class:f(n.partyCls),role:"img","aria-label":"busboy's broom sweeping up confetti under a spotlight, next to a fallen party hat and a balloon",style:"max-width: 1600px; margin: 0 auto; aspect-ratio: 1890 / 832; min-height: "+i(n.partyMinH)+"px"}),`
      `,e("div",{style:"position: relative; max-width: 1200px; margin: "+i(n.partyPull)+"px auto 0; padding: 0 "+i(n.gut)+"px "+i(n.secPad)+"px"},`
        `,e("div",{style:"display: flex; flex-direction: column; align-items: center; gap: 28px; text-align: center"},`
          `,e("div",{style:"max-width: 620px; display: flex; flex-direction: column; align-items: center; gap: 10px"},`
            `,e("h2",{id:"party-h",style:"margin: 0; font-size: "+i(n.h2Size)+"px; line-height: 1.25; font-weight: 400; letter-spacing: -0.015em; text-wrap: balance"},"The party will not clean itself, get your agents a busboy."),`
          `),`
          `,e("div",{style:"width: 100%; max-width: 520px; text-align: left; background: var(--card); border: 1px solid var(--line); border-radius: 8px; overflow: hidden"},`
            `,e("div",{role:"tablist","aria-label":"Install method",style:"display: flex; justify-content: center; padding: 0 8px; border-bottom: 1px solid var(--line)"},`
              `,A(n.installTabs).map(o=>[`
                `,e("button",{type:"button",role:"tab","aria-selected":f(o?.sel),onclick:o?.pick,style:"padding: 10px 10px 9px; font-size: 14px; background: transparent; border: 0; border-bottom: 2px solid "+i(o?.bar)+"; margin-bottom: -1px; color: "+i(o?.color)},i(o?.label)),`
              `]),`
            `),`
            `,e("div",{style:"display: flex; align-items: center; gap: 8px; padding: 8px 8px 8px 14px"},`
              `,e("code",{style:"flex: 1; min-width: 0; overflow-x: auto; white-space: nowrap; font-size: "+i(n.installSize)+"px; line-height: 32px"},e("span",{style:"color: var(--muted); user-select: none"},"$ "),i(n.installCmd)),`
              `,e("button",{type:"button",class:"bb-h",onclick:n.copyTab,"aria-label":"Copy install command",style:"flex: none; height: 32px; min-width: 68px; padding: 0 12px; font-size: 14px; border-radius: 999px; border: 1px solid var(--line); background: transparent"},i(n.tabCopyLabel)),`
            `),`
          `),`
        `),`
      `),`
    `),`
  `),`

  `,e("footer",{style:"border-top: 1px solid var(--line)"},`
    `,e("div",{style:"max-width: 1200px; margin: 0 auto; padding: 40px "+i(n.gut)+"px; display: flex; flex-wrap: wrap; gap: 32px; justify-content: space-between"},`
      `,e("div",{style:"flex: 1 1 240px; display: flex; flex-direction: column; gap: 10px"},`
        `,e("a",{href:"./","aria-label":"busboy home",style:"align-self: flex-start; display: inline-flex; align-items: center; gap: 10px; text-decoration: none; font-weight: 600; font-size: 19px; letter-spacing: -0.015em"},`
          `,e("svg",{width:"26",height:"26",viewBox:"0 0 1024 1024","aria-hidden":"true",style:"flex: none"},e("rect",{width:"1024",height:"1024",rx:"230",fill:f(n.logoBg)}),e("g",{transform:"translate(142.1 82.6) scale(0.8631)"},e("g",{fill:f(n.logoFg)},e("g",{transform:"rotate(24 512 600)"},e("rect",{x:"462",y:"170",width:"100",height:"400",rx:"50"}),e("rect",{x:"326",y:"520",width:"372",height:"104",rx:"52"}),e("path",{d:"M330 648H694A64 64 0 0 1 758 712V780A64 64 0 0 1 694 844H665H665V775A23 23 0 0 0 619 775V844H536V775A23 23 0 0 0 490 775V844H407V775A23 23 0 0 0 361 775V844H330A64 64 0 0 1 266 780V712A64 64 0 0 1 330 648Z"})),e("path",{d:"M250 190Q276.4 273.6 360 300Q276.4 326.4 250 410Q223.6 326.4 140 300Q223.6 273.6 250 190Z"}),e("path",{d:"M400 92Q413.92 136.08 458 150Q413.92 163.92 400 208Q386.08 163.92 342 150Q386.08 136.08 400 92Z"})))),`
          busboy
        `),`
        `,e("p",{style:"margin: 0; font-size: 14px; color: var(--muted)"},"A command-line tool for macOS that cleans up after AI coding agents."),`
      `),`
      `,e("nav",{"aria-label":"Product",style:"flex: 0 1 160px; display: flex; flex-direction: column; gap: 8px; font-size: 14px"},`
        `,e("span",{style:"font-weight: 500"},"Product"),`
        `,e("a",{class:"bb-l",href:"docs/",style:"color: var(--muted); text-decoration: none"},"Docs"),`
        `,e("a",{class:"bb-l",href:"changelog/",style:"color: var(--muted); text-decoration: none"},"Changelog"),`
        `,e("a",{class:"bb-l",href:"https://github.com/burgoa-labs/busboy",style:"color: var(--muted); text-decoration: none"},"GitHub"),`
      `),`
      `,e("nav",{"aria-label":"Docs",style:"flex: 0 1 180px; display: flex; flex-direction: column; gap: 8px; font-size: 14px"},`
        `,e("span",{style:"font-weight: 500"},"Docs"),`
        `,e("a",{class:"bb-l",href:"docs/#quickstart",style:"color: var(--muted); text-decoration: none"},"Quickstart"),`
        `,e("a",{class:"bb-l",href:"docs/#commands",style:"color: var(--muted); text-decoration: none"},"Commands"),`
        `,e("a",{class:"bb-l",href:"docs/#agents",style:"color: var(--muted); text-decoration: none"},"Using with agents"),`
        `,e("a",{class:"bb-l",href:"docs/#safety",style:"color: var(--muted); text-decoration: none"},"Safety and undo"),`
      `),`
    `),`
  `),`
`);var Ce={theme:"system"};var re=document.getElementById("app"),Ee=document.documentElement;function Xe(n){let o=n.state;"w"in o&&(o.w=re.clientWidth||window.innerWidth);try{let t=localStorage.getItem("bb-theme");(t==="light"||t==="dark")&&(o.saved=t)}catch{}try{o.sysDark=matchMedia("(prefers-color-scheme: dark)").matches}catch{}}function Je(){let n=re.firstElementChild;n&&(Ee.style.background=getComputedStyle(n).backgroundColor),Ee.classList.remove("bb-pre","bb-pre-dark")}fe(e(me,{C:X,T:Ae,props:Ce,prime:Xe,onRender:Je}),re);
