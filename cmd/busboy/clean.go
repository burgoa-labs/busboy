package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/chosen"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/session"
	"github.com/burgoa-labs/busboy/internal/stats"
)

// stdin is swappable for tests.
var stdin io.Reader = os.Stdin

// stdinTTY reports whether we can ask a y/N question.
var stdinTTY = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

type pal struct{ on bool }

func (p pal) c(code, s string) string {
	if !p.on {
		return s
	}
	return code + s + "\x1b[0m"
}
func (p pal) em(e string) string {
	if !p.on {
		return ""
	}
	return e + " "
}

const (
	cGreen = "\x1b[38;5;78m"
	cAmber = "\x1b[38;5;214m"
	cRed   = "\x1b[38;5;203m"
	cBold  = "\x1b[1m"
	cDim   = "\x1b[2m"
	cCyan  = "\x1b[36m"
)

func reasonOf(it core.Item) string {
	for _, sev := range []core.Severity{core.Proof, core.Warn} {
		for _, r := range it.Reasons {
			if r.Severity == sev && r.Message != "" {
				return r.Message
			}
		}
	}
	return ""
}

func ask(w io.Writer, q string) bool {
	fmt.Fprint(w, q)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

// printPlan shows what clean would move, grouped like scan.
func printPlan(w io.Writer, p clean.Plan, lang string, color bool, width int) {
	if width < 60 {
		width = 100
	}
	pp := pal{color}
	fmt.Fprintln(w, pp.c(cBold, pp.em("🧹")+fmt.Sprintf("busboy clean · plan · %d items · %s", len(p.Items), i18n.Size(lang, p.Bytes))))
	fmt.Fprintln(w)
	groups := map[core.Verdict][]core.Item{}
	for _, it := range p.Items {
		groups[it.Verdict] = append(groups[it.Verdict], it)
	}
	for _, g := range []struct {
		v     core.Verdict
		emoji string
		title string
		col   string
	}{{core.Removable, "🧹", "Safe to clear", cGreen}, {core.Review, "👀", "Review (you opted in)", cAmber}} {
		items := groups[g.v]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].SizeBytes > items[j].SizeBytes })
		var sum int64
		for _, it := range items {
			sum += it.SizeBytes
		}
		fmt.Fprintln(w, pp.c(cBold+g.col, pp.em(g.emoji)+fmt.Sprintf("%s · %d · %s", g.title, len(items), i18n.Size(lang, sum))))
		for _, it := range items {
			label := ""
			if it.Label != "" {
				label = " · " + it.Label
			} else if it.Kind == "worktree" && it.Branch != "" {
				label = " · worktree " + it.Branch
			} else if it.Kind != "" {
				label = " · " + strings.ReplaceAll(it.Kind, "_", " ")
			}
			pw := width - 14 - len([]rune(label))
			if pw < 20 {
				pw, label = width-14, ""
			}
			fmt.Fprintf(w, "  %s  %s%s\n", pp.c(cBold, fmt.Sprintf("%9s", i18n.Size(lang, it.SizeBytes))), output.PlanPath(shortHome(it.Path)), pp.c(cDim, label))
			if r := reasonOf(it); r != "" {
				fmt.Fprintln(w, pp.c(cDim, "             └ "+output.TruncMiddle(r, width-16)))
			}
		}
		fmt.Fprintln(w)
	}
	if len(p.Skipped) > 0 {
		fmt.Fprintln(w, pp.c(cBold+cRed, pp.em("🔒")+fmt.Sprintf("Not cleaning · %d", len(p.Skipped))))
		for _, s := range p.Skipped {
			fmt.Fprintf(w, "  %s  %s\n", output.PlanPath(shortHome(s.Item.Path)), pp.c(cDim, s.Why))
		}
		fmt.Fprintln(w)
	}
}

func runClean(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("clean", stderr)
	yes := fs.Bool("yes", false, "actually move the items (otherwise just show the plan)")
	inclReview := fs.Bool("include-review", false, "also move review items")
	dryRun := fs.Bool("dry-run", false, "only print the plan; never ask or move")
	override := fs.Bool("override-protection", false, "human at a terminal only: clean named protected items after typing each path")
	asJSON := fs.Bool("json", false, "machine-readable output")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	langFlag := fs.String("lang", "", "en or es")
	budget := fs.Duration("budget", 90*time.Second, "time budget")
	if !parseCmd(fs, args, stdout, "busboy.clean.v1") {
		return 2
	}
	if *dryRun && *yes {
		msg := "--dry-run and --yes can't be used together"
		return usageJSONErr(stdout, stderr, "clean", "busboy.clean.v1", *asJSON, msg, msg)
	}
	usageChecked()
	lang := i18n.Detect(*langFlag)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return configJSONErr(stdout, stderr, "busboy.clean.v1", *asJSON, lang, *cfgPath, err)
	}
	if code, stop := settingsGate(stdout, stderr, "clean", "busboy.clean.v1", *asJSON); stop {
		return code
	}
	if !*dryRun {
		if code, stop := protectionGate(stdout, stderr, "clean", "busboy.clean.v1", *asJSON); stop {
			return code
		}
	}
	recoverHolding(stderr, *asJSON) // only once the arguments and config are good
	// As typed; named holds them resolved (the suggested command uses those).
	args0 := fs.Args()
	named := make([]string, len(args0))
	spOut := stderr
	if *asJSON {
		spOut = io.Discard
	}
	failRun := func(msg string, code int, extra map[string]any) int {
		if *asJSON {
			m := map[string]any{"schema": "busboy.clean.v1", "ok": false, "dry_run": *dryRun, "error": msg, "recovered": recoveredList()}
			for k, v := range extra {
				m[k] = v
			}
			return writeJSONCode(stdout, m, code)
		}
		fmt.Fprintln(stderr, prog()+" clean: "+msg)
		return code
	}
	// A named path must be followed like the system follows it;
	// one that can't be (a missing folder or a file before "..", a symlink
	// loop, a folder that can't be read) is refused, never guessed
	// lexically.
	// Each is resolved once, by the resolver every command uses, and only
	// the resolved path is compared with items from here on.
	for i, n := range args0 {
		c, err := core.CanonicalStrict(n)
		if err != nil {
			setFailKind(kindNotFound)
			return failRun(resolveWhy(n, err)+". Nothing moved.", 1, nil)
		}
		// $HOME, the folders directly inside it, credentials, ~/.busboy and
		// system data are never moved as a named path, whatever rule
		// matches them, checked on the real path before the scan.
		if why := chosen.TopLevelRefusal(c, chosen.RealHome()); why != "" {
			return failRun(why+". Nothing moved.", 1, nil)
		}
		if why := chosen.SensitiveRefusal(c, chosen.RealHome()); why != "" {
			return failRun(why+". Nothing moved.", 1, nil)
		}
		named[i] = c
	}
	isNamed := func(p string) bool {
		for _, n := range named {
			if n == p {
				return true
			}
		}
		return false
	}
	// The lock comes before the plan and stays through the prompt. A
	// run that can only show the plan needs no lock.
	if mayAct(*yes, *dryRun, *asJSON, stdout) {
		unlock, err := clean.Lock()
		if err != nil {
			failErr(err)
			return failRun(err.Error(), 1, nil)
		}
		defer unlock()
	}
	sp := startSpinner(spOut, "🔍 Scanning…")
	rep, err := doScanP(cfg, splitRoots(*roots), false, lang, *budget, func(s string) { sp.set("🔍 " + shortHome(s) + "…") })
	sp.end()
	if err != nil {
		failErr(err)
		return failRun(err.Error(), 1, nil)
	}
	if w := recentDaysWarning(); w != "" && !*asJSON {
		fmt.Fprintln(stderr, "busboy: "+w)
	}
	prot := newChecker().Apply(rep.Items)
	// A dry run never asks for an override.
	canOverride := overrideAllowed(stdout, *override) && !*asJSON && !*dryRun
	var allowed []core.Item
	var held []clean.Skip
	overridden := overrides{}
	live := core.LiveItemsByPath(rep.Items)
	for _, it := range rep.Items {
		if _, hasLive := live[it.Path]; hasLive && it.Kind == "stale_registration" && len(named) != 0 {
			continue
		}
		if pr, ok := prot[it.Path]; ok && it.NestedIn == "" && it.Kind != "stale_registration" {
			namedIt := isNamed(it.Path)
			if namedIt && *override && canOverride {
				ok, err := overridden.ask(stdout, it)
				if err != nil {
					held = append(held, clean.Skip{Item: it, Why: heldBackText(pr.Why) + "; not overridden: " + err.Error()})
					continue
				}
				if ok {
					it.HeldBack = ""
					allowed = append(allowed, it)
					continue
				}
			}
			why := heldBackText(pr.Why)
			if namedIt && *override && !canOverride {
				why += "; --override-protection only works for a person at a terminal"
			}
			held = append(held, clean.Skip{Item: it, Why: why})
			continue
		}
		allowed = append(allowed, it)
	}
	plan, err := clean.MakePlan(allowed, clean.PlanOptions{IncludeReview: *inclReview, Paths: named})
	if err != nil && rep.Incomplete {
		// A named path a partial scan may have missed is the partial
		// scan's result, never a usage mistake: nothing moves.
		setFailKind(kindIncomplete)
		msg := partialScanMsg + " " + err.Error() + ". Nothing moved."
		if *asJSON {
			return failRun(msg, 1, map[string]any{"incomplete": true, "warnings": nonNil(rep.Warnings)})
		}
		for _, w := range rep.Warnings {
			fmt.Fprintln(stderr, "busboy: "+w)
		}
		fmt.Fprintln(stdout, msg)
		return 1
	}
	if err != nil {
		onlyProtected := len(named) > 0
		for _, c := range named {
			found := false
			for _, h := range held {
				if h.Item.Path == c {
					found = true
				}
			}
			inAllowed := false
			for _, it := range allowed {
				if it.Path == c {
					inAllowed = true
				}
			}
			if !found && !inAllowed {
				onlyProtected = false
			}
		}
		if !onlyProtected {
			return usageJSONErr(stdout, stderr, "clean", "busboy.clean.v1", *asJSON, err.Error(), err.Error())
		}
	}
	namedProtected := false
	for _, h := range held {
		if isNamed(h.Item.Path) {
			namedProtected = true
		}
	}
	for _, h := range held {
		if len(named) == 0 {
			if h.Item.Verdict == core.Removable || (*inclReview && h.Item.Verdict == core.Review) {
				plan.Skipped = append(plan.Skipped, h)
			}
			continue
		}
		if isNamed(h.Item.Path) {
			plan.Skipped = append(plan.Skipped, h)
		}
	}
	color, width := fancy(stdout), termWidth(stdout)
	pp := pal{color}
	if !*asJSON {
		printPlan(stdout, plan, lang, color, width)
	}
	planJSON := func(code int, errMsg string) int {
		m := map[string]any{"schema": "busboy.clean.v1", "ok": errMsg == "", "dry_run": *dryRun, "plan": plan, "recovered": recoveredList()}
		if errMsg != "" {
			m["error"] = errMsg
		}
		return writeJSONCode(stdout, m, code)
	}
	if rep.Incomplete {
		// A partial scan moves nothing.
		setFailKind(kindIncomplete)
		if *asJSON {
			m := map[string]any{"incomplete": true, "warnings": nonNil(rep.Warnings), "plan": plan}
			return failRun(partialScanMsg+" Nothing moved.", 1, m)
		}
		fmt.Fprintln(stdout, partialScanMsg+" Nothing moved.")
		return 1
	}
	if namedProtected && len(plan.Items) == 0 {
		msg := "Nothing moved: protected items are only removed by a person at a terminal."
		if *asJSON {
			return planJSON(1, msg)
		}
		fmt.Fprintln(stdout, msg)
		return 1
	}
	if *dryRun {
		if *asJSON {
			return planJSON(0, "")
		}
		if len(plan.Items) == 0 {
			fmt.Fprintln(stdout, "Nothing to clean. Run "+prog()+" scan to see why items were kept.")
			return 0
		}
		// The command that moves exactly this list: the same paths and
		// options, never a broader clean --yes.
		fmt.Fprintln(stdout, pp.c(cDim, "Dry run: nothing moved. "+scopedCleanCommand(prog(), named, *inclReview, *roots, *cfgPath)+" moves these to ~/.busboy/holding (undo with "+prog()+" undo)."))
		return 0
	}
	// No --yes and nobody to answer: refuse after the plan, even an empty
	// one.
	if !*yes && !canConfirm(*asJSON, stdout) {
		usageFail()
		if *asJSON {
			return planJSON(2, notConfirmedMsg)
		}
		fmt.Fprintln(stderr, prog()+" clean: "+notConfirmedMsg)
		return 2
	}
	if len(plan.Items) == 0 {
		if *asJSON {
			return planJSON(0, "")
		}
		fmt.Fprintln(stdout, "Nothing to clean. Run "+prog()+" scan to see why items were kept.")
		return 0
	}
	if !*yes {
		if !typedConfirm(promptTo(*asJSON, stdout, stderr), len(plan.Items), i18n.Size(lang, plan.Bytes)) {
			// A phrase that doesn't match is a decline.
			if *asJSON {
				m := map[string]any{"schema": "busboy.clean.v1", "ok": true, "dry_run": false, "declined": true, "plan": plan, "recovered": recoveredList()}
				return writeJSON(stdout, m)
			}
			fmt.Fprintln(stdout, "That didn't match the phrase, so nothing moved.")
			return 0
		}
	}
	r := core.RealRunner{}
	wo := worktrees.Options{Runner: r, GH: ghFor(r), RecentDays: wtRecentDays()}
	runAfterPlanHook()
	sp = startSpinner(spOut, "🧹 Moving…")
	res, err := clean.Execute(context.Background(), plan, clean.Options{
		Config: cfg, Lang: lang, WT: wo, Procs: procLister(r),
		IncludeReview: *inclReview, Named: named,
		Progress:     func(s string) { sp.set("🧹 " + shortHome(s)) },
		ProtectedNow: protectedNow(overridden),
		Locked:       true,
	})
	sp.end()
	// Any skipped item, or an error, is a partial result: exit 1.
	code := 0
	if err != nil || len(res.Skipped) > 0 {
		code = 1
	}
	if *asJSON {
		out := map[string]any{"schema": "busboy.clean.v1", "ok": code == 0, "dry_run": false, "result": res, "recovered": recoveredList()}
		if err != nil {
			out["error"] = err.Error()
		} else if code != 0 {
			out["error"] = fmt.Sprintf("%d %s skipped", len(res.Skipped), plural(len(res.Skipped), "item"))
		}
		return writeJSONCode(stdout, out, code)
	}
	printCleanResult(stdout, res, lang, color)
	if err != nil {
		fmt.Fprintln(stderr, prog()+" clean:", err)
	}
	return code
}

func printCleanResult(w io.Writer, res clean.Result, lang string, color bool) {
	pp := pal{color}
	for _, s := range res.Skipped {
		fmt.Fprintf(w, "%s %s  %s\n", pp.c(cAmber, "skipped"), shortHome(s.Item.Path), pp.c(cDim, s.Why))
	}
	if len(res.Moved) == 0 {
		fmt.Fprintln(w, "Nothing moved.")
		return
	}
	// The figure says the space is not free yet.
	fmt.Fprintln(w, pp.c(cBold+cGreen, pp.em("✅")+fmt.Sprintf("Moved %d %s (%s) to holding (space freed after %s empty).", len(res.Moved), plural(len(res.Moved), "item"), i18n.Size(lang, res.Bytes), prog()))+
		" Run "+pp.c(cCyan, prog()+" empty")+" to free the space, or "+pp.c(cCyan, prog()+" undo")+" to put it back.")
	var tempN int
	var tempB int64
	for _, e := range res.Moved {
		if e.Group == core.GroupTemp || e.Category == "temp.old" {
			tempN++
			tempB += e.Size
		}
	}
	if tempN > 0 {
		// macOS clears unused temp files itself: listed apart.
		fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("Of that, %d temp %s (%s) may be cleared by macOS anyway.", tempN, plural(tempN, "item"), i18n.Size(lang, tempB))))
	}
	batch := ""
	if res.Batch != nil {
		batch = " Batch: " + res.Batch.ID
	}
	fmt.Fprintln(w, pp.c(cDim, "Moving within the same disk frees no space yet."+batch))
	fmt.Fprintln(w, pp.c(cDim, dfNote))
}

func plural(n int, s string) string {
	if n == 1 {
		return s
	}
	if strings.HasSuffix(s, "ch") || strings.HasSuffix(s, "sh") || strings.HasSuffix(s, "s") {
		return s + "es"
	}
	return s + "s"
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("status", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.status.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.status.v1", *asJSON) {
		return 2
	}
	usageChecked()
	if code, stop := settingsGate(stdout, stderr, "status", "busboy.status.v1", *asJSON); stop {
		return code
	}
	recoverHolding(stderr, *asJSON)
	bs, err := clean.Batches()
	// Batches that can't be read are listed as unreadable and fail the
	// command; any other read error is an error.
	unreadable := []clean.Unreadable{}
	var ue *clean.ErrUnreadable
	if errors.As(err, &ue) {
		unreadable = ue.Batches
	} else if err != nil {
		failErr(err)
		if *asJSON {
			return writeJSONCode(stdout, map[string]any{"schema": "busboy.status.v1", "ok": false, "error": err.Error(), "batches": []clean.Batch{}, "recovered": recoveredList()}, 1)
		}
		printErr(stderr, err)
		return 1
	}
	code := 0
	if err != nil {
		failErr(err)
		code = 1
	}
	now := time.Now()
	exp := holdingExpiry(bs, now)
	if *asJSON {
		if bs == nil {
			bs = []clean.Batch{}
		}
		m := map[string]any{"schema": "busboy.status.v1", "ok": err == nil, "holding": clean.HoldingRoot(), "batches": bs, "unreadable": unreadable, "open_sessions": sessionListJSON(),
			"holding_days": exp.Days, "auto_empty_expired": exp.Auto, "expired": exp, "recovered": recoveredList(), "rescue": clean.RescueRoot()}
		if err != nil {
			m["error"] = err.Error()
		}
		return writeJSONCode(stdout, m, code)
	}
	pp := pal{fancy(stdout)}
	lang := i18n.Detect("")
	for _, u := range unreadable {
		fmt.Fprintln(stdout, pp.c(cRed, "  "+u.ID+"  unreadable: "+u.Why))
	}
	if len(unreadable) > 0 {
		fmt.Fprintln(stderr, prog()+" status: "+err.Error())
		if len(bs) == 0 {
			return code
		}
	}
	if len(bs) == 0 {
		fmt.Fprintln(stdout, pp.em("📦")+"Holding is empty. "+prog()+" clean --yes moves items here first, so you can undo.")
		printOpenSessions(stdout)
		return 0
	}
	var total int64
	for _, b := range bs {
		total += b.Bytes()
	}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("📦")+fmt.Sprintf("busboy holding · %d %s · %s", len(bs), plural(len(bs), "batch"), i18n.Size(lang, total))))
	fmt.Fprintln(stdout, pp.c(cDim, "  "+shortHome(clean.HoldingRoot())))
	fmt.Fprintln(stdout)
	for i := len(bs) - 1; i >= 0; i-- {
		b := bs[i]
		et := expiresText(b, exp.Days, now)
		etc := pp.c(cDim, et)
		if et == "expired" {
			etc = pp.c(cAmber, et)
		}
		fmt.Fprintf(stdout, "  %s  %s  %s %s\n", pp.c(cCyan, b.ID), pp.c(cBold, fmt.Sprintf("%9s", i18n.Size(lang, b.Bytes()))), pp.c(cDim, fmt.Sprintf("%d %s · %s ·", len(b.Items), plural(len(b.Items), "item"), ago(b.Created))), etc)
		for _, e := range b.Items {
			fmt.Fprintf(stdout, "      %9s  %s%s\n", i18n.Size(lang, e.Size), shortHome(e.Orig), chosenMark(e))
			for _, rf := range e.Rescue {
				fmt.Fprintln(stdout, pp.c(cDim, "                 └ rescue: "+shortHome(rf)))
			}
		}
	}
	fmt.Fprintln(stdout)
	if exp.Batches > 0 {
		fmt.Fprintln(stdout, pp.c(cBold+cAmber, pp.em("⏰")+fmt.Sprintf("Expired: %s in %d %s (older than %d days).", i18n.Size(lang, exp.Bytes), exp.Batches, plural(exp.Batches, "batch"), exp.Days))+
			" "+pp.c(cCyan, prog()+" empty --expired")+" frees "+pp.c(cBold, i18n.Size(lang, exp.Bytes))+" for good.")
		// Auto-empty is a reminder only.
		if exp.Auto {
			fmt.Fprintln(stdout, pp.c(cDim, "  auto_empty_expired is on: "+prog()+" quick and "+prog()+" done remind you; only "+prog()+" empty deletes."))
		} else {
			fmt.Fprintln(stdout, pp.c(cDim, "  Nothing is deleted automatically; only "+prog()+" empty deletes. \"auto_empty_expired\": true in ~/.busboy/settings.json adds a reminder to quick and done."))
		}
	} else if exp.Days > 0 {
		fmt.Fprintln(stdout, pp.c(cDim, fmt.Sprintf("Nothing has expired yet. Batches expire after %d days (holding_days in ~/.busboy/settings.json).", exp.Days)))
	}
	fmt.Fprintln(stdout, pp.c(cDim, "Undo: "+prog()+" restore [batch|path] · Free the space: "+prog()+" empty [--expired | --older 7d]"))
	printOpenSessions(stdout)
	return code
}

func runRestore(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("restore", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.restore.v1") {
		return 2
	}
	// One batch or path; a path with spaces is quoted.
	if !maxPositionals(fs, 1, stdout, "busboy.restore.v1", *asJSON) {
		return 2
	}
	target := fs.Arg(0)
	if fs.NArg() == 1 && strings.TrimSpace(target) == "" {
		// An empty operand ("restore ''") never means the newest batch.
		msg := "give a batch id or a held path, or nothing for the newest batch"
		return usageJSONErr(stdout, stderr, "restore", "busboy.restore.v1", *asJSON, msg, msg)
	}
	usageChecked()
	recoverHolding(stderr, *asJSON)
	// Never asks, never overwrites.
	res, err := clean.RestoreRun(context.Background(), core.RealRunner{}, clean.RestoreOptions{Target: target})
	var amb *clean.AmbiguousError
	var unf *clean.ErrUnfollowable
	if errors.As(err, &amb) {
		if len(amb.IDs) > 1 {
			err = fmt.Errorf("%s is held in more than one batch (%s); nothing restored. Use %s restore BATCH", shortHome(amb.Path), strings.Join(amb.IDs, ", "), prog())
		} else {
			var names []string
			for _, p := range amb.Items {
				names = append(names, shortHome(p))
			}
			err = fmt.Errorf("%s matches more than one held item (%s); nothing restored. Name the original path written in full, without \".\" or \"..\", or the held path (%s status lists them)", target, strings.Join(names, ", "), prog())
		}
	} else if errors.As(err, &unf) {
		setFailKind(kindNotFound)
		err = errors.New(resolveWhy(target, unf.Err) + "; nothing restored")
	}
	kept := res.Kept()
	lost := res.DisplacedN()
	recErr := res.RecordErrors()
	code := 0
	if err != nil || kept > 0 || lost > 0 || recErr > 0 {
		code = 1
	}
	if *asJSON {
		restored, keptList := []clean.Restored{}, []map[string]any{}
		for _, r := range res.Items {
			if r.Displaced != "" {
				m := map[string]any{"path": r.Entry.Orig, "held": r.Entry.Held, "batch": r.Batch, "why": r.Err, "displaced": r.Displaced, "in_holding": false}
				keptList = append(keptList, m)
			} else if r.Err != "" {
				keptList = append(keptList, map[string]any{"path": r.Entry.Orig, "held": r.Entry.Held, "batch": r.Batch, "why": r.Err})
			} else {
				restored = append(restored, r)
			}
		}
		m := map[string]any{"schema": "busboy.restore.v1", "ok": code == 0, "restored": restored, "kept": keptList, "recovered": recoveredList()}
		if amb != nil {
			m["batches"] = amb.IDs
		}
		if err != nil {
			failErr(err)
			m["error"] = err.Error()
		} else if lost > 0 {
			m["error"] = fmt.Sprintf("%d kept in holding, %d neither restored nor in holding", kept, lost)
		} else if kept > 0 {
			m["error"] = fmt.Sprintf("%d kept in holding", kept)
		} else if recErr > 0 {
			setFailKind(kindOther)
			m["error"] = fmt.Sprintf("%d restored, but the batch record could not be updated; the next busboy run fixes it", recErr)
		}
		writeJSON(stdout, m)
		return code
	}
	if err != nil {
		failErr(err)
		fmt.Fprintln(stderr, prog()+" restore:", err)
		return 1
	}
	printRestored(stdout, pal{fancy(stdout)}, res.Items)
	if recErr > 0 {
		setFailKind(kindOther)
		fmt.Fprintf(stderr, "%s restore: %d restored, but the batch record could not be updated; the next busboy run fixes it\n", prog(), recErr)
	}
	return code
}

func runEmpty(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("empty", stderr)
	yes := fs.Bool("yes", false, "don't ask; delete the listed batches now")
	dryRun := fs.Bool("dry-run", false, "only print what would be deleted; never ask or delete")
	older := fs.String("older", "", "only batches older than this (e.g. 7d, 12h, 2w)")
	expired := fs.Bool("expired", false, "only batches past holding_days (default 14); held worktrees that changed are kept")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.empty.v1") {
		return 2
	}
	usage := func(msg string) int {
		return usageJSONErr(stdout, stderr, "empty", "busboy.empty.v1", *asJSON, msg, msg)
	}
	if *dryRun && *yes {
		return usage("--dry-run and --yes can't be used together")
	}
	age, err := clean.ParseAge(*older)
	if err != nil {
		return usage(err.Error())
	}
	// Every batch named must look like a batch id before anything runs.
	ids := fs.Args()
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return usage("a batch id is blank (they look like 20260105T100000Z; " + prog() + " status lists them)")
		}
		if !clean.ValidBatchID(id) {
			return usage(fmt.Sprintf("%q is not a batch id (they look like 20260105T100000Z; %s status lists them)", id, prog()))
		}
	}
	usageChecked()
	if code, stop := settingsGate(stdout, stderr, "empty", "busboy.empty.v1", *asJSON); stop {
		return code
	}
	recoverHolding(stderr, *asJSON)
	recovered := lastRecovered
	if recovered == nil {
		recovered = []clean.Recovery{}
	}
	lang := i18n.Detect("")
	pp := pal{fancy(stdout)}
	base := func() map[string]any {
		return map[string]any{"schema": "busboy.empty.v1", "ok": true, "dry_run": *dryRun, "expired_only": *expired, "deleted": []string{}, "partial": []string{},
			"bytes": 0, "kept": []clean.KeptItem{}, "already_gone": []clean.KeptItem{}, "finished_interrupted": []string{}, "deleted_items": []clean.DeletedItem{}, "recovered": recovered}
	}
	fail := func(msg string, code int) int {
		if *asJSON {
			m := base()
			m["ok"], m["error"] = false, msg
			return writeJSONCode(stdout, m, code)
		}
		fmt.Fprintln(stderr, prog()+" empty: "+msg)
		return code
	}
	// The lock is taken before the list is built and held through the
	// question, so the list shown is exactly what is deleted. A
	// run that can only show the list (dry run, or nobody to confirm) needs
	// no lock.
	if mayAct(*yes, *dryRun, *asJSON, stdout) {
		unlock, err := clean.Lock()
		if err != nil {
			failErr(err)
			return fail(err.Error(), 1)
		}
		defer unlock()
	}
	bs, err := clean.Batches()
	if err != nil {
		failErr(err)
		return fail(err.Error(), 1)
	}
	ints, err := clean.ListInterrupted()
	if err != nil {
		failErr(err)
		return fail(err.Error(), 1)
	}
	plan := clean.PlanEmpty(bs, ints, clean.EmptySelect{IDs: ids, Older: age, Expired: *expired, ExpiredDays: loadSettings().HoldingDays})
	if len(plan.Missing) > 0 {
		setFailKind(kindNotFound)
		return fail(fmt.Sprintf("batch %s is not in holding (emptied or put back; %s status lists what is); nothing deleted", strings.Join(plan.Missing, ", "), prog()), 1)
	}
	nothing := func() int {
		if *asJSON {
			m := base()
			m["plan"] = plan
			return writeJSON(stdout, m)
		}
		if *expired {
			fmt.Fprintf(stdout, "Nothing has expired (batches expire after %d days).\n", loadSettings().HoldingDays)
			return 0
		}
		fmt.Fprintln(stdout, "Nothing to empty.")
		return 0
	}
	if !*asJSON && !plan.Empty() {
		printEmptyPlan(stdout, plan, lang, pp)
	}
	if *dryRun {
		if plan.Empty() {
			return nothing()
		}
		if *asJSON {
			m := base()
			m["plan"] = plan
			return writeJSON(stdout, m)
		}
		fmt.Fprintln(stdout, pp.c(cDim, "Dry run: nothing deleted. Add --yes to delete exactly this list."))
		return 0
	}
	// No --yes and nobody to answer: refuse after showing the list, even
	// an empty one.
	if !*yes && !canConfirm(*asJSON, stdout) {
		usageFail()
		msg := notConfirmedMsg
		if *asJSON {
			m := base()
			m["ok"], m["error"], m["plan"] = false, msg, plan
			return writeJSONCode(stdout, m, 2)
		}
		if plan.Empty() {
			fmt.Fprintln(stdout, "Nothing to empty.")
		}
		fmt.Fprintln(stderr, prog()+" empty: "+msg)
		return 2
	}
	if plan.Empty() {
		return nothing()
	}
	if !*yes {
		if !ask(promptTo(*asJSON, stdout, stderr), pp.c(cBold+cRed, fmt.Sprintf("Permanently delete everything listed above (%s)? This can't be undone. [y/N] ", i18n.Size(lang, plan.Bytes())))) {
			if *asJSON {
				m := base()
				m["plan"], m["declined"] = plan, true
				return writeJSON(stdout, m)
			}
			fmt.Fprintln(stdout, "Nothing deleted.")
			return 0
		}
	}
	res, err := clean.RunEmpty(context.Background(), core.RealRunner{}, plan, *expired)
	code := 0
	if err != nil || len(res.Kept) > 0 {
		code = 1
	}
	if *asJSON {
		m := base()
		m["plan"] = plan
		m["deleted"], m["partial"], m["bytes"], m["kept"], m["already_gone"], m["finished_interrupted"], m["deleted_items"] =
			res.Deleted, res.Partial, res.Freed, res.Kept, res.Gone, res.Finished, res.Items
		if code != 0 {
			m["ok"] = false
			if err != nil {
				m["error"] = err.Error()
			} else {
				m["error"] = fmt.Sprintf("%d confirmed %s not deleted", len(res.Kept), plural(len(res.Kept), "item"))
			}
		}
		return writeJSONCode(stdout, m, code)
	}
	for _, it := range res.Items {
		fmt.Fprintf(stdout, "%s %9s  %s\n", pp.c(cGreen, "deleted"), i18n.Size(lang, it.Bytes), shortHome(it.Path))
	}
	for _, g := range res.Gone {
		fmt.Fprintf(stdout, "%s %s  %s\n", pp.c(cDim, "already gone"), shortHome(g.Path), pp.c(cDim, "(not counted)"))
	}
	for _, k := range res.Kept {
		where := shortHome(k.Path)
		if where == "" {
			where = "batch " + k.Batch
		}
		fmt.Fprintf(stdout, "%s %s  %s\n", pp.c(cAmber, "kept in holding"), where, pp.c(cDim, k.Why))
	}
	if n := len(res.Finished); n > 0 {
		fmt.Fprintf(stdout, "Finished %d interrupted %s: %s\n", n, plural(n, "delete"), strings.Join(res.Finished, ", "))
	}
	nd := len(res.Deleted)
	msg := fmt.Sprintf("Deleted for good: %s (%d %s", i18n.Size(lang, res.Freed), nd, plural(nd, "batch"))
	if np := len(res.Partial); np > 0 {
		msg += fmt.Sprintf("; %d %s partly kept in holding", np, plural(np, "batch"))
	}
	fmt.Fprintln(stdout, pp.c(cBold+cGreen, pp.em("🗑️")+msg+")."))
	fmt.Fprintln(stdout, pp.c(cDim, dfNote))
	if err != nil {
		fmt.Fprintln(stderr, prog()+" empty:", err)
	}
	return code
}

// mayAct reports whether a cleanup run could act: not a dry run, and --yes
// or a terminal that can answer the question. Only such a run takes
// the holding lock before its plan.
func mayAct(yes, dryRun, asJSON bool, stdout io.Writer) bool {
	return !dryRun && (yes || canConfirm(asJSON, stdout))
}

// canConfirm reports whether a person can answer the confirmation: stdout
// and stdin are a terminal. --json never asks, even at a terminal: JSON is
// for scripts and agents, and its plan is only in the JSON object, so the
// person would be asked before seeing the list. Without --yes it refuses
// with exit 2 and the plan in the object.
func canConfirm(asJSON bool, stdout io.Writer) bool {
	if asJSON {
		return false
	}
	return isTTY(stdout) && stdinTTY()
}

// promptTo is where the confirmation question goes: stdout, or stderr with
// --json so stdout stays one JSON object.
func promptTo(asJSON bool, stdout, stderr io.Writer) io.Writer {
	if asJSON {
		return stderr
	}
	return stdout
}

// notConfirmedMsg is the refusal when confirmation is required and nobody
// can give it (no terminal, or --json, without --yes): exit 2.
const notConfirmedMsg = "not confirmed: pass --yes or use --dry-run"

// dfNote explains why busboy's figures can differ from df.
const dfNote = stats.DFNote

// printEmptyPlan lists every batch and held item empty would delete,
// including interrupted deletes.
func printEmptyPlan(w io.Writer, p clean.EmptyPlan, lang string, pp pal) {
	n := len(p.Batches) + len(p.Interrupted)
	fmt.Fprintln(w, pp.c(cBold, pp.em("🗑️")+fmt.Sprintf("%s empty · %d %s · %s", prog(), n, plural(n, "batch"), i18n.Size(lang, p.Bytes()))))
	for _, b := range p.Batches {
		fmt.Fprintf(w, "  %s  %s  %s\n", pp.c(cCyan, b.ID), pp.c(cDim, ago(b.Created)), pp.c(cBold, i18n.Size(lang, b.Bytes())))
		for _, e := range b.Items {
			fmt.Fprintf(w, "      %9s  %s%s\n", i18n.Size(lang, e.Size), shortHome(e.Orig), chosenMark(e))
		}
	}
	for _, in := range p.Interrupted {
		age := "age unknown"
		if in.AgeKnown {
			age = ago(in.Created)
		}
		fmt.Fprintf(w, "  %s  %s  %s  %s\n", pp.c(cCyan, in.ID), pp.c(cAmber, "interrupted delete"), pp.c(cDim, age), pp.c(cBold, i18n.Size(lang, in.Bytes())))
		if !in.ItemsKnown {
			fmt.Fprintln(w, pp.c(cDim, "      no manifest left and nothing inside: only the empty folder "+shortHome(in.Dir)+" is removed"))
		}
		for _, e := range in.Items {
			fmt.Fprintf(w, "      %9s  %s%s\n", i18n.Size(lang, e.Size), shortHome(e.Orig), chosenMark(e))
		}
	}
	fmt.Fprintln(w)
}

var _ = json.Marshal
var _ = scan.SchemaVersion

func printOpenSessions(w io.Writer) {
	ss := session.List()
	if len(ss) == 0 {
		return
	}
	pp := pal{fancy(w)}
	fmt.Fprintln(w)
	fmt.Fprintln(w, pp.c(cBold, fmt.Sprintf("Open dev sessions · %d", len(ss))))
	for _, s := range ss {
		label := ""
		if s.Label != "" {
			label = " (" + s.Label + ")"
		}
		fmt.Fprintf(w, "  %s%s  %s\n", shortHome(s.Project), label, pp.c(cDim, "started "+ago(s.Started)+" · "+prog()+" check"))
	}
}

// chosenMark labels a held item the user chose.
func chosenMark(e clean.Entry) string {
	if e.Chosen || e.Kind == "chosen" {
		return " · chosen by you"
	}
	return ""
}
