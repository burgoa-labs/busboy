// Command busboy finds disk space a developer Mac can safely reclaim.
// "busboy scan" and "busboy map" are strictly read-only.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/storage"
)

func main() {
	if updateFetchMain(os.Args[1:]) {
		return // the detached daily update check started by an earlier run (or by hand)
	}
	if sendReportMain(os.Args[1:]) {
		return // the detached sender of an error report this run's parent couldn't finish
	}
	os.Exit(runMain(os.Args[1:])) // an error report is sent by a detached copy: nothing to wait for
}

// runMain is run as the outermost panic boundary of the main goroutine: run
// records a panic and raises it marked recorded; this raises the original
// value, so the crash reads exactly as it would have.
func runMain(args []string) int {
	defer func() {
		if p := recover(); p != nil {
			panic(unwrapPanic(p))
		}
	}()
	return run(args, os.Stdout, os.Stderr)
}

// dispatch runs one command. run (support.go) wraps it with the update
// notice, the one-time error-report question and the last-error record.
func dispatch(args []string, stdout, stderr io.Writer) int {
	noUI := noUIEnv()
	if len(args) > 0 && args[0] == "--no-ui" {
		args, noUI = args[1:], true
	}
	if len(args) > 0 && args[0] == "--app-frame" {
		return runAppFrame(args[1:], stdout, stderr)
	}
	args = normalizeArgs(args)
	if len(args) == 0 {
		if !noUI && appTTY(stdout) {
			return startApp(stdout, stderr)
		}
		printHelp(stdout)
		return 0
	}
	if len(args) > 0 {
		clean.Command = args[0]
	}
	switch args[0] {
	case "help", "-h", "--help", "-help":
		if len(args) > 2 {
			return usageErr(stderr, "help", fmt.Sprintf("unexpected argument %q", args[2]))
		}
		if len(args) > 1 {
			if !printCmdHelp(stdout, args[1]) {
				return unknownCommand(stderr, "help", args[1])
			}
			return 0
		}
		printHelp(stdout)
		return 0
	case "version", "--version", "-v", "-version":
		// Every word is checked before help is printed: a blank
		// or malformed help value is a usage mistake, never the help page.
		help := false
		for _, a := range args[1:] {
			if !isHelpWord(a) {
				return usageErr(stderr, "version", fmt.Sprintf("unexpected argument %q", a))
			}
			name, v, hasV := strings.Cut(strings.TrimLeft(a, "-"), "=")
			if !hasV {
				help = true
				continue
			}
			if strings.TrimSpace(v) == "" {
				return usageErr(stderr, "version", fmt.Sprintf("invalid value %q for flag -%s: blank value", v, name))
			}
			b, err := strconv.ParseBool(v)
			if err != nil {
				return usageErr(stderr, "version", fmt.Sprintf("invalid boolean value %q for -%s", v, name))
			}
			help = help || b
		}
		if help {
			printCmdHelp(stdout, "version") // version --help
			return 0
		}
		fmt.Fprintln(stdout, versionString())
		return 0
	}
	cmd := commandRunner(args[0])
	if w := blankHelpWord(args[1:]); w != "" {
		if cmd != nil && wantsJSON(args[1:]) {
			// The command's own parse refuses the blank help flag first,
			// before it does anything, as its JSON error (exit 2).
			return cmd(args[1:], stdout, stderr)
		}
		name, _, _ := strings.Cut(strings.TrimLeft(w, "-"), "=")
		return usageErr(stderr, args[0], fmt.Sprintf("invalid value %q for flag -%s: blank value", strings.SplitN(w, "=", 2)[1], name))
	}
	if _, ok := cmdHelp[args[0]]; ok && wantsHelp(args[1:]) {
		// A usage mistake before the help flag ("auto run --bogus --help")
		// is reported as one, not hidden by the help page.
		if cmd == nil {
			printCmdHelp(stdout, args[0])
			return 0
		}
		// The mistake is reported by the command itself, run without the
		// help flags: its parse fails before it does anything (exit 2), in
		// its own format (JSON with --json).
		if helpFlagError(cmd, args[1:]) != nil {
			return cmd(withoutHelpWords(args[1:]), stdout, stderr)
		}
		printCmdHelp(stdout, args[0])
		return 0
	}
	if cmd == nil {
		return unknownCommand(stderr, "", args[0])
	}
	return cmd(args[1:], stdout, stderr)
}

// commandRunner is the function that runs the named command; nil for a name
// that isn't one.
func commandRunner(name string) func(args []string, stdout, stderr io.Writer) int {
	switch name {
	case "scan":
		return runScan
	case "history":
		return runHistory
	case "docker":
		return runDocker
	case "paths":
		return runPaths
	case "map":
		return runMap
	case "stats":
		return runStats
	case "storage":
		return runStorage
	case "auto":
		return runAuto
	case "volumes":
		return runVolumes
	case "tree":
		return runTree
	case "clean":
		return runClean
	case "restore":
		return runRestore
	case "status":
		return runStatus
	case "empty":
		return runEmpty
	case "mcp":
		return runMCP
	case "now":
		return runNow
	case "quick":
		return runQuick
	case "undo":
		return runUndo
	case "review":
		return runReview
	case "rm":
		return runRm
	case "access":
		return runAccess
	case "start":
		return runStart
	case "check":
		return runCheck
	case "done":
		return runDone
	case "protect":
		return func(a []string, o, e io.Writer) int { return runProtect(a, o, e, false) }
	case "unprotect":
		return func(a []string, o, e io.Writer) int { return runProtect(a, o, e, true) }
	case "hooks":
		return runHooks
	case "standby":
		return runStandby
	case "report":
		return runReport
	case "telemetry":
		return runTelemetry
	}
	return nil
}

func runScan(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("scan", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	roots := fs.String("roots", "", "comma-separated worktree roots")
	fetch := fs.Bool("fetch", false, "git fetch remotes first (updates remote-tracking refs only)")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	langFlag := fs.String("lang", "", "en or es")
	budget := fs.Duration("budget", 90*time.Second, "time budget")
	all := fs.Bool("all", false, "also list empty (0 B) items")
	if !parseCmd(fs, args, stdout, scan.SchemaVersion) {
		return 2
	}
	if !noPositionals(fs, stdout, scan.SchemaVersion, *asJSON) {
		return 2
	}
	lang := i18n.Detect(*langFlag)
	usageChecked()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return configJSONErr(stdout, stderr, scan.SchemaVersion, *asJSON, lang, *cfgPath, err)
	}
	// Held-back marks and allowed volumes come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "scan", scan.SchemaVersion, *asJSON); stop {
		return code
	}
	spOut := stderr
	if *asJSON {
		spOut = io.Discard
	}
	sp := startSpinner(spOut, "🔍 Scanning…")
	rep, err := doScanP(cfg, splitRoots(*roots), *fetch, lang, *budget, func(s string) { sp.set("🔍 " + shortHome(s) + "…") })
	sp.end()
	if err != nil {
		printErr(stderr, err)
		return 1
	}
	var ov []storage.VolumeTop
	if len(allowedVolumes()) > 0 {
		sp := startSpinner(spOut, "💽 Reading allowed volumes (report only)…")
		ov = otherVolumeTops(45 * time.Second)
		sp.end()
	}
	if *asJSON {
		out := struct {
			*scan.Report
			OtherVolumes []storage.VolumeTop `json:"other_volumes,omitempty"`
		}{rep, ov}
		if len(ov) == 0 {
			if err := output.JSON(stdout, rep); err != nil {
				return 1
			}
		} else if writeJSON(stdout, out) != 0 {
			return 1
		}
	} else {
		output.Pretty(stdout, rep, lang, output.Style{Color: fancy(stdout), Width: termWidth(stdout), All: *all})
		printOtherVolumes(stdout, ov)
		for _, n := range rep.Notes {
			fmt.Fprintln(stdout, "Note: "+n+".") // skipped on purpose, never partial
		}
	}
	for _, w := range rep.Warnings {
		fmt.Fprintln(stderr, "busboy: "+w)
	}
	if rep.Incomplete {
		setFailKind(kindIncomplete)
		return 1
	}
	return 0
}

func splitRoots(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// scanCtx is the context command scans run under. The full-screen app swaps
// in a cancellable one per command so Esc can stop a long scan.
var scanCtx = context.Background()

func doScanP(cfg *config.Config, roots []string, fetch bool, lang string, budget time.Duration, progress func(string)) (*scan.Report, error) {
	return doScanCtx(scanCtx, cfg, roots, fetch, lang, budget, progress)
}

func doScanCtx(ctx context.Context, cfg *config.Config, roots []string, fetch bool, lang string, budget time.Duration, progress func(string)) (*scan.Report, error) {
	r := core.RealRunner{}
	rep, err := scan.Run(ctx, scan.Options{
		Config: cfg, Roots: roots, Runner: r, GH: ghFor(r),
		Procs: procLister(r), Fetch: fetch, Lang: lang, Budget: budget, Progress: progress,
		RecentDays: wtRecentDays(),
	})
	if err != nil {
		return nil, err
	}
	if w := recentDaysWarning(); w != "" {
		rep.Warnings = append(rep.Warnings, w)
	}
	output.Localize(rep, lang)
	markHeldBack(rep)
	return rep, nil
}

// runMap writes a DaisyDisk-style HTML map of where disk space goes.
// It only reads the scanned tree; the one file it writes is the report itself,
// and it refuses to overwrite an existing file.
func runMap(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("map", stderr)
	def := diskmap.DefaultOptions()
	depth := fs.Int("depth", def.Depth, "folder levels to keep below the path")
	out := fs.String("out", "", "output HTML file (default ~/.busboy/maps/map-<timestamp>.html)")
	noOpen := fs.Bool("no-open", false, "write the page and print its path, without the interactive screen")
	openNow := fs.Bool("open", false, "write the page and open it in the browser straight away (no interactive screen)")
	pngOut := fs.String("png", "", "save a PNG of the treemap to this file and exit")
	htmlOut := fs.String("html", "", "save a shareable offline HTML page to this file and exit (home shown as ~)")
	noRedact := fs.Bool("no-redact", false, "keep full /Users/<name> paths in shared files")
	frame := fs.String("frame", "", "draw one colour frame of the map screen at this size (e.g. 120x34) and exit")
	keys := fs.String("keys", "", "with --frame: keys to press first (\\r = Enter, \\e = Esc)")
	asJSON := fs.Bool("json", false, "print the tree as JSON instead of writing HTML")
	budget := fs.Duration("budget", def.Budget, "time budget for the folder walk")
	noScan := fs.Bool("no-scan", false, "skip the safety scan overlay")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	roots := fs.String("roots", "", "comma-separated worktree roots for the overlay scan")
	langFlag := fs.String("lang", "", "en or es")
	force := fs.Bool("force", false, "replace an existing --out, --png or --html file (never a symlink)")
	// Flags may follow the folder: "busboy map ~ --no-open".
	if !parseCmd(fs, args, stdout, diskmap.SchemaVersion) {
		return 2
	}
	if !maxPositionals(fs, 1, stdout, diskmap.SchemaVersion, *asJSON) {
		return 2
	}
	lang := i18n.Detect(*langFlag)
	mapForce = *force
	mapScanArgs = nil
	if *cfgPath != "" {
		mapScanArgs = append(mapScanArgs, "--config", *cfgPath)
	}
	if *roots != "" {
		mapScanArgs = append(mapScanArgs, "--roots", *roots)
	}
	defer func() { mapForce, mapScanArgs = false, nil }()
	// Output paths go through the one path checker before the walk and
	// before anything is created or replaced.
	for _, o := range []*string{out, pngOut, htmlOut} {
		if *o == "" {
			continue
		}
		rp, err := core.ResolveOutputPath(*o)
		if err != nil {
			setFailKind(kindNotFound)
			msg := resolveWhy(*o, err) + "; nothing was written"
			if *asJSON {
				return failJSON(stdout, diskmap.SchemaVersion, msg, 1)
			}
			fmt.Fprintln(stderr, prog()+" map: "+msg)
			return 1
		}
		*o = rp
	}
	root := "~"
	if fs.NArg() == 1 {
		root = fs.Arg(0)
	}
	// A folder that can't be mapped is a usage mistake: with --json, map's
	// JSON error on stdout and nothing on stderr.
	// Named like every usage mistake: the program as called, then map.
	mapFail := func(msg string) int {
		if *asJSON {
			usageFail()
			return failJSON(stdout, diskmap.SchemaVersion, msg, 2)
		}
		return usageErr(stderr, "map", msg)
	}
	// Followed like the system follows it, never cleaned lexically: a root that can't be followed keeps its "..", so the checks
	// below fail on it with the system's own reason.
	root = core.Canonical(root)
	// Allowed volumes and protections come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "map", diskmap.SchemaVersion, *asJSON); stop {
		return code
	}
	if onExternal(root) && allowedVolumeOf(root) == "" {
		_, err := mapVolumeCheck(root)
		return mapFail(err.Error())
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		if err == nil || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			usageFail() // a typo or a file is a usage mistake, never sent as an error report
			return mapFail(i18n.T(lang, "ui.map.not_dir", map[string]string{"path": root}))
		}
		// A folder that exists but can't be looked at (permission, I/O) is
		// a failure, exit 1, like a root that can't be listed.
		failErr(err)
		msg := "could not read " + root + ": " + err.Error()
		if *asJSON {
			return failJSON(stdout, diskmap.SchemaVersion, msg, 1)
		}
		fmt.Fprintln(stderr, prog()+" map: "+msg)
		return 1
	}
	if reportOnly, err := mapVolumeCheck(root); err != nil {
		return mapFail(err.Error())
	} else if reportOnly {
		*noScan = true // another volume: report only, no verdicts and no actions
		fmt.Fprintln(stderr, "Report only: "+root+" is on an allowed other volume; "+comingLater+".")
	}

	usageChecked()
	// A config that can't be loaded is an error even with --no-scan: the
	// walk uses its rules too, and a named --config must never be ignored
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return configJSONErr(stdout, stderr, diskmap.SchemaVersion, *asJSON, lang, *cfgPath, err)
	}
	spOut := stderr
	if *asJSON {
		spOut = io.Discard
	}
	sp := startSpinner(spOut, "🔍 Mapping "+shortHome(root)+"…")
	col, err := collect(root, cfg, !*noScan, splitRoots(*roots), lang, *depth, *budget, sp)
	sp.end()
	if err != nil {
		printErr(stderr, err)
		return 1
	}
	m, rep := col.m, col.rep
	// An unreadable root or a partial walk or scan is a failure in every
	// output: JSON ok false with error, and exit 1.
	mapCode := markMapProblem(m)
	if *asJSON {
		// Every partial map says incomplete: true, whatever made it
		// partial (a walk deadline, unreadable folders or a partial safety
		// scan), so an agent can tell it from a complete one.
		if mapCode != 0 && m.RootReadError == nil {
			m.Incomplete = true
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(m); err != nil {
			return 1
		}
		if m.RootReadError != nil {
			printErr(stderr, m.RootReadError)
		}
		return mapCode
	}
	if m.RootReadError != nil { // as with --json: a root busboy can't list is a failure, not an empty map
		printErr(stderr, m.RootReadError)
		return 1
	}
	if mapCode != 0 {
		defer fmt.Fprintln(stderr, prog()+" map: "+m.Error)
	}
	redact := !*noRedact
	if *frame != "" {
		v := newTreeView(m)
		v.act = newMapShare(m, redact)
		if mapCode != 0 {
			v.warn = m.Error // shown while the view is open, not only after
		}
		v.setStorage(col.st)
		W, H := 120, 34
		fmt.Sscanf(*frame, "%dx%d", &W, &H)
		v.frame(W, H)
		for _, k := range splitKeys(strings.NewReplacer("\\r", "\r", "\\e", "\x1b").Replace(*keys)) {
			v.key(k)
			v.frame(W, H)
		}
		fmt.Fprint(stdout, v.frame(W, H))
		return mapCode
	}
	if *pngOut != "" || *htmlOut != "" {
		if *pngOut != "" {
			p := *pngOut // checked above
			if err := writeExact(p, sharePNG(m.Tree, redact)); err != nil {
				fmt.Fprintln(stderr, i18n.T(lang, "ui.map.write_failed", map[string]string{"path": p, "detail": err.Error()}))
				return 1
			}
			fmt.Fprintln(stdout, p)
		}
		if *htmlOut != "" {
			p := *htmlOut // checked above
			b, err := mapHTML(m, "", redact)
			if err == nil {
				err = writeExact(p, b)
			}
			if err != nil {
				fmt.Fprintln(stderr, i18n.T(lang, "ui.map.write_failed", map[string]string{"path": p, "detail": err.Error()}))
				return 1
			}
			fmt.Fprintln(stdout, p)
		}
		if *out == "" && !*openNow {
			return mapCode
		}
	}
	if *out == "" && !*openNow && !*noOpen && mapTTY(stdout) {
		v := newTreeView(m)
		v.act = newMapShare(m, redact)
		if mapCode != 0 {
			v.warn = m.Error // shown while the view is open, not only after
		}
		if rep != nil && mapCode == 0 {
			// A partial map offers no moves: only a complete scan's
			// items carry actions.
			v.act.items = rep.Items
		}
		// The live page stops when the map screen does. A closure, because live is
		// still nil here: "defer v.act.live.Close()" bound that nil and never closed
		// the server started later with o.
		defer func() { v.act.live.Close() }()
		v.setStorage(col.st)
		if err := v.interactive(os.Stdin, stdout); err != nil {
			printErr(stderr, err)
			return 1
		}
		for _, p := range v.act.saved {
			fmt.Fprintln(stdout, p)
		}
		return mapCode
	}
	if *openNow && *out == "" && rep != nil && stdinTTY() {
		items := rep.Items
		if mapCode != 0 {
			items = nil // a partial map's page offers no moves
		}
		return max(serveLiveMap(m, items, stdout, stderr), mapCode)
	}
	var page bytes.Buffer
	if err := diskmap.RenderHTML(&page, m); err != nil {
		printErr(stderr, err)
		return 1
	}
	var path string
	if *out == "" {
		home, _ := os.UserHomeDir()
		// Two maps in the same second get map-...-2.html, never an error.
		path, err = core.PublishUnique(filepath.Join(home, ".busboy", "maps", "map-"+time.Now().Format("20060102-150405")+".html"), page.Bytes(), 0o644)
	} else {
		path = *out // checked above
		err = core.PublishFile(path, page.Bytes(), 0o644, *force)
	}
	if err != nil {
		if core.IsExists(err) {
			fmt.Fprintln(stderr, prog()+" map: "+err.Error())
		} else {
			fmt.Fprintln(stderr, i18n.T(lang, "ui.map.write_failed", map[string]string{"path": path, "detail": err.Error()}))
		}
		return 1
	}
	size := int64(0)
	if fi, err := os.Stat(path); err == nil {
		size = fi.Size()
	}
	fmt.Fprintln(stdout, path)
	fmt.Fprintln(stdout, i18n.T(lang, "ui.map.summary", map[string]string{
		"total": i18n.Size(lang, m.TotalSize), "files": fmt.Sprint(m.Files), "secs": fmt.Sprintf("%.1f", float64(m.DurationMs)/1000), "html": i18n.Size(lang, size),
	}))
	if rep != nil {
		held := ""
		if m.Summary.HeldBack > 0 {
			held = " · " + i18n.T(lang, "ui.map.held_back", map[string]string{"size": i18n.Size(lang, m.Summary.HeldBackBytes)})
		}
		fmt.Fprintln(stdout, i18n.T(lang, "ui.map.verdicts", map[string]string{
			"removable": i18n.Size(lang, m.Summary.RemovableBytes), "review": i18n.Size(lang, m.Summary.ReviewBytes), "held": held,
		}))
	}
	if m.Incomplete {
		fmt.Fprintln(stdout, i18n.T(lang, "ui.map.incomplete", nil))
	}
	if m.Unreadable > 0 {
		fmt.Fprintln(stdout, i18n.T(lang, "ui.map.unreadable", map[string]string{"count": fmt.Sprint(m.Unreadable)}))
	}
	if *openNow {
		if err := openTarget(path); err != nil {
			printErr(stderr, err)
		}
		return mapCode
	}
	// Not a terminal (or --no-open / --out): the text treemap, nothing opened.
	fmt.Fprintln(stdout)
	for _, l := range chart.Level(m.Tree, 12, chartStyle(stdout, lang)) {
		fmt.Fprintln(stdout, l)
	}
	return mapCode
}

// markMapProblem fills m.OK and m.Error and returns map's exit code for
// them: 1 when the root or any folder below it could not be listed, or the
// walk or overlay scan is partial. A folder macOS
// privacy protection hides is a folder the walk could not read: its size is
// missing, so the map is partial.
func markMapProblem(m *diskmap.Map) int {
	m.OK, m.Error = true, ""
	switch {
	case m.RootReadError != nil:
		m.Error = "could not list " + m.Root + ": " + m.RootReadError.Error()
	case m.Incomplete:
		m.Error = "the folder walk is partial (it hit its time budget or was cancelled), so sizes may be low"
	case m.Unreadable > 0:
		word := "folders"
		if m.Unreadable == 1 {
			word = "folder"
		}
		m.Error = fmt.Sprintf("the folder walk is partial: %d %s inside could not be read (permissions or macOS privacy protection), so sizes may be low", m.Unreadable, word)
	case m.ScanIncomplete:
		m.Error = "the safety scan is partial (it hit its time budget, was cancelled, or could not read or fetch something), so verdicts may be missing"
	default:
		return 0
	}
	m.OK = false
	if m.RootReadError != nil {
		failErr(m.RootReadError) // recorded as what it is (permission, I/O)
	} else {
		setFailKind(kindIncomplete)
	}
	return 1
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	// The flag package prints one line per parse error, named like every
	// other usage mistake ("bb scan: flag provided but not defined: -bogus"),
	// then calls Usage: busboy's usage line, never Go's "Usage of scan:".
	fs.SetOutput(&flagErrOut{w: stderr, cmd: name})
	fs.Usage = func() {
		usageFail() // a usage mistake, whatever language the message is in
		fmt.Fprint(stderr, usageText(name))
	}
	return fs
}

func writeJSON(w io.Writer, v any) int {
	// A failed crash-recovery step makes any result a failure.
	if m, ok := v.(map[string]any); ok && lastRecoverErr != nil {
		if _, has := m["ok"]; has {
			m["ok"] = false
		}
		if e, _ := m["error"].(string); e == "" {
			m["error"] = "crash recovery failed: " + lastRecoverErr.Error()
		}
		m["recovered"] = recoveredList()
	} else if ok && recoveryRan {
		// Every command that ran recovery reports it in JSON.
		if _, has := m["recovered"]; !has {
			m["recovered"] = recoveredList()
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

// configFailKind records a config load failure's kind: permission when the
// file can't be read, config otherwise. Every path that reports a config
// error (text or JSON, any language) calls it, so they all agree.
func configFailKind(err error) {
	if errKind(err) == kindPermission {
		setFailKind(kindPermission) // the config file can't be read
	} else {
		setFailKind(kindConfig)
	}
}

func printConfigErr(w io.Writer, lang, src string, err error) {
	configFailKind(err)
	if src == "" {
		src = "~/.busboy/config.yaml"
	}
	var es config.Errors
	// The file the error is in: remembered.yaml is named as itself, not as
	// the rule file.
	if errors.As(err, &es) && len(es) > 0 && es[0].Args["source"] == config.RememberedPath() {
		src = "~/.busboy/remembered.yaml"
	}
	fmt.Fprintln(w, i18n.T(lang, "ui.config_error", map[string]string{"source": src}))
	if errors.As(err, &es) {
		for _, e := range es {
			fmt.Fprintln(w, "  - "+i18n.T(lang, e.Key, e.Args))
		}
		return
	}
	fmt.Fprintln(w, "  - "+err.Error())
}

// ghFor builds the GitHub client; tests swap it for a fake.
var ghFor = func(r core.Runner) core.GH { return core.NewGH(r) }

// writeJSONCode prints v as JSON and returns code (1 if printing failed).
func writeJSONCode(w io.Writer, v any, code int) int {
	if writeJSON(w, v) != 0 {
		return 1
	}
	return code
}
