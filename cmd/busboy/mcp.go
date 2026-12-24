package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/assets/brand"
	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/chosen"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/render"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/session"
	"github.com/burgoa-labs/busboy/internal/stats"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// ViewURI is the MCP Apps UI resource (SEP-1865, stable 2026-01-26).
const (
	ViewURI  = "ui://busboy/view.html"
	ViewMIME = "text/html;profile=mcp-app"
)

//go:embed mcpview.html
var mcpView string

// mcpViewPage is the view with the shared busboy.sh stylesheet inlined.
var mcpViewPage = strings.Replace(mcpView, "__BUSBOY_THEME__", brand.Theme, 1)

// mcpDeps fetches data; tests swap in fakes.
type mcpDeps struct {
	scan    func(ctx context.Context) (*scan.Report, error)
	storage func(ctx context.Context, quick bool) (*storage.Report, *diskmap.Map, error)
	level   func(ctx context.Context, path string, depth int) (*diskmap.Map, error)
	// reportScan is report_issue's scan: the user's config, like busboy report
	// --scan. It never falls back to scan (which runs git): nil is an error.
	reportScan func(ctx context.Context) (*scan.Report, error)
}

func realDeps() mcpDeps {
	quiet := func() *spinner { return startSpinner(io.Discard, "") }
	return mcpDeps{
		reportScan: func(ctx context.Context) (*scan.Report, error) { return reportScanCtx(ctx, io.Discard) },
		// Every tool loads the user's config, like the CLI, and runs
		// under the request's context, so a client that cancels stops it
		scan: func(ctx context.Context) (*scan.Report, error) {
			cfg, err := config.Load("")
			if err != nil {
				return nil, err
			}
			return doScanCtx(ctx, cfg, nil, false, "en", 90*time.Second, nil)
		},
		storage: func(ctx context.Context, quick bool) (*storage.Report, *diskmap.Map, error) {
			cfg, err := config.Load("")
			if err != nil {
				return nil, nil, err
			}
			if quick {
				st := buildStorage(nil, "", quiet()) // marks a partial measurement
				return st, nil, nil
			}
			home, _ := os.UserHomeDir()
			c, err := collectCtx(ctx, core.Canonical(home), cfg, true, nil, "en", 6, 90*time.Second, quiet())
			if err != nil {
				return nil, nil, err
			}
			// Marked partial exactly as busboy storage marks it.
			problem := ""
			if markMapProblem(c.m) != 0 {
				problem = c.m.Error
			}
			if problem == "" && c.st.Incomplete {
				problem = c.st.Error
			}
			c.st.OK, c.st.Incomplete, c.st.Error = problem == "", problem != "", problem
			return c.st, c.m, nil
		},
		level: func(ctx context.Context, path string, depth int) (*diskmap.Map, error) {
			cfg, err := config.Load("")
			if err != nil {
				return nil, err
			}
			var rep *scan.Report
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer recordGoroutinePanic()
				defer wg.Done()
				var err error
				if rep, err = doScanCtx(ctx, cfg, nil, false, "en", 60*time.Second, nil); err != nil {
					rep = nil
				}
			}()
			opt := diskmap.DefaultOptions()
			opt.Config, opt.Depth, opt.Budget = cfg, max(2, depth+1), 60*time.Second
			m, err := diskmap.Build(ctx, path, opt)
			wg.Wait()
			if err != nil {
				return nil, err
			}
			if rep != nil {
				diskmap.Overlay(m, rep.Items)
				m.ScanIncomplete = rep.Incomplete
			} else {
				m.ScanIncomplete = true // the safety scan failed: no verdict can be trusted
			}
			return m, nil
		},
	}
}

// toolArgs decodes a tool's arguments strictly: an unknown field or
// a wrong type is an error, never a silent default.
func toolArgs(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	// an explicit null is a wrong type, not an absent argument
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		names := make([]string, 0, len(fields))
		for k := range fields {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			if string(bytes.TrimSpace(fields[k])) == "null" {
				return fmt.Errorf("bad arguments: %q is null; leave it out to use the default", k)
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("bad arguments: %v", err)
	}
	return nil
}

// cleanPlanCommand is the busboy clean line that moves exactly what a
// clean_plan call showed: the same paths and --include-review.
func cleanPlanCommand(paths []string, includeReview bool) string {
	return scopedCleanCommand("busboy", paths, includeReview, "", "")
}

// scopedCleanCommand is the clean command that reproduces one plan: the
// same named paths (quoted for the shell), --include-review, --roots and
// --config when they were given, then --yes. A plan for named paths never
// suggests the unscoped clean --yes, which could move more than was shown.
//
// Every path in it is absolute (or ~/ for one inside $HOME), so the command
// means the same thing in whatever folder it is run: paths are the resolved
// paths the plan used, and --roots and --config go through the same path
// checker. A ./cache shown for one project never moves another project's
// cache when the command is pasted elsewhere.
func scopedCleanCommand(prog string, paths []string, includeReview bool, roots, cfg string) string {
	cmd := prog + " clean"
	for _, p := range paths {
		cmd += " " + shellQuote(suggestPath(p))
	}
	if includeReview {
		cmd += " --include-review"
	}
	if roots != "" {
		var rs []string
		for _, r := range splitRoots(roots) {
			if u, err := core.ResolveUserPath(r, core.PathMode{MissingParents: true}); err == nil {
				r = u.Path
			}
			rs = append(rs, suggestPath(r))
		}
		cmd += " --roots " + shellQuote(strings.Join(rs, ","))
	}
	if cfg != "" {
		if rp, err := config.ResolvePath(cfg); err == nil {
			cfg = rp
		}
		cmd += " --config " + shellQuote(suggestPath(cfg))
	}
	return cmd + " --yes"
}

// suggestPath is p for a suggested command: ~/REST when p is inside $HOME
// as $HOME is written (busboy expands ~ itself, even quoted), otherwise p
// made absolute as written. It never cleans p.
func suggestPath(p string) string {
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~") {
		if wd, err := os.Getwd(); err == nil {
			p = strings.TrimRight(wd, "/") + "/" + p
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		home = strings.TrimRight(home, "/")
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

// noArgs is the argument check of a tool that takes none.
func noArgs(req *mcp.CallToolRequest) *mcp.CallToolResult {
	if err := toolArgs(req.Params.Arguments, &struct{}{}); err != nil {
		return toolErr(err)
	}
	return nil
}

const readOnlyNote = "Read-only: this server never moves or deletes anything. Cleaning (busboy clean --yes) and busboy empty are not available over MCP in this version; run them yourself in a terminal."

func newMCPServer(d mcpDeps) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "busboy", Title: "busboy", Version: version},
		&mcp.ServerOptions{Instructions: "busboy finds disk space a developer Mac can safely reclaim (stale git worktrees, caches, build output) and explains every verdict. " + readOnlyNote})
	uiMeta := mcp.Meta{"ui": map[string]any{"resourceUri": ViewURI}}
	f := false
	ann := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &f, OpenWorldHint: &f}
	}
	schema := func(props string) json.RawMessage {
		return json.RawMessage(`{"type":"object","properties":{` + props + `},"additionalProperties":false}`)
	}
	s.AddTool(&mcp.Tool{Name: "scan", Meta: uiMeta, Annotations: ann("Scan for safe-to-clear space"),
		Description: "Find what's safe to clear on this Mac: stale agent git worktrees, caches, build output, old downloads. Each item has a verdict (removable, review, report_only, keep) with reasons. Returns a text chart, a PNG chart and the full JSON report. " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		rep, err := d.scan(ctx)
		if err != nil {
			return toolErr(err), nil
		}
		text := strings.Join(chart.Scan(rep.Items, 8, chart.Chat(90)), "\n")
		var rows []render.Bar
		for _, v := range []struct {
			v core.Verdict
			t string
			c layout.RGB
		}{{core.Removable, "Safe to clear", chart.Green}, {"held_back", "Held back (protected)", chart.Blue}, {core.Review, "Review", chart.Amber}, {core.ReportOnly, "Just so you know", chart.Gray}, {core.Keep, "Keep", chart.Blue}} {
			b, n := rep.Totals.BytesByVerdict[string(v.v)], rep.Totals.ByVerdict[string(v.v)]
			switch v.v {
			case core.Removable:
				b, n = rep.Totals.SafeToClearBytes, rep.Totals.SafeToClear
			case "held_back":
				b, n = rep.Totals.HeldBackBytes, rep.Totals.HeldBack
			}
			if n > 0 {
				rows = append(rows, render.Bar{Label: v.t, Sub: fmt.Sprintf("%d items", n), Bytes: b, Color: v.c})
			}
		}
		img := render.Bars("busboy scan", fmt.Sprintf("%d items · %s found", rep.Totals.Items, render.Size(rep.Totals.Bytes)), rows, "busboy · read-only")
		// ok and incomplete at the top, as every tool that scans gives
		// them, so an agent tells a partial scan from a complete one.
		sc := map[string]any{"view": "scan", "report": rep, "ok": !rep.Incomplete, "incomplete": rep.Incomplete}
		if rep.Incomplete {
			sc["error"] = rep.Error
		}
		res := result(text, img, sc)
		if rep.Incomplete {
			return partial(res, rep.Error), nil
		}
		return res, nil
	})
	s.AddTool(&mcp.Tool{Name: "storage", Meta: uiMeta, Annotations: ann("Disk storage overview"),
		Description: "Show every mounted disk (used, free, purgeable) and what uses the startup disk (Applications, Documents, Developer, System Data…), plus busboy's own categories with how much is safe to clear. Other volumes only get their capacity read. quick=true skips the home treemap and the safety scan (faster, no safe-to-clear figures) but may still measure the category folders. by_type=true adds the By type chart with the biggest items. What it reads: disk capacities from macOS and the sizes of the folders it measures (Applications, your home folders, Developer folders and busboy's categories); never file contents. " + readOnlyNote,
		InputSchema: schema(`"quick":{"type":"boolean","description":"skip the walk and safety scan (seconds instead of about a minute)"},"by_type":{"type":"boolean","description":"also chart busboy's types with their biggest items"}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				Quick  bool `json:"quick"`
				ByType bool `json:"by_type"`
			}
			if err := toolArgs(req.Params.Arguments, &a); err != nil {
				return toolErr(err), nil
			}
			st, m, err := d.storage(ctx, a.Quick && !a.ByType)
			if err != nil {
				return toolErr(err), nil
			}
			lines := append([]string{"💾 Storage", ""}, chart.Storage(st, chart.Chat(90))...)
			out := map[string]any{"view": "storage", "storage": st, "ok": !st.Incomplete, "incomplete": st.Incomplete}
			if st.Incomplete {
				out["error"] = st.Error
			}
			if a.ByType && m != nil {
				lines = append(append(lines, ""), chart.ByType(m.ByType, m.Root, 3, chart.Chat(90))...)
				out["by_type"] = m.ByType
			}
			res := result(strings.Join(lines, "\n"), render.Storage(st), out)
			if st.Incomplete {
				return partial(res, st.Error), nil
			}
			return res, nil
		})
	s.AddTool(&mcp.Tool{Name: "map", Meta: uiMeta, Annotations: ann("Folder map (one level)"),
		Description: "Show where the space inside one folder goes as a treemap: a PNG treemap image (show it to the user), a text chart, and the biggest children with paths, sizes and safe-to-clear marks. To drill in, call again with a child folder's path (listed under 'Drill in'); depth 2 or 3 also lists what is inside the biggest children. " + readOnlyNote,
		InputSchema: schema(`"path":{"type":"string","description":"folder to map; ~ is your home (default ~). Use a path from a previous call to drill in"},"depth":{"type":"integer","minimum":1,"maximum":3,"description":"levels to describe: 1 = this folder's children (default), 2-3 also list the biggest grandchildren"},"max_tiles":{"type":"integer","minimum":3,"maximum":40,"description":"how many children to show before folding the rest into Other (default 12)"}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var raw struct {
				Path     *string `json:"path"`
				Depth    *int    `json:"depth"`
				MaxTiles *int    `json:"max_tiles"`
			}
			if err := toolArgs(req.Params.Arguments, &raw); err != nil {
				return toolErr(err), nil
			}
			// Out-of-range values and a blank path are errors;
			// only a field that is absent takes its default.
			a := struct {
				Path            string
				Depth, MaxTiles int
			}{"~", 1, 12}
			if raw.Path != nil {
				if strings.TrimSpace(*raw.Path) == "" {
					return toolErr(errors.New("path is blank; leave it out for your home folder")), nil
				}
				a.Path = *raw.Path
			}
			if raw.Depth != nil {
				if *raw.Depth < 1 || *raw.Depth > 3 {
					return toolErr(fmt.Errorf("depth %d is out of range (1 to 3)", *raw.Depth)), nil
				}
				a.Depth = *raw.Depth
			}
			if raw.MaxTiles != nil {
				if *raw.MaxTiles < 3 || *raw.MaxTiles > 40 {
					return toolErr(fmt.Errorf("max_tiles %d is out of range (3 to 40)", *raw.MaxTiles)), nil
				}
				a.MaxTiles = *raw.MaxTiles
			}
			// Never cleaned lexically: one that can't be followed
			// keeps its "..", so the folder check below refuses it.
			p := core.Canonical(a.Path)
			// Same rule as busboy map: another volume is walked only when the user allowed it.
			if _, err := mapVolumeCheck(p); err != nil {
				return toolErr(err), nil
			}
			if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
				return toolErr(fmt.Errorf("%s is not a folder", a.Path)), nil
			}
			m, err := d.level(ctx, p, a.Depth)
			if err != nil {
				return toolErr(err), nil
			}
			// A walk that could not read everything is marked, by
			// the same rule busboy map uses.
			incomplete := markMapProblem(m) != 0
			node := m.Tree
			tiles := diskmap.LevelTiles(node.Children, a.MaxTiles, node.Kind == "fold")
			js := []map[string]any{}
			for _, t := range tiles {
				tile := map[string]any{"name": t.Name, "path": t.Path, "size": t.Size, "kind": t.Kind, "verdict": t.Verdict}
				if t.HeldBack != "" {
					tile["held_back"] = t.HeldBack
				}
				js = append(js, tile)
			}
			lines := chart.Level(node, a.MaxTiles, chart.Chat(90))
			lines = append(lines, levelDetail(node, tiles, a.Depth)...)
			res := map[string]any{"view": "map", "path": node.Path, "size": node.Size, "depth": a.Depth, "tiles": js, "incomplete": incomplete, "ok": !incomplete}
			if incomplete {
				res["error"] = m.Error
			}
			out := result(strings.Join(lines, "\n"), render.Level(node, a.MaxTiles), res)
			if incomplete {
				return partial(out, m.Error), nil
			}
			return out, nil
		})
	s.AddTool(&mcp.Tool{Name: "clean_plan", Meta: uiMeta, Annotations: ann("Cleanup plan (dry run)"),
		Description: "Dry run of busboy clean: what it would move to the holding folder, its size and why. Only removable items by default; include_review adds review items; paths limits it to named items. Nothing is moved: this tool only plans. To act, the user runs busboy clean --yes in a terminal (undo with busboy restore; busboy empty frees the space). " + readOnlyNote,
		InputSchema: schema(`"include_review":{"type":"boolean"},"paths":{"type":"array","items":{"type":"string"}}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				IncludeReview bool     `json:"include_review"`
				Paths         []string `json:"paths"`
			}
			if err := toolArgs(req.Params.Arguments, &a); err != nil {
				return toolErr(err), nil
			}
			var resolved []string
			for _, p := range a.Paths {
				if strings.TrimSpace(p) == "" {
					return toolErr(errors.New("a path in paths is blank")), nil
				}
				// The one path checker every command uses: a path
				// that can't be followed, or "/" or "/." on something that
				// is not a folder, is refused, never cleaned lexically.
				c, err := core.CanonicalStrict(p)
				if err != nil {
					return toolErr(errors.New(resolveWhy(p, err))), nil
				}
				// The same reserved-folder preflight as clean PATH: a place busboy
				// never moves is refused before any plan is shown.
				if why := chosen.TopLevelRefusal(c, chosen.RealHome()); why != "" {
					return toolErr(errors.New(why + "; nothing was planned")), nil
				}
				if why := chosen.SensitiveRefusal(c, chosen.RealHome()); why != "" {
					return toolErr(errors.New(why + "; nothing was planned")), nil
				}
				resolved = append(resolved, c)
			}
			rep, err := d.scan(ctx)
			if err != nil {
				return toolErr(err), nil
			}
			plan, err := protectedPlan(rep.Items, a.IncludeReview, resolved)
			if err != nil && rep.Incomplete {
				// A named path a partial scan may have missed is the
				// partial scan's result, never "not found".
				return toolErr(errors.New(partialScanMsg + " " + err.Error() + ". Nothing was planned; run the scan again once it can read everything.")), nil
			}
			if err != nil {
				return toolErr(err), nil
			}
			var b bytes.Buffer
			printPlan(&b, plan, "en", false, 90)
			// The suggested command reproduces this exact plan.
			// Named by the resolved paths, never as typed: the server's
			// working folder is not the caller's.
			suggest := cleanPlanCommand(resolved, a.IncludeReview)
			if rep.Incomplete {
				// busboy clean moves nothing from a partial scan: no
				// command to run is offered from one.
				b.WriteString("The scan is partial (" + rep.Error + "), so busboy clean would move nothing. Fix what it could not read, then plan again.\n")
				for _, w := range rep.Warnings {
					b.WriteString("  " + w + "\n")
				}
				suggest = ""
			} else {
				b.WriteString("Dry run: nothing moved. To do it, in a terminal: " + suggest + ". Moving frees no space until busboy empty.\n")
			}
			var rows []render.Bar
			for i, it := range plan.Items {
				if i >= 14 {
					break
				}
				c := chart.Green
				if it.Verdict == core.Review {
					c = chart.Amber
				}
				lbl := it.Label
				if lbl == "" {
					lbl = strings.ReplaceAll(it.Kind, "_", " ")
				}
				rows = append(rows, render.Bar{Label: chart.ShortHome(it.Path), Sub: lbl, Bytes: it.SizeBytes, Color: c})
			}
			// The picture says the same command as the text: never a
			// broad clean for a restricted or partial plan.
			footer := "Nothing was moved. Run " + suggest + " in a terminal to move these; busboy restore undoes it."
			if rep.Incomplete || suggest == "" {
				footer = "Nothing was moved. The scan was partial, so nothing should move yet: run busboy scan again, then pick items with busboy review."
			}
			img := render.Bars("busboy clean · plan", fmt.Sprintf("%d items · %s would move to holding (dry run)", len(plan.Items), render.Size(plan.Bytes)), rows, footer)
			cp := map[string]any{"view": "clean_plan", "dry_run": true, "plan": plan, "command": suggest, "ok": !rep.Incomplete, "incomplete": rep.Incomplete}
			if rep.Incomplete {
				cp["error"], cp["warnings"] = rep.Error, rep.Warnings
			}
			out := result(b.String(), img, cp)
			if rep.Incomplete {
				return partial(out, rep.Error), nil
			}
			return out, nil
		})
	s.AddTool(&mcp.Tool{Name: "session_status", Meta: uiMeta, Annotations: ann("Dev sessions and protection"),
		Description: "Show open busboy dev sessions (one per project), pinned protected paths, the recent-activity protection window, available disk space (as macOS Settings shows it), and which scanned items are protected (in use) and why. " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		rep, err := d.scan(ctx)
		if err != nil {
			return toolErr(err), nil
		}
		prot := newChecker().Apply(rep.Items)
		fr := freeSpace()
		ss := session.List()
		var lines []string
		lines = append(lines, "busboy sessions · "+fmt.Sprint(len(ss))+" open", "")
		for _, x := range ss {
			lines = append(lines, "  "+chart.ShortHome(x.Project)+"  started "+x.Started.Local().Format("Jan 2 15:04"))
		}
		lines = append(lines, "", "Free: "+render.Size(fr.Available))
		lines = append(lines, "", fmt.Sprintf("Protected (in use) · %d", len(prot)))
		paths := make([]string, 0, len(prot))
		for p := range prot {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		var plist []map[string]any
		for _, p := range paths {
			lines = append(lines, fmt.Sprintf("  %-50s %s", chart.ShortHome(p), prot[p].Why))
			plist = append(plist, map[string]any{"path": p, "project": prot[p].Project, "why": prot[p].Why})
		}
		var rows []render.Bar
		rows = append(rows, render.Bar{Label: "Protected (in use)", Sub: fmt.Sprintf("%d items", len(prot)), Bytes: int64(len(prot)), Color: chart.Blue})
		img := render.Bars("busboy sessions", fmt.Sprintf("%d open · %s free", len(ss), render.Size(fr.Available)), rows, "busboy · read-only")
		sj := []map[string]any{}
		for _, x := range ss {
			sj = append(sj, map[string]any{"project": x.Project, "label": x.Label, "started": x.Started})
		}
		st := map[string]any{"view": "session_status", "open_sessions": sj, "free_bytes": fr.Available, "free_source": fr.Source,
			"pinned": guard.Pins(), "protect_days": loadSettings().ProtectDays, "worktree_recent_days": recentDaysShown(), "protected": plist,
			"ok": !rep.Incomplete, "incomplete": rep.Incomplete}
		if rep.Incomplete {
			// Like every other partial tool result: ok false with the reason
			// at the top level, not only in the text.
			st["error"] = rep.Error
		}
		res := result(strings.Join(lines, "\n"), img, st)
		if rep.Incomplete {
			return partial(res, rep.Error), nil
		}
		return res, nil
	})
	s.AddTool(&mcp.Tool{Name: "stats", Meta: uiMeta, Annotations: ann("Lifetime savings"),
		Description: "Lifetime savings from busboy: space freed for good and space in holding (kept separate), items cleaned, cleanups, biggest single win, breakdown by category and tier, reinstalls avoided, time saved (estimate) and storage cost saved (estimate, only when the user set a price per GB), and a weekly timeline. " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		st := stats.Build(time.Now())
		text := strings.Join(statsLines(st, chart.Chat(90)), "\n")
		res := result(text, statsPNG(st), map[string]any{"view": "stats", "stats": st})
		if st.Incomplete {
			// Holding or the log could not be read: an error.
			res.IsError = true
			res.Content = append([]mcp.Content{&mcp.TextContent{Text: "busboy: " + st.Error}}, res.Content...)
		}
		return res, nil
	})
	s.AddTool(&mcp.Tool{Name: "docker_report", Meta: uiMeta, Annotations: ann("Docker disk use (read-only)"),
		Description: "Report Docker disk use: images, containers, volumes and build cache with sizes and reclaimable space, plus suggested prune commands for the user to run. What it reads: the docker CLI (docker info, docker system df -v, compose details), Docker Desktop's settings file (to find its disk image) and that disk image's size; nothing else of Docker's. busboy never runs prune or rm. If Docker is missing, stopped or not responding, the state says so; an error or timeout marks the report incomplete. " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		r := dockerProbe(ctx, true, 15*time.Second)
		var b strings.Builder
		printDocker(&b, r, false)
		var rows []render.Bar
		for _, t := range r.Types {
			rows = append(rows, render.Bar{Label: t.Type, Sub: fmt.Sprintf("%d · %s reclaimable", t.Total, render.Size(t.Reclaimable)), Bytes: t.Size, Color: chart.Blue})
		}
		sub := fmt.Sprintf("%s used · %s reclaimable", render.Size(r.TotalBytes), render.Size(r.ReclaimableBytes))
		if r.State != "ok" {
			sub = r.Note
		}
		img := render.Bars("busboy docker", sub, rows, "busboy never runs docker prune or rm")
		return result(b.String(), img, map[string]any{"view": "docker_report", "docker": r}), nil
	})
	s.AddTool(&mcp.Tool{Name: "auto_status", Meta: uiMeta, Annotations: ann("Automation status (read-only)"),
		Description: "Show whether busboy auto (the opt-in daily check) is on (launchd has the job loaded), whether its plist exists, the time launchd runs it versus the time in settings and notification thresholds, whether auto_quick is on, and the last run's summary. Turning it on or off is only possible in a terminal (busboy auto on/off). " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		st := readAutoStatus()
		var rows []render.Bar
		sub := "off"
		if st.On {
			sub = "on · daily at " + st.LaunchdTime
		}
		if !st.OK {
			sub += " · " + st.Error
		}
		if st.Last != nil {
			rows = append(rows, render.Bar{Label: "Safe to clear (last run)", Bytes: st.Last.SafeBytes, Color: chart.Green},
				render.Bar{Label: "Free (last run)", Bytes: st.Last.FreeBytes, Color: chart.Blue})
		}
		img := render.Bars("busboy auto", sub, rows, "busboy · read-only")
		return result(strings.Join(autoStatusLines(st), "\n"), img, map[string]any{"view": "auto_status", "auto": st}), nil
	})
	s.AddTool(&mcp.Tool{Name: "volumes", Meta: uiMeta, Annotations: ann("Volumes and what busboy may walk"),
		Description: "List mounted volumes with capacity, used and free space, and whether the user allowed busboy to walk each one (report only). Other volumes stay capacity-only until the user runs busboy volumes allow in a terminal; cleaning other volumes is not supported yet. " + readOnlyNote,
		InputSchema: schema("")}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if bad := noArgs(req); bad != nil {
			return bad, nil
		}
		vr := volumeList()
		var rows []render.Bar
		var lines []string
		for _, v := range vr {
			rows = append(rows, render.Bar{Label: v.Name, Sub: v.State, Bytes: v.Used, Color: chart.Blue})
			lines = append(lines, fmt.Sprintf("%-22s %-34s %s of %s · %s", v.Name, v.Mount, render.Size(v.Used), render.Size(v.Capacity), v.State))
		}
		img := render.Bars("busboy volumes", fmt.Sprintf("%d volumes", len(vr)), rows, "busboy · read-only")
		return result(strings.Join(lines, "\n"), img, map[string]any{"view": "volumes", "volumes": vr, "allowed": allowedVolumes()}), nil
	})
	s.AddTool(&mcp.Tool{Name: "report_issue", Annotations: ann("Draft a busboy problem report"),
		Description: "Draft a problem report for busboy itself (version, OS, the last recorded busboy error, optionally a scan summary) and a prefilled GitHub new-issue URL. " +
			"It holds only fields busboy defines: command and flag names, an error kind, the exit code, a crash's function names, reason codes, sizes, counts and salted hashes. " +
			"No paths, folder, repo or branch names, arguments or error text. This tool files nothing, opens nothing and sends nothing. " +
			"Show the whole report to the user and ask before filing; if they agree, give them the URL to open themselves (or have them run busboy report in a terminal). " +
			"With include_scan it lists the items bb scan would list (the user's ~/.busboy config) offline, from the filesystem alone: no git and no GitHub, so nothing leaves the machine before you see the draft, and every item's verdict is \"unknown\" (use the scan tool for real verdicts). " + readOnlyNote,
		InputSchema: schema(`"include_scan":{"type":"boolean","description":"also include a structured scan summary (reason codes, sizes, hashed ids; every verdict is \"unknown\" because git is not run), from the filesystem (slower; offline, GitHub is never asked; only when the problem is about scan results)"}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				IncludeScan bool `json:"include_scan"`
			}
			if err := toolArgs(req.Params.Arguments, &a); err != nil {
				return toolErr(err), nil
			}
			o := reportOpts{}
			if a.IncludeScan {
				sc := d.reportScan
				if sc == nil { // never fall back to the normal scan, which runs git and gh
					return toolErr(errors.New("report_issue: the offline report scan is not available")), nil
				}
				o.scan = func() (*scan.Report, error) { return sc(ctx) }
			}
			rep, err := buildReport(o)
			if err != nil {
				return toolErr(err), nil
			}
			text := rep.text()
			// Read-only: nothing is saved here. A cut report points at bb report, which can save it.
			link, cut := issueURL(rep.issueTitle(), text, "The report was cut to fit a link; run busboy report in a terminal to save the full one and attach it.")
			var b strings.Builder
			b.WriteString(text)
			b.WriteString("\nPrefilled issue (not filed; show the report above to the user and ask before they open it):\n" + link + "\n")
			if cut {
				b.WriteString("\nThe link holds a shortened report. For the full one, the user can run busboy report in a terminal.\n")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: b.String()}},
				StructuredContent: map[string]any{"view": "report_issue", "report": rep, "issue_url": link, "truncated": cut, "filed": false}}, nil
		})
	s.AddResource(&mcp.Resource{URI: ViewURI, Name: "busboy view", Title: "busboy charts", MIMEType: ViewMIME,
		Description: "Interactive busboy view for MCP Apps hosts: storage cards, scan and plan bars, and a clickable folder map."},
		func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: ViewURI, MIMEType: ViewMIME, Text: mcpViewPage}}}, nil
		})
	return s
}

// levelDetail lists what is inside the biggest child folders (depth 2-3)
// and the folder paths an agent can pass back as path to drill in.
func levelDetail(node *diskmap.Node, tiles []*diskmap.Node, depth int) []string {
	var out, drill []string
	var walk func(n *diskmap.Node, d int, indent string)
	walk = func(n *diskmap.Node, d int, indent string) {
		if d > depth || !openable(n) {
			return
		}
		kids := diskmap.LevelTiles(n.Children, 5, n.Kind == "fold")
		out = append(out, indent+"Inside "+n.Name+"/:")
		for _, c := range kids {
			name := c.Name
			if c.Kind == "dir" {
				name += "/"
			}
			out = append(out, fmt.Sprintf("%s  %9s  %s", indent, render.Size(c.Size), name))
		}
		for i, c := range kids {
			if i < 2 {
				walk(c, d+1, indent+"  ")
			}
		}
	}
	shown := 0
	for _, t := range tiles {
		if openable(t) && t.Path != "" && t.Kind == "dir" {
			drill = append(drill, chart.ShortHome(t.Path))
			if shown < 4 {
				walk(t, 2, "")
				shown++
			}
		}
	}
	var res []string
	if len(out) > 0 {
		res = append(append(res, ""), out...)
	}
	if len(drill) > 0 {
		if len(drill) > 6 {
			drill = drill[:6]
		}
		res = append(res, "", "Drill in (call map with one of these as path):")
		for _, p := range drill {
			res = append(res, "  "+p)
		}
	}
	return res
}

func result(text string, png []byte, structured map[string]any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: text}, &mcp.ImageContent{Data: png, MIMEType: "image/png"}},
		StructuredContent: structured,
	}
}

// protectedPlan is busboy clean's dry-run plan: pins, sessions and
// recent activity hold items back as skipped, exactly as the CLI shows them,
// and never as items that would move.
func protectedPlan(items []core.Item, includeReview bool, paths []string) (clean.Plan, error) {
	prot := newChecker().Apply(items)
	named := map[string]bool{}
	for _, n := range paths {
		named[n] = true // already resolved by the caller
	}
	live := core.LiveItemsByPath(items)
	var allowed []core.Item
	var held []clean.Skip
	for _, it := range items {
		if _, hasLive := live[it.Path]; hasLive && it.Kind == "stale_registration" && len(paths) != 0 {
			continue
		}
		if pr, ok := prot[it.Path]; ok && it.NestedIn == "" && it.Kind != "stale_registration" {
			held = append(held, clean.Skip{Item: it, Why: heldBackText(pr.Why)})
			continue
		}
		allowed = append(allowed, it)
	}
	plan, err := clean.MakePlan(allowed, clean.PlanOptions{IncludeReview: includeReview, Paths: paths})
	if err != nil {
		// Every named path is held back: an empty plan listing why.
		for n := range named {
			found := false
			for _, h := range held {
				found = found || h.Item.Path == n
			}
			if !found {
				return plan, err
			}
		}
		if len(named) == 0 {
			return plan, err
		}
		plan = clean.Plan{Items: []core.Item{}, Skipped: []clean.Skip{}}
	}
	for _, h := range held {
		if len(paths) == 0 && (h.Item.Verdict == core.Removable || (includeReview && h.Item.Verdict == core.Review)) || named[h.Item.Path] {
			plan.Skipped = append(plan.Skipped, h)
		}
	}
	return plan, nil
}

// partial marks a result whose scan or walk is partial: the
// structured result has incomplete: true, ok: false and error, the view is
// kept so it can show what was read, and the first text says it is partial.
func partial(res *mcp.CallToolResult, why string) *mcp.CallToolResult {
	res.Content = append([]mcp.Content{&mcp.TextContent{Text: "busboy: partial: " + why}}, res.Content...)
	return res
}

func toolErr(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "busboy: " + err.Error()}}}
}

func runMCP(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("mcp", stderr)
	if !parseCmd(fs, args, stdout, "") {
		return 2
	}
	if !noPositionals(fs, stdout, "", false) {
		return 2 // before the server starts: stdout stays clean for no client
	}
	if isTTY(os.Stdin) && isTTY(stdout) {
		fmt.Fprintln(stderr, "busboy mcp is an MCP server for AI agents; it talks JSON-RPC on stdin/stdout.")
		fmt.Fprintln(stderr, "Add it to your agent instead of running it by hand. See: busboy help mcp")
		fmt.Fprintln(stderr, "Waiting for a client on stdin (Ctrl-C to quit)…")
	}
	if err := newMCPServer(realDeps()).Run(context.Background(), mcpStdio(os.Stdin, stdout)); err != nil {
		fmt.Fprintln(stderr, prog()+" mcp:", err)
		return 1
	}
	return 0
}
