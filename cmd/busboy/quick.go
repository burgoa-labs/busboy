package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/chosen"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/docker"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/session"
	"github.com/burgoa-labs/busboy/internal/space"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// prog is the name this binary was called as: "bb" through the alias.
func prog() string {
	if filepath.Base(os.Args[0]) == "bb" {
		return "bb"
	}
	return "busboy"
}

// wantsJSON reports whether args ask for JSON (so errors can be JSON too),
// reading them the way parseArgs does: flags anywhere before a "--" that ends
// them, the last --json setting wins (--json --json=false is text), and a
// word that looks like a flag is never another flag's value, so it is never
// hidden as one ("scan --roots --json" asks for JSON, and --roots has no value).
func wantsJSON(args []string) bool {
	on := false
	for _, a := range args {
		if a == "--" {
			break
		}
		if !isFlagWord(a) || strings.HasPrefix(a, "---") {
			continue
		}
		name, hasValue := flagName(a)
		if name != "json" {
			continue
		}
		if !hasValue {
			on = true
			continue
		}
		// --json=true, --json=1, -json=f: every spelling the flag package accepts
		if v, err := strconv.ParseBool(a[strings.Index(a, "=")+1:]); err == nil {
			on = v
		}
	}
	return on
}

// failJSON prints an error as JSON on stdout and returns code.
func failJSON(stdout io.Writer, schema, msg string, code int) int {
	writeJSON(stdout, map[string]any{"schema": schema, "ok": false, "error": msg})
	return code
}

func diskSpace(path string) (free, total int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}

func holdingSummary() (batches, items int, bytes int64, newest string) {
	bs, _ := clean.Batches()
	for _, b := range bs {
		batches++
		items += len(b.Items)
		bytes += b.Bytes()
	}
	if batches > 0 {
		newest = bs[len(bs)-1].ID
	}
	return
}

func doScanQuiet(cfg *config.Config, roots []string, lang string, budget time.Duration, quiet bool, stderr io.Writer) (items []core.Item, err error) {
	rep, err := scanReport(cfg, roots, lang, budget, quiet, stderr)
	if err != nil {
		return nil, err
	}
	return rep.Items, nil
}

// scanReport is doScanQuiet with the whole report, so a caller can tell a
// partial scan (time budget, cancel, unreadable folders) from a complete one.
func scanReport(cfg *config.Config, roots []string, lang string, budget time.Duration, quiet bool, stderr io.Writer) (*scan.Report, error) {
	spOut := stderr
	if quiet {
		spOut = io.Discard
	}
	sp := startSpinner(spOut, "🔍 Scanning…")
	rep, err := doScanP(cfg, roots, false, lang, budget, func(s string) { sp.set("🔍 " + shortHome(s) + "…") })
	sp.end()
	if err != nil {
		return nil, err
	}
	if w := recentDaysWarning(); w != "" && !quiet {
		fmt.Fprintln(stderr, "busboy: "+w)
	}
	return rep, nil
}

// ---------- now ----------

// nowPlan drops protected items and plans the safe ones, the way now and the
// app header count "safe to clean".
func nowPlan(items []core.Item) (prot map[string]guard.Protection, kept []core.Item, plan clean.Plan, protN int, protB int64) {
	prot = newChecker().Apply(items)
	for _, it := range items {
		if _, ok := prot[it.Path]; ok && it.NestedIn == "" && it.Kind != "stale_registration" {
			protN++
			protB += it.SizeBytes
			continue
		}
		kept = append(kept, it)
	}
	plan, _ = clean.MakePlan(kept, clean.PlanOptions{})
	return prot, kept, plan, protN, protB
}

// nowKeep is the Keep total exactly as bb scan counts it: top-level items
// whose verdict is keep. Guard protection (pins, open sessions, protect_days)
// is a separate count; an item can be in both.
func nowKeep(items []core.Item) (n int, b int64) {
	t := scan.TotalsOf(items)
	return t.ByVerdict[string(core.Keep)], t.BytesByVerdict[string(core.Keep)]
}

func runNow(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("now", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	budget := fs.Duration("budget", 90*time.Second, "time budget")
	if !parseCmd(fs, args, stdout, "busboy.now.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.now.v1", *asJSON) {
		return 2
	}
	usageChecked()
	lang := i18n.Detect("")
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		if *asJSON {
			configFailKind(err) // the same kind as the text output's
			return failJSON(stdout, "busboy.now.v1", "config error: "+err.Error(), 2)
		}
		printConfigErr(stderr, lang, *cfgPath, err)
		return 2
	}
	if code, stop := settingsGate(stdout, stderr, "now", "busboy.now.v1", *asJSON); stop {
		return code
	}
	recoverHolding(stderr, *asJSON) // only once the arguments and config are good
	dockerCh := make(chan docker.Report, 1)
	go func() {
		defer recordGoroutinePanic()
		dockerCh <- dockerProbe(context.Background(), false, 8*time.Second)
	}()
	rep, err := scanReport(cfg, splitRoots(*roots), lang, *budget, *asJSON, stderr)
	if err != nil {
		if *asJSON {
			failErr(err)
			return failJSON(stdout, "busboy.now.v1", err.Error(), 1)
		}
		printErr(stderr, err)
		return 1
	}
	items := rep.Items
	// A partial scan is reported as partial and exits 1.
	nowCode := 0
	if rep.Incomplete {
		setFailKind(kindIncomplete)
		nowCode = 1
	}
	prot, kept, plan, protN, protB := nowPlan(items)
	keepN, keepB := nowKeep(items)
	tot := scan.TotalsOf(items) // held back: removable but protected, as bb scan counts it
	var rvN int
	var rvB int64
	for _, it := range kept {
		if it.NestedIn == "" && it.Verdict == core.Review {
			rvN++
			rvB += it.SizeBytes
		}
	}
	fr := freeSpace()
	free, total := fr.Available, fr.Total
	plain, purgeable := diskLikeDF(fr)
	hb, hi, hbytes, newest := holdingSummary()
	allBatches, _ := clean.Batches()
	exp := holdingExpiry(allBatches, time.Now())
	protSet := map[string]bool{}
	for k := range prot {
		protSet[k] = true
	}
	ai := aiLeftovers(cfg, items, protSet)
	dr := <-dockerCh
	p := prog()
	next, why := p+" scan", "nothing safe to clean right now"
	switch {
	case len(plan.Items) > 0:
		next, why = p+" quick", "move the safe items to holding (asks first, undo with "+p+" undo)"
	case exp.Batches > 0:
		next, why = p+" empty --expired", "frees "+i18n.Size(lang, exp.Bytes)+" of expired holding for good (asks first)"
	case hb > 0:
		next, why = p+" status", "see what's in holding; "+p+" empty --older 7d frees it for good"
	case rvN > 0:
		next, why = p+" review --tier review", "look over the review items"
	}
	sw, swOK := space.SwapUsage()
	if *asJSON {
		obj := map[string]any{
			"schema": "busboy.now.v1", "ok": nowCode == 0, "incomplete": rep.Incomplete,
			"disk": map[string]any{"free_bytes": free, "total_bytes": total, "free_source": fr.Source,
				"df_available_bytes": plain, "purgeable_bytes": purgeable},
			"swap":      swapJSON(swOK, sw),
			"safe":      map[string]any{"count": len(plan.Items), "bytes": plan.Bytes},
			"held_back": map[string]any{"count": tot.HeldBack, "bytes": tot.HeldBackBytes},
			"review":    map[string]any{"count": rvN, "bytes": rvB},
			// keep matches bb scan's Keep total; protected (unchanged) is
			// what the guard holds back: pins, open sessions, protect_days.
			"keep":          map[string]any{"count": keepN, "bytes": keepB},
			"protected":     map[string]any{"count": protN, "bytes": protB},
			"open_sessions": sessionListJSON(),
			"holding": map[string]any{"batches": hb, "items": hi, "bytes": hbytes, "newest_batch": newest,
				"holding_days": exp.Days, "expired_batches": exp.Batches, "expired_items": exp.Items, "expired_bytes": exp.Bytes,
				"empty_expired_frees_bytes": exp.Bytes, "auto_empty_expired": exp.Auto},
			"ai_leftovers": ai,
			"docker":       map[string]any{"state": dr.State, "total_bytes": dr.TotalBytes, "reclaimable_bytes": dr.ReclaimableBytes, "note": dr.Note},
			"next":         next, "next_why": why,
		}
		if nowCode != 0 {
			obj["error"] = partialScanMsg
		}
		return max(writeJSON(stdout, obj), nowCode)
	}
	if nowCode != 0 {
		fmt.Fprintln(stderr, prog()+" now: "+partialScanMsg)
	}
	pp := pal{fancy(stdout)}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("📋")+p+" · where things are now"))
	fmt.Fprintln(stdout)
	row := func(k, v string) { fmt.Fprintf(stdout, "  %-14s %s\n", k, v) }
	if total > 0 {
		row("Disk free", diskFreeText(lang, fr))
	}
	if swOK {
		row("Swap", pp.c(cDim, fmt.Sprintf("%s used of %s · info only, macOS manages it (busboy never touches swap)", i18n.Size(lang, sw.Used), i18n.Size(lang, sw.Total))))
	}
	safeLine := fmt.Sprintf("%s · %d %s", i18n.Size(lang, plan.Bytes), len(plan.Items), plural(len(plan.Items), "item"))
	if tot.HeldBack > 0 {
		safeLine += pp.c(cDim, fmt.Sprintf(" · %s more held back as protected (%d %s)", i18n.Size(lang, tot.HeldBackBytes), tot.HeldBack, plural(tot.HeldBack, "item")))
	}
	row("Safe to clear", safeLine)
	row("Needs review", fmt.Sprintf("%s · %d %s", i18n.Size(lang, rvB), rvN, plural(rvN, "item")))
	if keepN > 0 {
		row("Keep", fmt.Sprintf("%s · %d %s", i18n.Size(lang, keepB), keepN, plural(keepN, "item")))
	}
	if protN > 0 {
		row("Protected", fmt.Sprintf("%s · %d %s in use (pinned, open dev session or recently active project) · never cleared", i18n.Size(lang, protB), protN, plural(protN, "item")))
	}
	if ss := session.List(); len(ss) > 0 {
		var names []string
		for _, x := range ss {
			names = append(names, shortHome(x.Project))
		}
		row("Open sessions", fmt.Sprintf("%d · %s", len(ss), strings.Join(names, ", ")))
	}
	if hb == 0 {
		row("In holding", "nothing")
	} else {
		row("In holding", fmt.Sprintf("%s · %d %s in %d %s", i18n.Size(lang, hbytes), hi, plural(hi, "item"), hb, plural(hb, "batch")))
		if exp.Batches > 0 {
			row("  Expired", pp.c(cAmber, fmt.Sprintf("%s · older than %d days · %s empty --expired frees %s", i18n.Size(lang, exp.Bytes), exp.Days, p, i18n.Size(lang, exp.Bytes))))
		} else if exp.Days > 0 {
			row("  Expired", pp.c(cDim, fmt.Sprintf("nothing yet (after %d days)", exp.Days)))
		}
	}
	row("Docker", dockerLine(dr, lang))
	fmt.Fprintln(stdout)
	printAILeftovers(stdout, ai, lang, pp)
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "  Next: "+pp.c(cCyan+cBold, next)+"  "+pp.c(cDim, why))
	fmt.Fprintln(stdout, pp.c(cDim, "  List items: "+p+" review · Undo: "+p+" undo · All commands: "+p+" help"))
	return nowCode
}

// ---------- review ----------

type reviewRow struct {
	clean.ReviewEntry
	Tier      string `json:"tier"`
	Reason    string `json:"reason"`
	Why       string `json:"protected_why,omitempty"`
	Reinstall string `json:"reinstall,omitempty"`
	// Note is said for every temp item and app-data item.
	Note string `json:"note,omitempty"`
	// group is the scan item's group (temp, app_data, remembered).
	group string
	// checks are the item's PR and couldn't-check keep reasons
	// (output.CheckKeeps): the text listing always prints them.
	checks []string
	// checkout: the item is a git checkout (a worktree or clone found by a
	// category rule); it is never collapsed.
	checkout bool
}

// groupNote is the line every listing shows for a temp or app-data item.
func groupNote(group string) string {
	switch group {
	case core.GroupTemp:
		return "macOS clears unused temp files after 3 days"
	case core.GroupAppData:
		return "app data: the app may download it again or lose offline content; review"
	case core.GroupRemembered:
		return "you asked busboy to remember this (~/.busboy/remembered.yaml); only " + prog() + " rm moves it"
	}
	return ""
}

func runReview(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("review", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	all := fs.Bool("all", false, "list every item (no collapsed groups)")
	cat := fs.String("category", "", "only this category (e.g. logs.old)")
	tier := fs.String("tier", "", "only removable, review, report or keep")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	budget := fs.Duration("budget", 90*time.Second, "time budget")
	if !parseCmd(fs, args, stdout, "busboy.review.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.review.v1", *asJSON) {
		return 2
	}
	if *tier != "" && *tier != "removable" && *tier != "review" && *tier != "report" && *tier != "keep" && *tier != "protected" && *tier != "reinstall" {
		msg := "--tier must be removable, review, report, keep, protected or reinstall"
		return usageJSONErr(stdout, stderr, "review", "busboy.review.v1", *asJSON, msg, msg)
	}
	usageChecked()
	jerr := func(msg string, code int) int {
		if *asJSON {
			return failJSON(stdout, "busboy.review.v1", msg, code)
		}
		fmt.Fprintln(stderr, prog()+" review: "+msg)
		return code
	}
	lang := i18n.Detect("")
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		if *asJSON {
			configFailKind(err) // the same kind as the text output's
			return failJSON(stdout, "busboy.review.v1", "config error: "+err.Error(), 2)
		}
		printConfigErr(stderr, lang, *cfgPath, err)
		return 2
	}
	// Protections come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "review", "busboy.review.v1", *asJSON); stop {
		return code
	}
	rep, err := scanReport(cfg, splitRoots(*roots), lang, *budget, *asJSON, stderr)
	if err != nil {
		failErr(err)
		return jerr(err.Error(), 1)
	}
	items := rep.Items
	rv := clean.BuildReview(items)
	reasons := map[[2]string]core.Item{}
	for _, it := range items {
		reasons[[2]string{it.Path, it.ID}] = it
	}
	// The commands review prints scan the way this one did: a category
	// from --config, or worktrees under --roots, would otherwise be missing.
	var scanArgs string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config", "roots", "budget":
			scanArgs += " " + flagArg(f.Name, f.Value.String())
		}
	})
	see := prog() + " scan --json" + scanArgs
	reviewGuard := newChecker()
	rows := []reviewRow{}
	for _, e := range rv.Items {
		it := reasons[[2]string{e.Path, e.ItemID}]
		t := clean.Tier(e.Verdict)
		why := ""
		if pr := reviewGuard.Check(it); pr != nil {
			t, why = "protected", pr.Why
			// Say why the item itself is kept (open PR, unpushed commits...), not
			// only why its project is protected.
			if e.Verdict == core.Keep {
				if r := blockReasonOf(it, see); r != "" {
					why = r + " · " + why
				}
			}
		}
		re := ""
		if e.Kind != "stale_registration" && deps.Is(e.Path) {
			re = deps.Reinstall(e.Path)
			if t != "protected" {
				t = "reinstall"
			} else {
				why += " · reinstall needed (on purpose only)"
			}
		}
		if *tier != "" && t != *tier {
			continue
		}
		if *cat != "" && e.Category != *cat {
			continue
		}
		rows = append(rows, reviewRow{ReviewEntry: e, Tier: t, Reason: reviewReasonOf(it, see), Why: why, Reinstall: re, Note: groupNote(it.Group), group: it.Group,
			checks: output.CheckKeeps(it), checkout: it.OwnerRepo != "" || it.Fingerprint.Head != ""})
	}
	rank := map[string]int{"removable": 0, "review": 1, "protected": 2, "reinstall": 3, "report": 4, "keep": 5}
	sort.SliceStable(rows, func(i, j int) bool { return rank[rows[i].Tier] < rank[rows[j].Tier] })
	// The default text listing collapses big rule categories (caches, temp,
	// logs, downloads...) to their largest rows plus one summary line, with
	// project, worktree and AI-tool work items first in each tier. It is a
	// filtered listing like --category: only the rows it shows get numbers
	// and go into the saved snapshot; a collapsed row has no number and
	// nothing removes it unless it is listed (--all or --category) and picked.
	// --all, --category and --json list every row.
	total := len(rows)
	var more map[int]reviewMore
	if !*asJSON && !*all && *cat == "" {
		rows, more = collapseReview(rows, reviewCap)
	}
	// The numbers are the displayed rows, in display order, and only those:
	// a filtered listing numbers what it shows and nothing else.
	shown := make([]clean.ReviewEntry, len(rows))
	for i := range rows {
		shown[i] = rows[i].ReviewEntry
	}
	snap := clean.Snapshot("review", shown)
	p := prog()
	partial := rep.Incomplete
	// A partial listing saves no snapshot, so it shows no numbers either:
	// nothing printed can be passed to rm.
	for i := range rows {
		rows[i].N = 0
		if !partial {
			rows[i].N = snap.Items[i].N
		}
	}
	if partial {
		// A partial scan never replaces the saved snapshot: its
		// numbers can't be used with rm.
		setFailKind(kindIncomplete)
		snap.ID = ""
	} else if err := clean.SaveReview(snap); err != nil {
		failErr(err)
		return jerr("can't save the review list: "+err.Error(), 1)
	}
	if *asJSON {
		type out struct {
			N         int    `json:"n,omitempty"`
			ID        string `json:"id"`
			Tier      string `json:"tier"`
			Category  string `json:"category"`
			SizeBytes int64  `json:"size_bytes"`
			Path      string `json:"path"`
			Reason    string `json:"reason"`
			CanRemove bool   `json:"can_remove"`
			Why       string `json:"protected_why,omitempty"`
			Reinstall string `json:"reinstall,omitempty"`
		}
		list := []out{}
		for _, r := range rows {
			list = append(list, out{N: r.N, ID: r.ID, Tier: r.Tier, Category: r.Category, SizeBytes: r.SizeBytes, Path: r.Path, Reason: r.Reason, CanRemove: r.Tier == "removable" || r.Tier == "review" || r.Tier == "reinstall", Why: r.Why, Reinstall: r.Reinstall})
		}
		m := map[string]any{"schema": "busboy.review.v1", "ok": !partial, "review": snap.ID, "created": snap.Created, "count": len(list), "items": list,
			"remove_with": p + " rm <n>... --review " + snap.ID + " --yes", "incomplete": partial, "warnings": nonNil(rep.Warnings)}
		if partial {
			m["error"] = partialScanMsg
			m["remove_with"] = ""
			return writeJSONCode(stdout, m, 1)
		}
		return writeJSON(stdout, m)
	}
	pp := pal{fancy(stdout)}
	width := termWidth(stdout)
	if width < 60 {
		width = 100
	}
	head := fmt.Sprintf("%s review · %d %s", p, total, plural(total, "item"))
	if len(rows) < total {
		head += fmt.Sprintf(" · %d shown", len(rows))
	}
	if !partial {
		head += " · review " + snap.ID
	}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("👀")+head))
	fmt.Fprintln(stdout)
	tierCol := map[string]string{"reinstall": cAmber, "removable": cGreen, "review": cAmber, "report": cDim, "keep": "\x1b[38;5;75m", "protected": "\x1b[38;5;75m"}
	lastTier := ""
	for i, r := range rows {
		if r.Tier != lastTier {
			if lastTier != "" {
				fmt.Fprintln(stdout)
			}
			fmt.Fprintln(stdout, pp.c(cBold+tierCol[r.Tier], tierTitle[r.Tier]))
			lastTier = r.Tier
		}
		label := r.Category
		if label == "" {
			label = r.Reason
		}
		if r.Why != "" {
			label = r.Why
		}
		if r.Reinstall != "" && r.Tier == "reinstall" {
			label = "reinstall with: " + r.Reinstall
		}
		// A PR, or a check busboy couldn't make, keeps the item: say so on
		// every row, whatever else the label shows (a category, a protection).
		for _, m := range r.checks {
			if !strings.Contains(label, m) {
				label = strings.TrimPrefix(label+" · "+m, " · ")
			}
		}
		path := shortHome(r.Path)
		fixed := 4 + 2 + 9 + 2 + 10 + 2
		pw := width - fixed - 3 - len([]rune(label))
		below := ""
		if pw < 24 {
			// Too long to share the line with the path: it goes on its own
			// line under the row, in full (it may be why the item is kept).
			below, label = label, ""
		}
		if label != "" {
			label = " · " + label
		}
		num := "  ·"
		if r.N > 0 {
			num = fmt.Sprintf("%3d", r.N)
		}
		fmt.Fprintf(stdout, "  %s  %s  %s  %s%s\n", pp.c(cCyan, num), pp.c(cDim, r.ID),
			pp.c(cBold, fmt.Sprintf("%9s", i18n.Size(lang, r.SizeBytes))), output.PlanPath(path), pp.c(cDim, label))
		if below != "" {
			fmt.Fprintln(stdout, pp.c(cDim, "                             └ "+below))
		}
		if r.Note != "" {
			fmt.Fprintln(stdout, pp.c(cDim, "                             └ "+r.Note))
		}
		if m, ok := more[i]; ok {
			fmt.Fprintln(stdout, pp.c(cDim, fmt.Sprintf("    +  %d more %s %s, %s, not numbered · see them: %s review --tier %s %s%s",
				m.N, m.Category, plural(m.N, "item"), i18n.Size(lang, m.Bytes), p, m.Tier, flagArg("category", m.Category), scanArgs)))
		}
	}
	for _, n := range rep.Notes {
		fmt.Fprintln(stdout, pp.c(cDim, "  Note: "+n+"."))
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "  Nothing matches.")
	}
	fmt.Fprintln(stdout)
	if partial {
		for _, w := range rep.Warnings {
			fmt.Fprintln(stderr, "busboy: "+w)
		}
		fmt.Fprintln(stdout, pp.c(cAmber, partialScanMsg+" These numbers can't be used with "+p+" rm; run "+p+" review again (--budget 0 means no time limit)."))
		return 1
	}
	if hidden := total - len(rows); hidden > 0 {
		allCmd := p + " review --all"
		if *tier != "" {
			allCmd += " --tier " + *tier
		}
		fmt.Fprintln(stdout, pp.c(cDim, fmt.Sprintf("%d %s in big groups (caches, temp, logs...) are summed up in the \"+ more\" lines and have no number. To pick them, list them: %s%s, or the command on a \"+ more\" line for one group.",
			hidden, plural(hidden, "item"), allCmd, scanArgs)))
	}
	fmt.Fprintln(stdout, pp.c(cDim, "Remove some: "+p+" rm <number>... --review "+snap.ID+"   (moves to holding; undo with "+p+" undo)"))
	fmt.Fprintln(stdout, pp.c(cDim, "Numbers belong to review "+snap.ID+" only; a newer listing replaces them. Ids work without --review while the item is unchanged. keep and report items are never removed."))
	return 0
}

// cliArg is s as one shell word: bare when that is safe, quoted otherwise.
func cliArg(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-/,:=+@%") == "" {
		return s
	}
	return shellQuote(s)
}

// flagArg is --name value as shell words for a printed command. A value
// that the flag parser would take for a flag ("-rules.yaml") stays joined
// to its flag (--name=value), as it must be typed.
func flagArg(name, v string) string {
	if !isValueWord(v) {
		return "--" + name + "=" + cliArg(v)
	}
	return "--" + name + " " + cliArg(v)
}

// reviewReasonOf is a review row's reason: what decided the item's
// verdict. A kept item says what keeps it (an open PR, unsaved work, a
// check busboy couldn't make), never only a proof it also has, such as a
// clean working tree. see is the command that lists every reason.
func reviewReasonOf(it core.Item, see string) string {
	if it.Verdict == core.Keep {
		if r := blockReasonOf(it, see); r != "" {
			return r
		}
	}
	return reasonOf(it)
}

// reviewCap is how many rows of a big rule category the default review
// listing shows in each tier; the rest are summed up in one line.
const reviewCap = 5

// reviewMore sums up the rows of one tier and category the listing
// collapsed.
type reviewMore struct {
	Tier, Category string
	N              int
	Bytes          int64
}

// reviewCollapsible: a row from a rule category that can list hundreds of
// items (caches, temp, logs, downloads, app data, and the AI tools' caches,
// logs and temp files in reviewCollapsibleAI). Worktrees and other git
// checkouts, project folders
// (dev.*), the other AI-tool items (ai.*: sessions, transcripts,
// checkpoints, agent worktrees, anything unknown), remembered paths and
// anything that isn't a category item always stay listed one per line.
func reviewCollapsible(r reviewRow) bool {
	if r.Kind != "category" || r.Category == "" || r.group == core.GroupRemembered || r.checkout {
		return false
	}
	if strings.HasPrefix(r.Category, "ai.") {
		return reviewCollapsibleAI[r.Category]
	}
	return !strings.HasPrefix(r.Category, "dev.")
}

// reviewCollapsibleAI are the AI-tool categories that hold only caches,
// logs or temp files the tool recreates (see internal/config/default.yaml).
// An ai.* category not named here (transcripts, sessions, file
// checkpoints, todos, agent worktrees, leftovers that may hold config, or
// one from a user's config) stays listed one per line.
var reviewCollapsibleAI = map[string]bool{
	"ai.claude_code_cache":    true, // cache, debug, paste and shell-snapshot folders
	"ai.claude_code_statsig":  true, // feature-flag and IDE lock caches
	"ai.claude_desktop_cache": true,
	"ai.claude_desktop_logs":  true,
	"ai.codex_cache":          true, // cache and temp (git clones in it stay listed: checkout)
	"ai.codex_logs":           true,
	"ai.cursor_app_cache":     true,
	"ai.cursor_cached_data":   true, // compiled-code cache
	"ai.cursor_logs":          true,
	"ai.windsurf_cache":       true, // caches and logs
}

// collapseReview is the default text listing. rows come in tier order. In
// each tier the rows that always stay listed come first, in that order;
// then each collapsible category follows as one block, largest row first
// (blocks ordered by their largest row), cut to its limit largest rows when
// it has more than limit+1. The rows are ranked by size here, after the
// tiers are final: a protected or reinstall row can sit in a tier among
// rows that had another verdict. more maps the index (in the returned rows)
// of a block's last shown row to what was left out.
func collapseReview(rows []reviewRow, limit int) ([]reviewRow, map[int]reviewMore) {
	out := make([]reviewRow, 0, len(rows))
	more := map[int]reviewMore{}
	for start := 0; start < len(rows); {
		end := start
		for end < len(rows) && rows[end].Tier == rows[start].Tier {
			end++
		}
		var cats []string
		byCat := map[string][]reviewRow{}
		for _, r := range rows[start:end] {
			if !reviewCollapsible(r) {
				out = append(out, r)
				continue
			}
			if _, ok := byCat[r.Category]; !ok {
				cats = append(cats, r.Category)
			}
			byCat[r.Category] = append(byCat[r.Category], r)
		}
		for _, c := range cats {
			sort.SliceStable(byCat[c], func(i, j int) bool { return byCat[c][i].SizeBytes > byCat[c][j].SizeBytes })
		}
		sort.SliceStable(cats, func(i, j int) bool { return byCat[cats[i]][0].SizeBytes > byCat[cats[j]][0].SizeBytes })
		for _, c := range cats {
			rs := byCat[c]
			if len(rs) <= limit+1 {
				out = append(out, rs...)
				continue
			}
			out = append(out, rs[:limit]...)
			m := reviewMore{Tier: rs[0].Tier, Category: c}
			for _, r := range rs[limit:] {
				m.N++
				m.Bytes += r.SizeBytes
			}
			more[len(out)-1] = m
		}
		start = end
	}
	return out, more
}

// partialScanMsg says a scan stopped early or could not read everything.
const partialScanMsg = "The scan is partial (it hit its time budget, was cancelled, or could not read some folders), so it may have missed items."

// nonNil is s, or an empty list for JSON.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

var tierTitle = map[string]string{"removable": "Safe to clear", "review": "Review first", "report": "Just so you know (never removed)", "keep": "Keep (never removed)", "protected": "Protected (in use) · never removed automatically", "reinstall": "Reinstall needed (on purpose only) · remove by name with rm; never in quick, clean or done"}

// ---------- rm ----------

// onExternal reports a path on another mounted volume (/Volumes/...).
// It only looks at the path text, so it never touches that volume.
func onExternal(p string) bool {
	abs, err := filepath.Abs(core.ExpandHome(p))
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	return abs == "/Volumes" || strings.HasPrefix(abs, "/Volumes/") || allowedVolumeOf(abs) != ""
}

type refusal struct {
	Arg  string `json:"arg"`
	Path string `json:"path,omitempty"`
	Why  string `json:"why"`
}

// explicitPath: an rm operand that names a path (absolute, ~ or ./), not a
// number or id.
func explicitPath(a string) bool {
	return strings.HasPrefix(a, "/") || strings.HasPrefix(a, "~") || strings.HasPrefix(a, "./") || strings.HasPrefix(a, "../")
}

// pathOperand: an rm operand that names a path: explicit, or a
// relative path that exists and is not a number or id.
func pathOperand(a string) bool {
	if explicitPath(a) {
		return true
	}
	if isNumber(a) || looksLikeID(a) {
		return false
	}
	_, err := os.Lstat(a)
	return err == nil
}

// alwaysRefusedPlace reports a resolved path rm refuses whatever rule
// matches it: $HOME, a folder directly inside it, or a credential,
// busboy or system folder (or anything inside one), as $HOME is written or
// as it really is.
func alwaysRefusedPlace(p string) bool {
	h, _ := os.UserHomeDir()
	for _, home := range []string{filepath.Clean(h), chosen.RealHome()} {
		if home != "" && home != "." && (chosen.TopLevelRefusal(p, home) != "" || chosen.SensitiveRefusal(p, home) != "") {
			return true
		}
	}
	return false
}

// idList is a repeatable --id flag: operands that are review item ids,
// never paths.
type idList []string

func (l *idList) String() string { return strings.Join(*l, ",") }
func (l *idList) Set(s string) error {
	*l = append(*l, s)
	return nil
}

// lexists reports that something (a link counts) is at p.
func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// ambiguousWhy is the refusal for a bare operand that is both a file or
// folder in the current folder and a review item id: nothing is guessed.
func ambiguousWhy(a string) string {
	return a + " is both a file or folder here and a review item id; nothing was guessed. Name the path as ./" + a + " or the item as --id " + a
}

// isGitWorktreeDir: a linked worktree's folder (its .git is a file).
func isGitWorktreeDir(p string) bool {
	fi, err := os.Lstat(filepath.Join(p, ".git"))
	return err == nil && fi.Mode().IsRegular()
}

func runRm(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("rm", stderr)
	yes := fs.Bool("yes", false, "move without asking")
	dryRun := fs.Bool("dry-run", false, "only show what would move")
	asJSON := fs.Bool("json", false, "machine-readable output")
	override := fs.Bool("override-protection", false, "human at a terminal only: remove protected items after typing each path")
	reinstallOK := fs.Bool("reinstall-ok", false, "state the intent to remove dependency folders (node_modules, .venv...) that need a reinstall; required with --yes when not at a terminal or with --json")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	budget := fs.Duration("budget", 90*time.Second, "time budget")
	reviewID := fs.String("review", "", "the review snapshot the numbers come from (printed by bb review: \"review 7f3a2c\")")
	remember := fs.Bool("remember", false, "after moving a path busboy didn't flag, list it in later scans as a review item (saved in ~/.busboy/remembered.yaml); paths only")
	var idArgs idList
	fs.Var(&idArgs, "id", "a review item id to remove, never read as a path (repeatable); use it when a file in this folder has the same name as an id")
	jsonOut := wantsJSON(args) // as the parse below reads the line; *asJSON once it has
	jerr := func(msg string, code int, refused []refusal) int {
		if jsonOut {
			if refused == nil {
				refused = []refusal{}
			}
			writeJSON(stdout, map[string]any{"schema": "busboy.rm.v1", "ok": false, "error": msg, "review": *reviewID, "refused": refused, "moved": []any{}, "skipped": []any{}})
			return code
		}
		fmt.Fprintln(stderr, prog()+" rm: "+msg)
		return code
	}
	// A usage mistake: rm's JSON error with --json, else the usage line.
	usage := func(msg string) int {
		usageFail()
		if jsonOut {
			return jerr(msg, 2, nil)
		}
		return usageErr(stderr, "rm", msg)
	}
	if !parseCmdJSON(fs, args, jsonOut, func(msg string) { jerr(msg, 2, nil) }) {
		return 2
	}
	jsonOut = *asJSON
	if *dryRun && *yes {
		return usage("--dry-run and --yes can't be used together")
	}
	// Positionals first, then each --id: an index at or past nPos is an id
	// the user marked as one, never read as a path.
	sel := append(append([]string{}, fs.Args()...), idArgs...)
	nPos := fs.NArg()
	forcedID := func(i int) bool { return i >= nPos }
	if len(sel) == 0 {
		// Asking for help with nothing named is a request for help, not a
		// mistake: the probe stops here; a real run is a usage error.
		usageChecked()
		return usage("name what to remove: " + prog() + " rm <number|id|path>...  (list them with " + prog() + " review)")
	}
	for _, a := range sel {
		if strings.TrimSpace(a) == "" {
			return usage("an item to remove is blank; name a number, id or path")
		}
	}
	// --remember is for named paths only.
	if *remember {
		for i, a := range sel {
			if forcedID(i) || !pathOperand(a) {
				return usage("--remember works only with paths you name (not numbers or ids): " + a)
			}
		}
	}
	// Numbers belong to one listing: they need its snapshot id.
	for i, a := range sel {
		if isNumber(a) && *reviewID == "" && !forcedID(i) {
			return usage("numbers need the review they come from: add --review ID from the listing (" + prog() + " review prints \"review ID\"), e.g. " + prog() + " rm " + a + " --review ID")
		}
	}
	// A dependency folder named on the line (a path, or a number or id of
	// the review it comes from) without --reinstall-ok is refused here,
	// before recovery runs or anything is read for cleanup. Ones only
	// a scan can tell are refused after it, the same way.
	if *yes && !*reinstallOK && !(isTTY(stdout) && stdinTTY() && !*asJSON) {
		var refused []refusal
		snap, haveSnap := clean.Review{}, false
		if *reviewID != "" {
			snap, haveSnap = clean.LoadReview()
			haveSnap = haveSnap && snap.ID == *reviewID
		}
		for i, a := range sel {
			p := ""
			if explicitPath(a) && !forcedID(i) {
				// Resolved as the move resolves it. A path that
				// can't be followed, or a symlink (it moves as the link),
				// is refused or handled after the scan with its own reason.
				if rp, isLink, err := chosen.Resolve(a); err == nil && !isLink {
					p = rp
				}
			} else if haveSnap {
				for _, e := range snap.Items {
					if (isNumber(a) && strconv.Itoa(e.N) == a && !forcedID(i)) || e.ID == a {
						p = e.Path
					}
				}
			}
			// A place busboy always refuses (a top-level home folder, ~/.ssh
			// and the rest) is refused later with its own reason and exit
			// 1, never as a dependency folder --reinstall-ok could pass.
			if p != "" && deps.Is(p) && !alwaysRefusedPlace(p) {
				refused = append(refused, refusal{Arg: a, Path: p,
					Why: "dependency folder: removing it means a reinstall (" + deps.Reinstall(p) + " in " + shortHome(filepath.Dir(p)) + "). Add --reinstall-ok only if the user explicitly asked to remove it"})
			}
		}
		if len(refused) > 0 {
			usageFail()
			if !*asJSON {
				for _, r := range refused {
					fmt.Fprintf(stderr, "%s rm: refused %s: %s\n", prog(), r.Arg, r.Why)
				}
			}
			return jerr("dependency folders are removed only on purpose; pass --reinstall-ok with --yes. Nothing moved.", 2, refused)
		}
	}
	usageChecked()
	lang := i18n.Detect("")
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		if *asJSON {
			configFailKind(err) // the same kind as the text output's
			return failJSON(stdout, "busboy.rm.v1", "config error: "+err.Error(), 2)
		}
		printConfigErr(stderr, lang, *cfgPath, err)
		return 2
	}
	if code, stop := settingsGate(stdout, stderr, "rm", "busboy.rm.v1", *asJSON); stop {
		return code
	}
	if !*dryRun {
		if code, stop := protectionGate(stdout, stderr, "rm", "busboy.rm.v1", *asJSON); stop {
			return code
		}
	}
	recoverHolding(stderr, *asJSON) // only once the arguments and config are good
	last, haveLast := clean.LoadReview()
	if *reviewID != "" && (!haveLast || last.ID != *reviewID) {
		setFailKind(kindNotFound)
		return jerr("review "+*reviewID+" is stale; run "+prog()+" review again. Nothing moved.", 1, nil)
	}
	if *reviewID == "" {
		haveLast = false // ids without --review resolve only through the current scan
	}
	// The lock comes before the plan and stays through the prompt. A
	// run that can only show the plan needs no lock.
	if mayAct(*yes, *dryRun, *asJSON, stdout) {
		unlock, err := clean.Lock()
		if err != nil {
			failErr(err)
			return jerr(err.Error(), 1, nil)
		}
		defer unlock()
		// A newer listing published while this run waited for the lock
		// makes the numbers stale.
		if *reviewID != "" {
			if cur, ok := clean.LoadReview(); !ok || cur.ID != *reviewID {
				setFailKind(kindNotFound)
				return jerr("review "+*reviewID+" is stale; run "+prog()+" review again. Nothing moved.", 1, nil)
			}
		}
	}
	// An explicit path is scanned on demand with the same rules: a
	// worktree outside the usual roots is found through its own folder.
	scanRoots := splitRoots(*roots)
	var extra []string
	for i, a := range sel {
		if explicitPath(a) && !forcedID(i) {
			if p, _, err := chosen.Resolve(a); err == nil && isGitWorktreeDir(p) {
				extra = append(extra, filepath.Dir(p))
			}
		}
	}
	if len(extra) > 0 {
		if len(scanRoots) == 0 {
			scanRoots = append([]string{}, cfg.WorktreeRoots...)
			if len(scanRoots) == 0 {
				scanRoots = append([]string{}, worktrees.DefaultRoots...)
			}
		}
		scanRoots = append(scanRoots, extra...)
	}
	rep, err := scanReport(cfg, scanRoots, lang, *budget, *asJSON, stderr)
	if err != nil {
		failErr(err)
		return jerr(err.Error(), 1, nil)
	}
	if rep.Incomplete {
		// A partial scan moves nothing; it says what was missed.
		setFailKind(kindIncomplete)
		if jsonOut {
			return writeJSONCode(stdout, map[string]any{"schema": "busboy.rm.v1", "ok": false, "incomplete": true, "error": partialScanMsg + " Nothing moved.", "warnings": nonNil(rep.Warnings),
				"review": *reviewID, "refused": []refusal{}, "moved": []any{}, "skipped": []any{}}, 1)
		}
		return jerr(partialScanMsg+" Nothing moved.", 1, nil)
	}
	items := rep.Items
	byPath := core.LiveItemsByPath(items)
	stale := map[string][]core.Item{}
	scanIDs := map[string][]core.Item{}
	for _, it := range items {
		if it.Kind == "stale_registration" {
			stale[it.Path] = append(stale[it.Path], it)
		}
		scanIDs[it.ID] = append(scanIDs[it.ID], it)
	}
	isStale := func(e clean.ReviewEntry) bool {
		if e.Kind != "" {
			return e.Kind == "stale_registration"
		}
		// Older reviews saved no item kind. A stale registration's only
		// fingerprint field was HEAD. Never resolve one to a live folder.
		for _, it := range stale[e.Path] {
			if clean.SameFingerprint(e.Fingerprint, it.Fingerprint) {
				return true
			}
		}
		return false
	}
	byN := map[int]clean.ReviewEntry{}
	byID := map[string]clean.ReviewEntry{}
	if haveLast {
		for _, e := range last.Items {
			byN[e.N] = e
			byID[e.ID] = e
		}
	}
	// Current ids, for ids from an older review of an unchanged item.
	cur := clean.BuildReview(items)
	curID := map[string]clean.ReviewEntry{}
	for _, e := range cur.Items {
		curID[e.ID] = e
	}

	var refused []refusal
	var picked []core.Item
	depOptions := sync.OnceValue(func() worktrees.Options {
		var wo worktrees.Options
		if wd, err := os.Getwd(); err == nil {
			wo.SelfCwd = core.Canonical(wd)
		}
		wo.Procs, wo.ProcErr = procLister(core.RealRunner{}).List(context.Background())
		wo.Procs = core.SplitSelf(wo.Procs, os.Getpid(), os.Getppid(), wo.SelfCwd)
		return wo
	})
	seen := map[string]bool{}
	linkArg := map[string]bool{}
	chosenWarn := map[string][]string{}
	// lookupID finds a review item id: from the --review listing, the
	// current scan's review ids, or the scan's item ids.
	lookupID := func(a string) (path string, reviewed *clean.ReviewEntry, why string, found bool) {
		switch {
		case byID[a].ID != "":
			e := byID[a]
			return e.Path, &e, "", true
		case curID[a].ID != "":
			e := curID[a]
			return e.Path, &e, "", true
		case len(scanIDs[a]) > 0:
			matches := scanIDs[a]
			if len(matches) != 1 {
				return "", nil, "ambiguous scan id; run " + prog() + " review", true
			}
			it := matches[0]
			if it.Kind == "stale_registration" {
				e := clean.ReviewEntry{Kind: it.Kind}
				return it.Path, &e, "", true
			}
			return it.Path, nil, "", true
		}
		return "", nil, "", false
	}
	for i, a := range sel {
		var path string
		var reviewed *clean.ReviewEntry
		idPath, idReviewed, idWhy, isID := "", (*clean.ReviewEntry)(nil), "", false
		if !explicitPath(a) {
			idPath, idReviewed, idWhy, isID = lookupID(a)
		}
		switch {
		case forcedID(i):
			// --id: an id, never a path.
			if !isID {
				refused = append(refused, refusal{Arg: a, Why: "unknown id " + a + " (the item may have changed since " + prog() + " review); run " + prog() + " review again"})
				continue
			}
			if idWhy != "" {
				refused = append(refused, refusal{Arg: a, Why: idWhy})
				continue
			}
			path, reviewed = idPath, idReviewed
		case isNumber(a):
			n, _ := strconv.Atoi(a)
			e, ok := byN[n]
			if !ok {
				refused = append(refused, refusal{Arg: a, Why: "number " + a + " was not shown in review " + *reviewID + "; run " + prog() + " review"})
				continue
			}
			path, reviewed = e.Path, &e
		case isID:
			// A bare word that is an id and also names something here is
			// refused: picking either could move the wrong thing.
			if _, err := os.Lstat(a); err == nil {
				refused = append(refused, refusal{Arg: a, Why: ambiguousWhy(a)})
				continue
			}
			if idWhy != "" {
				refused = append(refused, refusal{Arg: a, Why: idWhy})
				continue
			}
			path, reviewed = idPath, idReviewed
		case looksLikeID(a) && !strings.ContainsAny(a, "/.~") && !lexists(a):
			refused = append(refused, refusal{Arg: a, Why: "unknown id " + a + " (the item may have changed since " + prog() + " review); run " + prog() + " review again"})
			continue
		default:
			if onExternal(a) {
				refused = append(refused, refusal{Arg: a, Why: "on another volume; " + comingLater})
				continue
			}
			// The one resolver every command uses: parents at their
			// real place, ".." after symlinks, a symlink operand kept as
			// the link, and "/" or "/." only for a real folder. A path that
			// can't be followed is refused, never guessed or cut back to
			// the link or file.
			rp, isLink, rerr := chosen.Resolve(a)
			if rerr != nil {
				refused = append(refused, refusal{Arg: a, Why: resolveWhy(a, rerr)})
				continue
			}
			path = rp
			if isLink {
				linkArg[path] = true
			}
		}
		if onExternal(path) {
			refused = append(refused, refusal{Arg: a, Path: path, Why: "on another volume; " + comingLater})
			continue
		}
		// $HOME and every folder directly inside it are always refused,
		// whatever rule matches them, including a dependency folder such as
		// ~/node_modules and with --reinstall-ok.
		if why := chosen.TopLevelRefusal(path, chosen.RealHome()); why != "" {
			refused = append(refused, refusal{Arg: a, Path: path, Why: why})
			continue
		}
		// Credentials, ~/.busboy and system data are refused on the real
		// path before any rule match, dependency fallback (--reinstall-ok)
		// or chosen fallback: a node_modules in ~/.ssh never moves.
		if why := chosen.SensitiveRefusal(path, chosen.RealHome()); why != "" {
			refused = append(refused, refusal{Arg: a, Path: path, Why: why})
			continue
		}
		if reviewed != nil && isStale(*reviewed) {
			refused = append(refused, refusal{Arg: a, Path: path, Why: "nothing on disk to move"})
			continue
		}
		if reviewed == nil && haveLast {
			for i := range last.Items {
				if last.Items[i].Path == path && !isStale(last.Items[i]) {
					reviewed = &last.Items[i]
					break
				}
			}
		}
		it, ok := byPath[path]
		if linkArg[path] {
			ok = false // a symlink the user named moves as the link
		}
		if !ok && !linkArg[path] {
			// A dependency folder no rule listed is a path named on
			// purpose: every reserved-folder refusal applies to it too.
			if fi, err := os.Lstat(path); err == nil && fi.IsDir() && deps.Is(path) && chosen.Refusal(path, chosen.RealHome()) == "" {
				it, ok = deps.Item(context.Background(), path, depOptions()), true
				byPath[path] = it
			}
		}
		if !ok && reviewed == nil && pathOperand(a) && len(stale[path]) == 0 {
			// A path no rule flagged, named on purpose.
			if _, err := os.Lstat(path); err == nil {
				cit, warns, why := chooseItem(path, linkArg[path], lang, depOptions)
				if why != "" {
					refused = append(refused, refusal{Arg: a, Path: path, Why: why})
					continue
				}
				it, ok = cit, true
				chosenWarn[path] = warns
			}
		}
		if !ok {
			// Never only "not in the scan results".
			why := shortHome(path) + " is not something " + prog() + " cleans (no matching rule). " + prog() + " paths lists what " + prog() + " cleans; " + prog() + " review lists what it found."
			if len(stale[path]) > 0 {
				why = "nothing on disk to move"
			} else if _, err := os.Lstat(path); os.IsNotExist(err) {
				why = shortHome(path) + " does not exist"
			}
			if reviewed != nil {
				why = "changed since " + prog() + " review (" + why + "); run " + prog() + " review again"
			}
			refused = append(refused, refusal{Arg: a, Path: path, Why: why})
			continue
		}
		if reviewed != nil && reviewed.Ino != 0 {
			// The same path must still be the same filesystem object.
			if dev, ino, ok := clean.Identity(path); !ok || dev != reviewed.Dev || ino != reviewed.Ino {
				refused = append(refused, refusal{Arg: a, Path: path, Why: "replaced since " + prog() + " review (another folder at the same path); run " + prog() + " review again"})
				continue
			}
		}
		if reviewed != nil && ((reviewed.ItemID != "" && reviewed.ItemID != it.ID) || !clean.SameFingerprint(reviewed.Fingerprint, it.Fingerprint)) {
			refused = append(refused, refusal{Arg: a, Path: path, Why: "changed since " + prog() + " review; run " + prog() + " review again"})
			continue
		}
		if it.NestedIn != "" {
			refused = append(refused, refusal{Arg: a, Path: path, Why: "inside " + it.NestedIn + "; remove that instead"})
			continue
		}
		if it.Verdict != core.Removable && it.Verdict != core.Review {
			why := "tier is " + clean.Tier(it.Verdict) + "; busboy never removes these"
			if it.Category == deps.Category {
				for _, r := range it.Reasons {
					if r.Code == core.ProjectInUse || r.Code == core.LiveSession || r.Code == core.SelfCwd ||
						(r.Code == core.ProbeFailed && r.Args["what"] == "processes") {
						why = i18n.Reason(lang, r.Code, r.Args)
						break
					}
				}
			}
			refused = append(refused, refusal{Arg: a, Path: path, Why: why})
			continue
		}
		if !seen[path] {
			seen[path] = true
			picked = append(picked, it)
		}
	}
	// Protection: refuse protected items even with --yes. Only a human at a
	// real terminal can override, by typing each path.
	checker := newChecker()
	var keep []core.Item
	overridden := overrides{}
	for _, it := range picked {
		pr := checker.Check(it)
		if pr == nil {
			keep = append(keep, it)
			continue
		}
		if !*override {
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path, Why: "protected: " + pr.Why + "; busboy won't remove it"})
			continue
		}
		if *dryRun {
			// A dry run never asks for an override.
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path, Why: "protected: " + pr.Why + "; a dry run never asks for an override (run without --dry-run at a terminal to override)"})
			continue
		}
		if *asJSON || !overrideAllowed(stdout, *override) {
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path, Why: "protected: " + pr.Why + "; --override-protection only works for a person at a terminal"})
			continue
		}
		if ok, err := overridden.ask(stdout, it); err != nil {
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path, Why: "protected: " + pr.Why + "; not overridden: " + err.Error()})
			continue
		} else if ok {
			keep = append(keep, it)
		} else {
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path, Why: "protected: " + pr.Why + "; the path wasn't typed, so it stays"})
		}
	}
	picked = keep
	if len(refused) > 0 {
		if !*asJSON {
			for _, r := range refused {
				fmt.Fprintf(stderr, "%s rm: refused %s: %s\n", prog(), r.Arg, r.Why)
			}
		}
		return jerr(fmt.Sprintf("%d of %d refused; nothing moved", len(refused), len(sel)), 1, refused)
	}

	// Dependency folders: only on purpose. Outside a terminal, or with --json,
	// --yes also needs --reinstall-ok so an agent has to state the intent.
	var depItems []core.Item
	for _, it := range picked {
		if deps.Is(it.Path) {
			depItems = append(depItems, it)
		}
	}
	interactive := isTTY(stdout) && stdinTTY() && !*asJSON
	if len(depItems) > 0 && *yes && !*reinstallOK && !interactive {
		for _, it := range depItems {
			refused = append(refused, refusal{Arg: shortHome(it.Path), Path: it.Path,
				Why: "dependency folder: removing it means a reinstall (" + deps.Reinstall(it.Path) + " in " + shortHome(filepath.Dir(it.Path)) + "). Add --reinstall-ok only if the user explicitly asked to remove it"})
		}
		if !*asJSON {
			for _, r := range refused {
				fmt.Fprintf(stderr, "%s rm: refused %s: %s\n", prog(), r.Arg, r.Why)
			}
		}
		return jerr("dependency folders are removed only on purpose; pass --reinstall-ok with --yes. Nothing moved.", 2, refused)
	}

	pp := pal{fancy(stdout)}
	width := termWidth(stdout)
	if width < 60 {
		width = 100
	}
	var total int64
	for _, it := range picked {
		total += it.SizeBytes
	}
	planJSON := []map[string]any{}
	for _, it := range picked {
		m := map[string]any{"id": clean.ReviewID(it.Path, it.Fingerprint), "path": it.Path, "tier": clean.Tier(it.Verdict), "size_bytes": it.SizeBytes, "reason": reasonOf(it)}
		if deps.Is(it.Path) && !chosen.Is(it) {
			m["tier"] = "reinstall"
			m["reinstall"] = deps.Reinstall(it.Path)
		}
		if it.Kind == chosen.Kind {
			m["chosen"] = true
			m["note"] = "busboy didn't flag this; you are choosing it"
			m["warnings"] = nonNil(chosenWarn[it.Path])
		}
		planJSON = append(planJSON, m)
	}
	if !*asJSON {
		fmt.Fprintln(stdout, pp.c(cBold, pp.em("🧹")+fmt.Sprintf("%s rm · %d %s · %s", prog(), len(picked), plural(len(picked), "item"), i18n.Size(lang, total))))
		fmt.Fprintln(stdout)
		for _, it := range picked {
			if it.Kind == chosen.Kind {
				// The user is choosing something busboy didn't flag.
				fmt.Fprintf(stdout, "  %s (%s): busboy didn't flag this; you are choosing it.\n", shortHome(it.Path), i18n.Size(lang, it.SizeBytes))
				for _, w := range chosenWarn[it.Path] {
					fmt.Fprintln(stdout, pp.c(cAmber, "             └ "+w))
				}
				continue
			}
			tier := clean.Tier(it.Verdict)
			if deps.Is(it.Path) {
				tier = "reinstall"
			}
			col := cGreen
			if tier == "reinstall" {
				col = cAmber
			}
			if tier == "review" {
				col = cAmber
			}
			fmt.Fprintf(stdout, "  %s  %s  %s  %s\n", pp.c(cDim, clean.ReviewID(it.Path, it.Fingerprint)), pp.c(cBold, fmt.Sprintf("%9s", i18n.Size(lang, it.SizeBytes))),
				output.PlanPath(shortHome(it.Path)), pp.c(col, tier))
			if r := reasonOf(it); r != "" && !deps.Is(it.Path) {
				fmt.Fprintln(stdout, pp.c(cDim, "             └ "+output.TruncMiddle(r, width-16)))
			}
			if deps.Is(it.Path) {
				fmt.Fprintln(stdout, pp.c(cAmber, "             └ Reinstall needed (on purpose only): to get it back, run \""+deps.Reinstall(it.Path)+"\" in "+shortHome(filepath.Dir(it.Path))))
				fmt.Fprintln(stdout, pp.c(cDim, "             └ While it's in holding, "+prog()+" undo puts it back instantly with no reinstall."))
			}
		}
		fmt.Fprintln(stdout)
	}
	if *dryRun || !*yes && !canConfirm(*asJSON, stdout) {
		if !*dryRun && !*yes {
			// Nobody can answer: refuse after showing the plan.
			usageFail()
			if *asJSON {
				return writeJSONCode(stdout, map[string]any{"schema": "busboy.rm.v1", "ok": false, "error": notConfirmedMsg, "dry_run": false, "review": *reviewID,
					"items": planJSON, "bytes": total, "moved": []any{}, "skipped": []any{}, "refused": []refusal{}}, 2)
			}
			fmt.Fprintln(stderr, prog()+" rm: "+notConfirmedMsg)
			return 2
		}
		wouldRemember := []string{}
		if *remember {
			for _, it := range picked {
				if it.Kind == chosen.Kind {
					wouldRemember = append(wouldRemember, it.Path)
				}
			}
		}
		if *asJSON {
			m := map[string]any{"schema": "busboy.rm.v1", "ok": true, "dry_run": true, "review": *reviewID, "items": planJSON, "bytes": total, "moved": []any{}, "skipped": []any{}, "refused": []refusal{}}
			if *remember {
				m["would_remember"] = wouldRemember
			}
			return writeJSON(stdout, m)
		}
		for _, p := range wouldRemember {
			fmt.Fprintln(stdout, pp.c(cDim, "Would remember "+shortHome(p)+" in ~/.busboy/remembered.yaml (a dry run writes nothing)."))
		}
		fmt.Fprintln(stdout, pp.c(cDim, "Dry run: nothing moved. Add --yes to move these to ~/.busboy/holding (undo with "+prog()+" undo)."))
		return 0
	}
	if !*yes {
		q := fmt.Sprintf("Move %d %s (%s) to the holding folder? [y/N] ", len(picked), plural(len(picked), "item"), i18n.Size(lang, total))
		if !ask(promptTo(*asJSON, stdout, stderr), q) {
			if *asJSON {
				return writeJSON(stdout, map[string]any{"schema": "busboy.rm.v1", "ok": true, "dry_run": false, "declined": true, "review": *reviewID, "items": planJSON, "bytes": total, "moved": []any{}, "skipped": []any{}, "refused": []refusal{}})
			}
			fmt.Fprintln(stdout, "Nothing moved.")
			return 0
		}
	}
	res, err := movePicked(picked, cfg, lang, stderr, *asJSON, overridden, true, *reviewID) // the lock is held since the plan
	batch := ""
	if res.Batch != nil {
		batch = res.Batch.ID
	}
	code := 0
	if err != nil || len(res.Skipped) > 0 {
		code = 1
	}
	// --remember: only chosen items that moved, only after the move.
	var remembered, already []config.Remembered
	var remErr error
	if *remember {
		var paths []config.Remembered
		for _, e := range res.Moved {
			if !e.Chosen {
				continue
			}
			r := config.Remembered{Path: e.Orig, Match: config.MatchExact}
			if !*yes && !*asJSON && isTTY(stdout) && stdinTTY() {
				pat := rememberPattern(e.Orig)
				fmt.Fprintf(stdout, "Remember this exact path [1], everything named %s next to it (%s) [2], or don't remember [Enter]? ", filepath.Base(e.Orig), shortHome(pat))
				line, _ := bufio.NewReader(stdin).ReadString('\n')
				switch strings.TrimSpace(line) {
				case "1":
				case "2":
					r = config.Remembered{Path: pat, Match: config.MatchName}
				default:
					continue
				}
			}
			paths = append(paths, r)
		}
		if len(paths) > 0 {
			remErr = clean.WithStateLock(func() error {
				var err error
				remembered, already, err = config.AddRemembered(paths, version, time.Now())
				return err
			})
			if remErr != nil {
				code = 1
				remErr = fmt.Errorf("moved, but could not save %s: %w", config.RememberedPath(), remErr)
			}
		}
	}
	if *asJSON {
		moved := res.Moved
		if moved == nil {
			moved = []clean.Entry{}
		}
		skipped := []map[string]any{}
		for _, s := range res.Skipped {
			skipped = append(skipped, map[string]any{"path": s.Item.Path, "why": s.Why})
		}
		m := map[string]any{"schema": "busboy.rm.v1", "ok": code == 0, "dry_run": false, "review": *reviewID, "batch": batch, "moved": moved, "skipped": skipped, "refused": []refusal{}, "bytes": res.Bytes, "undo": prog() + " undo"}
		if *remember {
			if remembered == nil {
				remembered = []config.Remembered{}
			}
			m["remembered"] = remembered
			if len(already) > 0 {
				m["already_remembered"] = already
			}
		}
		switch {
		case err != nil:
			m["error"] = err.Error()
		case remErr != nil:
			m["error"] = remErr.Error()
		case len(res.Skipped) > 0:
			// A skip-only result still says what went wrong.
			m["error"] = fmt.Sprintf("%d of %d %s skipped (changed or protected since the plan); see skipped", len(res.Skipped), len(picked), plural(len(picked), "item"))
		}
		writeJSON(stdout, m)
		return code
	}
	printCleanResult(stdout, res, lang, fancy(stdout))
	for _, e := range res.Moved {
		if e.Chosen {
			fmt.Fprintln(stdout, "  "+shortHome(e.Orig)+": chosen by you (busboy didn't flag it); "+prog()+" undo puts it back.")
		}
	}
	for _, r := range remembered {
		fmt.Fprintln(stdout, "Remembered "+shortHome(r.Path)+" in ~/.busboy/remembered.yaml: later scans list it as a review item.")
	}
	for _, r := range already {
		fmt.Fprintln(stdout, shortHome(r.Path)+" is already remembered; nothing changed.")
	}
	if err != nil {
		fmt.Fprintln(stderr, prog()+" rm:", err)
	}
	if remErr != nil {
		fmt.Fprintln(stderr, prog()+" rm:", remErr)
	}
	return code
}

func isNumber(s string) bool {
	if s == "" || len(s) > 6 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func looksLikeID(s string) bool {
	if len(s) < 8 || len(s) > 11 {
		return false
	}
	for i, c := range s {
		if i >= 8 {
			if c == '-' || c >= '0' && c <= '9' {
				continue
			}
			return false
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// movePicked moves exactly these items through the clean engine, which
// re-checks each fingerprint right before its move. Review items are allowed
// because they were named.
// movePicked moves the picked items; locked says the caller already holds
// the holding lock.
func movePicked(picked []core.Item, cfg *config.Config, lang string, stderr io.Writer, quiet bool, overridden overrides, locked bool, review ...string) (clean.Result, error) {
	r := core.RealRunner{}
	spOut := stderr
	if quiet {
		spOut = io.Discard
	}
	runAfterPlanHook()
	sp := startSpinner(spOut, "🧹 Moving…")
	var named []string
	for _, it := range picked {
		named = append(named, it.Path)
	}
	res, err := clean.Execute(context.Background(), clean.Plan{Items: picked}, clean.Options{
		Config: cfg, Lang: lang, WT: worktrees.Options{Runner: r, GH: ghFor(r), RecentDays: wtRecentDays()}, Procs: procLister(r),
		IncludeReview: true, Named: named,
		Progress:     func(s string) { sp.set("🧹 " + shortHome(s)) },
		ProtectedNow: protectedNow(overridden, review...),
		Locked:       locked,
	})
	sp.end()
	return res, err
}

// ---------- quick ----------

func runQuick(args []string, stdout, stderr io.Writer) int {
	const schema = "busboy.quick.v1"
	fs := newFlags("quick", stderr)
	yes := fs.Bool("yes", false, "move without asking")
	dryRun := fs.Bool("dry-run", false, "only show the plan")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, schema) {
		return 2
	}
	if !noPositionals(fs, stdout, schema, *asJSON) {
		return 2
	}
	if *dryRun && *yes {
		msg := "--dry-run and --yes can't be used together"
		return usageJSONErr(stdout, stderr, "quick", schema, *asJSON, msg, msg)
	}
	usageChecked()
	lang := i18n.Detect("")
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return configJSONErr(stdout, stderr, schema, *asJSON, lang, *cfgPath, err)
	}
	if code, stop := settingsGate(stdout, stderr, "quick", "busboy.quick.v1", *asJSON); stop {
		return code
	}
	if !*dryRun {
		if code, stop := protectionGate(stdout, stderr, "quick", "busboy.quick.v1", *asJSON); stop {
			return code
		}
	}
	recoverHolding(stderr, *asJSON) // only once the arguments and config are good
	text := stdout
	if *asJSON {
		text = io.Discard
	}
	// Never deletes: with auto_empty_expired on, only a reminder.
	reminder := remindExpired(text, false)
	obj := map[string]any{"schema": schema, "ok": true, "dry_run": *dryRun, "skipped": []clean.Skip{}, "bytes": int64(0),
		"expired_reminder": reminder, "partial": false, "recovered": recoveredList()}
	fail := func(msg string, code int) int {
		if *asJSON {
			obj["ok"], obj["error"] = false, msg
			return writeJSONCode(stdout, obj, code)
		}
		fmt.Fprintln(stderr, prog()+" quick: "+msg)
		return code
	}
	// The lock comes before the plan and stays through the prompt. A
	// run that can only show the plan needs no lock.
	if mayAct(*yes, *dryRun, *asJSON, stdout) {
		unlock, err := clean.Lock()
		if err != nil {
			failErr(err)
			return fail(err.Error(), 1)
		}
		defer unlock()
	}
	rep, err := scanReport(cfg, splitRoots(*roots), lang, 90*time.Second, *asJSON, stderr)
	if err != nil {
		failErr(err)
		return fail(err.Error(), 1)
	}
	prot := newChecker().Apply(rep.Items)
	var allowed []core.Item
	var held []clean.Skip
	for _, it := range rep.Items {
		if pr, ok := prot[it.Path]; ok && it.Kind != "stale_registration" {
			if it.NestedIn == "" && it.Verdict == core.Removable {
				held = append(held, clean.Skip{Item: it, Why: heldBackText(pr.Why)})
			}
			continue
		}
		allowed = append(allowed, it)
	}
	// Safe tier only: temp folders and app caches are review items and never
	// in this plan.
	plan, _ := clean.MakePlan(allowed, clean.PlanOptions{})
	plan.Skipped = append(plan.Skipped, held...)
	obj["plan"] = plan
	printPlan(text, plan, lang, fancy(stdout), termWidth(stdout))
	pp := pal{fancy(stdout)}
	if rep.Incomplete {
		// A partial scan moves nothing.
		setFailKind(kindIncomplete)
		obj["partial"] = true
		obj["incomplete"] = true
		obj["warnings"] = nonNil(rep.Warnings)
		fmt.Fprintln(text, partialScanMsg+" Nothing moved.")
		return fail(partialScanMsg+" Nothing moved.", 1)
	}
	nothingSafe := func() int {
		fmt.Fprintln(text, "Nothing safe to clean right now. "+prog()+" review shows everything else.")
		if *asJSON {
			return writeJSON(stdout, obj)
		}
		return 0
	}
	if *dryRun {
		if len(plan.Items) == 0 {
			return nothingSafe()
		}
		fmt.Fprintln(text, pp.c(cDim, "Dry run: nothing moved."))
		if *asJSON {
			return writeJSON(stdout, obj)
		}
		return 0
	}
	// No --yes and nobody to answer: refuse after the plan, even an empty
	// one.
	if !*yes && !canConfirm(*asJSON, stdout) {
		usageFail()
		if len(plan.Items) == 0 {
			fmt.Fprintln(text, "Nothing safe to clean right now.")
		}
		return fail(notConfirmedMsg, 2)
	}
	if len(plan.Items) == 0 {
		return nothingSafe()
	}
	if !*yes {
		if !ask(promptTo(*asJSON, stdout, stderr), fmt.Sprintf("Move these %d safe %s (%s) to holding? [y/N] ", len(plan.Items), plural(len(plan.Items), "item"), i18n.Size(lang, plan.Bytes))) {
			if *asJSON {
				obj["declined"] = true
				return writeJSON(stdout, obj)
			}
			fmt.Fprintln(stdout, "Nothing moved.")
			return 0
		}
	}
	res, err := movePickedRemovable(plan, cfg, lang, stderr, true)
	code := 0
	if err != nil || len(res.Skipped) > 0 {
		code = 1
	}
	if *asJSON {
		delete(obj, "plan")
		obj["moved"], obj["skipped"], obj["bytes"] = nonNilEntries(res.Moved), nonNilSkips(res.Skipped), res.Bytes
		if res.Batch != nil {
			obj["batch"] = res.Batch.ID
			obj["undo"] = prog() + " undo " + res.Batch.ID
		}
		obj["ok"] = code == 0
		if err != nil {
			failErr(err)
			obj["error"] = err.Error()
		} else if code != 0 {
			obj["error"] = fmt.Sprintf("%d %s skipped", len(res.Skipped), plural(len(res.Skipped), "item"))
		}
		return writeJSONCode(stdout, obj, code)
	}
	printCleanResult(stdout, res, lang, fancy(stdout))
	if err != nil {
		fmt.Fprintln(stderr, prog()+" quick:", err)
	}
	return code
}

func nonNilEntries(es []clean.Entry) []clean.Entry {
	if es == nil {
		return []clean.Entry{}
	}
	return es
}

func nonNilSkips(ss []clean.Skip) []clean.Skip {
	if ss == nil {
		return []clean.Skip{}
	}
	return ss
}

// movePickedRemovable moves the plan; locked says the caller already holds
// the holding lock.
func movePickedRemovable(plan clean.Plan, cfg *config.Config, lang string, stderr io.Writer, locked bool) (clean.Result, error) {
	r := core.RealRunner{}
	runAfterPlanHook()
	sp := startSpinner(stderr, "🧹 Moving…")
	res, err := clean.Execute(context.Background(), plan, clean.Options{
		Config: cfg, Lang: lang, WT: worktrees.Options{Runner: r, GH: ghFor(r), RecentDays: wtRecentDays()}, Procs: procLister(r),
		Progress:     func(s string) { sp.set("🧹 " + shortHome(s)) },
		ProtectedNow: protectedNow(nil),
		Locked:       locked,
	})
	sp.end()
	return res, err
}

// ---------- undo ----------

func runUndo(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("undo", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	only := fs.String("batch", "", "undo this batch instead of the newest (used by the live map)")
	if !parseCmd(fs, args, stdout, "busboy.undo.v1") {
		return 2
	}
	// "undo <batch>" is "undo --batch <batch>": one batch, never ignored.
	if !maxPositionals(fs, 1, stdout, "busboy.undo.v1", *asJSON) {
		return 2
	}
	usage := func(msg string) int {
		return usageJSONErr(stdout, stderr, "undo", "busboy.undo.v1", *asJSON, msg, msg)
	}
	batchGiven := false
	fs.Visit(func(f *flag.Flag) { batchGiven = batchGiven || f.Name == "batch" })
	if fs.NArg() == 1 {
		if batchGiven && *only != fs.Arg(0) {
			return usage("give the batch once: " + prog() + " undo <batch> or " + prog() + " undo --batch <batch>")
		}
		*only, batchGiven = fs.Arg(0), true
	}
	// A batch named is checked before anything runs: "undo ''" or a typo
	// never puts back the newest batch instead.
	if batchGiven && !clean.ValidBatchID(*only) {
		return usage(fmt.Sprintf("%q is not a batch id (they look like 20260105T100000Z; %s status lists them)", *only, prog()))
	}
	usageChecked()
	recoverHolding(stderr, *asJSON)
	// The newest batch is picked under the holding lock. undo never
	// asks and never overwrites.
	res, err := clean.RestoreRun(context.Background(), core.RealRunner{}, clean.RestoreOptions{Target: *only, BatchOnly: true})
	if errors.Is(err, clean.ErrNothingHeld) {
		err = errors.New("holding is empty; nothing to undo")
	}
	batch := res.Batch
	kept := res.Kept()
	lost := res.DisplacedN()
	recErr := res.RecordErrors()
	restoredN := len(res.Items) - kept - lost
	code := 0
	if err != nil || kept > 0 || lost > 0 || recErr > 0 {
		code = 1
	}
	recMsg := fmt.Sprintf("undid batch %s, but the batch record could not be updated for %d %s; the next busboy run fixes it", batch, recErr, plural(recErr, "item"))
	if *asJSON {
		restored, failed, records := []clean.Entry{}, []map[string]any{}, []map[string]any{}
		for _, r := range res.Items {
			if r.Displaced != "" {
				failed = append(failed, map[string]any{"path": r.Entry.Orig, "held": r.Entry.Held, "why": r.Err, "displaced": r.Displaced, "in_holding": false})
			} else if r.Err != "" {
				failed = append(failed, map[string]any{"path": r.Entry.Orig, "held": r.Entry.Held, "why": r.Err, "in_holding": true})
			} else {
				restored = append(restored, r.Entry)
				if r.RecordErr != "" {
					records = append(records, map[string]any{"path": r.Entry.Orig, "why": r.RecordErr})
				}
			}
		}
		m := map[string]any{"schema": "busboy.undo.v1", "ok": code == 0, "batch": batch, "restored": restored, "failed": failed, "record_errors": records, "recovered": recoveredList()}
		if err != nil {
			failErr(err)
			m["error"] = err.Error()
		} else if kept > 0 || lost > 0 {
			m["error"] = partlyUndid(batch, restoredN, kept, lost)
		} else if recErr > 0 {
			setFailKind(kindOther)
			m["error"] = recMsg
		}
		writeJSON(stdout, m)
		return code
	}
	if err != nil {
		failErr(err)
		fmt.Fprintln(stderr, prog()+" undo:", err)
		return 1
	}
	pp := pal{fancy(stdout)}
	printRestored(stdout, pp, res.Items)
	if kept > 0 || lost > 0 {
		fmt.Fprintln(stdout, partlyUndid(batch, restoredN, kept, lost)+".")
		return 1
	}
	fmt.Fprintln(stdout, pp.c(cDim, "Undid batch "+batch+"."))
	if recErr > 0 {
		setFailKind(kindOther)
		fmt.Fprintln(stderr, prog()+" undo: "+recMsg)
		return 1
	}
	return 0
}

// printRestored prints one line per item restore or undo tried.
func printRestored(stdout io.Writer, pp pal, items []clean.Restored) {
	for _, r := range items {
		if r.Displaced != "" {
			fmt.Fprintf(stdout, "%s %s  %s\n", pp.c(cRed, "not restored and not in holding"), shortHome(r.Entry.Orig), pp.c(cDim, r.Err))
			continue
		}
		if r.Err != "" {
			fmt.Fprintf(stdout, "%s %s  %s\n", pp.c(cRed, "kept in holding"), shortHome(r.Entry.Orig), pp.c(cDim, r.Err))
			continue
		}
		fmt.Fprintf(stdout, "%s %s\n", pp.c(cGreen, pp.em("↩️")+"restored"), shortHome(r.Entry.Orig))
		if r.RecordErr != "" {
			fmt.Fprintln(stdout, pp.c(cAmber, "  └ "+r.RecordErr))
		}
	}
}

// recoveredList is what crash recovery fixed in this run, never null.
func recoveredList() []clean.Recovery {
	if lastRecovered == nil {
		return []clean.Recovery{}
	}
	return lastRecovered
}

func sessionListJSON() []map[string]any {
	out := []map[string]any{}
	for _, s := range session.List() {
		out = append(out, map[string]any{"project": s.Project, "label": s.Label, "started": s.Started})
	}
	return out
}

// diskLikeDF returns the free space df and diskutil report (plain free blocks)
// and the purgeable part that macOS adds on top for "available".
func diskLikeDF(fr space.Result) (plain, purgeable int64) {
	plain = fr.Plain
	if fr.Available > fr.Plain {
		purgeable = fr.Available - fr.Plain
	}
	return plain, purgeable
}

// diskFreeText shows free space the way df does, and names the purgeable
// space separately when macOS counts it as available.
func diskFreeText(lang string, fr space.Result) string {
	plain, purgeable := diskLikeDF(fr)
	s := fmt.Sprintf("%s of %s", i18n.Size(lang, plain), i18n.Size(lang, fr.Total))
	if purgeable > 0 {
		s += fmt.Sprintf(" · plus %s purgeable (macOS can free it; %s available in all)", i18n.Size(lang, purgeable), i18n.Size(lang, fr.Available))
	}
	return s
}

// blockReasonOf is the first reason that keeps an item (a block), if any.
// It is a review line in text and JSON alike, which both cut a long list
// of reasons short: the "+N more" points to see (scan's JSON, with the
// review's own scan flags), which has them all.
func blockReasonOf(it core.Item, see string) string {
	for _, r := range it.Reasons {
		if r.Severity == core.Block && r.Message != "" {
			return output.WhySee(it, see) // most important block first (unsaved work before .env notes)
		}
	}
	return ""
}

// swapJSON is bb now's swap block: information only, never offered for cleanup.
func swapJSON(ok bool, sw space.Swap) any {
	if !ok {
		return nil
	}
	return map[string]any{"used_bytes": sw.Used, "total_bytes": sw.Total, "info_only": true, "note": storage.SwapNote}
}

// resolveWhy says why an rm path operand could not be followed to a real
// location: nothing is guessed, so the path is refused.
func resolveWhy(arg string, err error) string { return core.PathWhy(arg, err) }

// chooseItem makes a "chosen by you" item of a path no rule flagged, or says why it is refused. The warnings are
// printed with the plan.
func chooseItem(path string, isLink bool, lang string, wo func() worktrees.Options) (core.Item, []string, string) {
	home := chosen.RealHome()
	if why := chosen.Refusal(path, home); why != "" {
		if home != "" && !core.WithinFold(path, home) {
			why = shortHome(path) + " is not something " + prog() + " cleans (no matching rule), and it is outside your home folder, where " + prog() + " moves only what its rules flag. " + prog() + " paths lists what " + prog() + " cleans; " + prog() + " review lists what it found."
		}
		return core.Item{}, nil, why
	}
	if d1, err1 := clean.DevOf(path); err1 != nil {
		return core.Item{}, nil, shortHome(path) + " can't be read: " + err1.Error()
	} else if d2, err2 := clean.DevOf(home); err2 != nil || d1 != d2 {
		return core.Item{}, nil, shortHome(path) + " is on another volume than your home folder; busboy never moves it"
	}
	var warns []string
	if isLink {
		warns = append(warns, "it is a symlink: busboy moves the link itself, not what it points to")
	}
	ctx := context.Background()
	if !isLink {
		g := core.Git{R: core.RealRunner{}}
		for _, repo := range chosen.GitRepos(ctx, path) {
			unique, uerr := g.UniqueCommits(ctx, repo, "HEAD")
			status, serr := g.Raw(ctx, repo, "status", "--porcelain")
			what := "this is a git repository"
			if repo != path {
				what = "it holds a git repository (" + shortHome(repo) + ")"
			}
			if uerr != nil && serr != nil {
				warns = append(warns, what+"; busboy saves any unpushed commits and uncommitted changes to ~/.busboy/rescue/<batch> before moving it")
			} else if len(unique) > 0 || strings.TrimSpace(status) != "" {
				warns = append(warns, what+" with uncommitted or unpushed work; busboy saves a rescue bundle or patch to ~/.busboy/rescue/<batch> before moving it")
			} else {
				warns = append(warns, what)
			}
		}
	}
	if chosen.InLibrary(path, home) {
		warns = append(warns, "app data: the app may lose settings or download it again")
	}
	it := chosen.Item(ctx, path, wo())
	if r, blocked := chosen.BlockReason(it); blocked {
		return core.Item{}, nil, shortHome(path) + ": " + i18n.Reason(lang, r.Code, r.Args) + "; busboy won't move it"
	}
	return it, warns, ""
}

// rememberPattern is the "everything named NAME next to it" choice: the same
// name in every folder beside the chosen item's folder. Only the *
// stands for any folder; NAME is matched literally (config.MatchName).
func rememberPattern(path string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(path)), "*", filepath.Base(path))
}

// partlyUndid is undo's summary when not every item came back: an
// item that left holding and could not go back is never counted as kept.
func partlyUndid(batch string, restored, kept, lost int) string {
	msg := fmt.Sprintf("Partly undid batch %s: %d restored, %d kept", batch, restored, kept)
	if lost > 0 {
		msg += fmt.Sprintf(", %d neither restored nor in holding (see above)", lost)
	}
	return msg
}
