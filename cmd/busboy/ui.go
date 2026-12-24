package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/space"
	"github.com/burgoa-labs/busboy/internal/stats"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// isTTY reports whether w is an interactive terminal.
// The full-screen app hands commands writers that answer for themselves.
func isTTY(w io.Writer) bool {
	if t, ok := w.(interface{ appTTY() bool }); ok {
		return t.appTTY()
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// fancy is true when w is a terminal and NO_COLOR is not set.
func fancy(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return isTTY(w) || os.Getenv("BUSBOY_COLOR") == "always"
}

func termWidth(w io.Writer) int {
	if t, ok := w.(interface{ appWidth() int }); ok {
		return t.appWidth()
	}
	if f, ok := w.(*os.File); ok {
		if c, _, err := term.GetSize(int(f.Fd())); err == nil && c > 0 {
			return c
		}
	}
	return 100
}

// spinner draws a one-line live status on stderr while work runs. It does
// nothing when stderr is not a terminal or NO_COLOR is set.
type spinner struct {
	w    io.Writer
	on   bool
	mu   sync.Mutex
	msg  string
	stop chan struct{}
	done chan struct{}
	poll func() string
	mark core.MeterMark // live files · bytes · rate are counted from here
}

func startSpinner(w io.Writer, msg string) *spinner {
	s := &spinner{w: w, on: fancy(w), msg: msg, stop: make(chan struct{}), done: make(chan struct{}), mark: core.Read.Mark()}
	if !s.on {
		close(s.done)
		return s
	}
	width := termWidth(w)
	go func() {
		defer recordGoroutinePanic()
		defer close(s.done)
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		t := time.NewTicker(90 * time.Millisecond)
		defer t.Stop()
		start := time.Now()
		for i := 0; ; i++ {
			s.mu.Lock()
			m := s.msg
			p := s.poll
			mk := s.mark
			s.mu.Unlock()
			if p != nil {
				if x := p(); x != "" {
					m = x
				}
			}
			if live := core.Read.ProgressText(mk); live != "" {
				m += " · " + live
			}
			line := fmt.Sprintf("%s %s  %.0fs", frames[i%len(frames)], m, time.Since(start).Seconds())
			fmt.Fprintf(s.w, "\r\x1b[K\x1b[36m%s\x1b[0m", output.TruncMiddle(line, width-2))
			select {
			case <-s.stop:
				fmt.Fprint(s.w, "\r\x1b[K")
				return
			case <-t.C:
			}
		}
	}()
	return s
}

func (s *spinner) set(msg string) {
	s.mu.Lock()
	s.msg = msg
	s.mu.Unlock()
}

// resetMeter starts the live files · bytes · rate count again (a new phase).
func (s *spinner) resetMeter() {
	s.mu.Lock()
	s.mark = core.Read.Mark()
	s.mu.Unlock()
}

func (s *spinner) setPoll(f func() string) {
	s.mu.Lock()
	s.poll = f
	s.mu.Unlock()
}

func (s *spinner) end() {
	if s.on {
		close(s.stop)
	}
	<-s.done
}

func shortHome(p string) string {
	if home, _ := os.UserHomeDir(); home != "" && strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// collect runs the safety scan and the read-only folder walk at the same
// time, then the volume probe. It is what map and storage share.
type collected struct {
	m   *diskmap.Map
	rep *scan.Report
	st  *storage.Report
}

func collect(root string, cfg *config.Config, doScan_ bool, roots []string, lang string, depth int, budget time.Duration, sp *spinner) (*collected, error) {
	return collectCtx(scanCtx, root, cfg, doScan_, roots, lang, depth, budget, sp)
}

// collectCtx is collect under ctx: cancelling it stops the scan and the
// walk (an MCP client that cancels).
func collectCtx(ctx context.Context, root string, cfg *config.Config, doScan_ bool, roots []string, lang string, depth int, budget time.Duration, sp *spinner) (*collected, error) {
	var out collected
	var items []core.Item
	var scanErr error
	var wg sync.WaitGroup
	var scanMsg sync.Mutex
	scanStatus := ""
	if doScan_ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recordGoroutinePanic()
			r := core.RealRunner{}
			out.rep, scanErr = scan.Run(ctx, scan.Options{Config: cfg, Roots: roots, Runner: r, GH: ghFor(r),
				Procs: procLister(r), Lang: lang, Budget: budget, RecentDays: wtRecentDays(),
				Progress: func(s string) { scanMsg.Lock(); scanStatus = s; scanMsg.Unlock() }})
			if out.rep != nil {
				output.Localize(out.rep, lang)
				markHeldBack(out.rep)
			}
		}()
	}
	// The walk does not need the scan's pins up front: verdicts attach to the
	// nodes the walk keeps (pins only protect tiny items from the roll-up).
	opt := diskmap.DefaultOptions()
	opt.Config, opt.Depth, opt.Budget = cfg, depth, budget
	opt.Progress = &diskmap.Progress{}
	opt.Measure = storage.MeasurePaths()
	var mapping atomic.Bool
	if !doScan_ {
		mapping.Store(true)
	}
	sp.setPoll(func() string {
		scanMsg.Lock()
		ss := scanStatus
		scanMsg.Unlock()
		if mapping.Load() {
			return fmt.Sprintf("🔍 Mapping %s…", output.TruncMiddle(shortHome(opt.Progress.Current()), 44))
		}
		if ss != "" {
			ss = strings.TrimPrefix(strings.TrimPrefix(ss, "Sizing "), "Checking ")
			return "🛡️ Checking " + output.TruncMiddle(shortHome(ss), 44) + "…"
		}
		return "🛡️ Checking what's safe…"
	})
	wg.Wait()
	// The map walk is a new phase: count its files and bytes from zero.
	mapping.Store(true)
	sp.resetMeter()
	if scanErr != nil {
		return nil, scanErr
	}
	if out.rep != nil {
		items = out.rep.Items
		opt.Pins = diskmap.PinsFor(root, items)
	}
	m, err := diskmap.Build(ctx, root, opt)
	if err != nil {
		return nil, err
	}
	if out.rep != nil {
		diskmap.Overlay(m, items)
		m.ScanIncomplete = out.rep.Incomplete
		if m.ByType != nil {
			m.ByType.AttachVerdicts(items)
		}
	}
	m.Holding = clean.HoldingRoot()
	out.m = m
	sp.setPoll(nil)
	sp.set("💽 Reading volume sizes…")
	out.st = buildStorage(m, root, sp)
	if out.rep != nil && out.st != nil {
		t := out.rep.Totals
		out.st.ScanTotals = &storage.ScanTotals{
			SafeBytes: t.SafeToClearBytes, SafeItems: t.SafeToClear, HeldBackBytes: t.HeldBackBytes, HeldBackItems: t.HeldBack,
			ReviewBytes: t.BytesByVerdict[string(core.Review)], ReviewItems: t.ByVerdict[string(core.Review)],
			KeepBytes: t.BytesByVerdict[string(core.Keep)], KeepItems: t.ByVerdict[string(core.Keep)],
		}
	}
	m.Storage = out.st
	m.Stats = stats.Build(time.Now())
	return &out, nil
}

func commas(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// buildStorage reads volume numbers (never walking other volumes) and sizes
// the macOS categories, reusing the map walk where it covered the folder.
func buildStorage(m *diskmap.Map, root string, sp *spinner) *storage.Report {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	vols, apfs, notes := probeVolumes(ctx)
	sizes := map[string]storage.Size{}
	for _, p := range storage.MeasurePaths() {
		if m != nil {
			if ms, ok := m.Measured[p]; ok && ms.Found {
				sizes[p] = storage.Size{Bytes: ms.Size, Unreadable: ms.Unreadable, Partial: ms.Partial}
				continue
			}
		}
		if strings.HasPrefix(p, "/Volumes/") { // never another volume
			continue
		}
		sp.set("📏 Measuring " + shortHome(p) + "…")
		sizes[p] = storage.DU(ctx, p, storage.DeviceOf(p))
	}
	st := storage.Compose(storage.Inputs{Volumes: vols, BootAPFS: apfs, Sizes: sizes})
	st.OK = true // a caller that knows the walk was partial says so
	// A category that could be measured only in part makes the report
	// partial, on --quick too. A folder macOS locks (no Full
	// Disk Access) is shown as locked, not measured, and is not partial.
	var partial []string
	for p, sz := range sizes {
		if sz.Partial && !sz.Unreadable {
			partial = append(partial, shortHome(p))
		}
	}
	if len(partial) > 0 {
		sort.Strings(partial)
		st.OK, st.Incomplete = false, true
		st.Error = "storage is partial: " + strings.Join(partial, ", ") + " could be measured only in part"
	}
	st.Notes = append(st.Notes, notes...)
	if sw, ok := space.SwapUsage(); ok {
		st.Swap = &storage.Swap{UsedBytes: sw.Used, TotalBytes: sw.Total, Note: storage.SwapNote}
	}
	for i := range st.Volumes { // allowed other volumes: report only, and only on a full (non-quick) run
		v := &st.Volumes[i]
		if v.Boot || allowedVolumeOf(v.Mount) != filepath.Clean(v.Mount) {
			continue
		}
		v.Allowed = true
		if m != nil {
			sp.set("💽 Reading " + v.Name + " (allowed, report only)…")
			c, cancel := context.WithTimeout(ctx, 45*time.Second)
			v.Top, v.TopPartial = storage.Tops(c, v.Mount, 8)
			cancel()
		}
	}
	if m != nil && m.ByType != nil {
		st.BusboyRoot = m.Root
		for _, g := range m.ByType.Groups {
			if g.Size <= 0 {
				continue
			}
			st.Busboy = append(st.Busboy, storage.Group{ID: g.ID, Label: g.Label, Emoji: storage.GroupEmoji(g.ID), Bytes: g.Size,
				Removable: g.ByVerdict["removable"], Review: g.ByVerdict["review"]})
		}
		sort.SliceStable(st.Busboy, func(i, j int) bool { return st.Busboy[i].Bytes > st.Busboy[j].Bytes })
	}
	return st
}

// ---- busboy storage ----

func runStorage(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("storage", stderr)
	asJSON := fs.Bool("json", false, "print the storage report as JSON")
	quick := fs.Bool("quick", false, "skip the safe-to-clear check (faster)")
	byType := fs.Bool("by-type", false, "show the By type chart (caches, dependencies, Docker…) with the biggest items")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	langFlag := fs.String("lang", "", "en or es")
	if !parseCmd(fs, args, stdout, storage.SchemaVersion) {
		return 2
	}
	if !noPositionals(fs, stdout, storage.SchemaVersion, *asJSON) {
		return 2
	}
	lang := i18n.Detect(*langFlag)
	usageChecked()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return configJSONErr(stdout, stderr, storage.SchemaVersion, *asJSON, lang, *cfgPath, err)
	}
	// Allowed volumes and protections come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "storage", storage.SchemaVersion, *asJSON); stop {
		return code
	}
	sp := startSpinner(stderr, "💽 Reading volumes…")
	var st *storage.Report
	var bt *diskmap.ByType
	btRoot := ""
	problem := ""
	if *quick && !*byType {
		st = buildStorage(nil, "", sp)
	} else {
		// --quick --by-type walks home for the chart but skips the safety
		// scan.
		home, _ := os.UserHomeDir()
		c, err := collect(core.Canonical(home), cfg, !*quick, nil, lang, 6, 90*time.Second, sp)
		if err != nil {
			sp.end()
			if *asJSON {
				return failJSON(stdout, storage.SchemaVersion, err.Error(), 1)
			}
			printErr(stderr, err)
			return 1
		}
		st, bt, btRoot = c.st, c.m.ByType, c.m.Root
		// An unreadable home or a partial walk or scan is marked partial and
		// exits 1.
		if markMapProblem(c.m) != 0 {
			problem = c.m.Error
		}
	}
	sp.end()
	if problem == "" && st.Incomplete {
		problem = st.Error
	}
	st.OK = problem == ""
	st.Incomplete, st.Error = problem != "", problem
	code := 0
	if problem != "" {
		setFailKind(kindIncomplete)
		code = 1
		if !*asJSON {
			defer fmt.Fprintln(stderr, prog()+" storage: "+problem)
		}
	}
	if *byType {
		if *asJSON {
			// Its own schema, with the same ok, incomplete and error.
			wrote := writeJSON(stdout, struct {
				Schema     string `json:"schema"`
				OK         bool   `json:"ok"`
				Incomplete bool   `json:"incomplete"`
				Error      string `json:"error,omitempty"`
				*diskmap.ByType
			}{storageByTypeSchema, st.OK, st.Incomplete, problem, bt})
			return max(wrote, code)
		}
		for _, l := range chart.ByType(bt, btRoot, 3, chartStyle(stdout, lang)) {
			fmt.Fprintln(stdout, l)
		}
		return code
	}
	if *asJSON {
		return max(writeJSON(stdout, st), code)
	}
	printStorage(stdout, st, lang, output.Style{Color: fancy(stdout), Width: termWidth(stdout)})
	return code
}

// storageByTypeSchema names storage --by-type --json.
const storageByTypeSchema = "busboy.storage.bytype.v1"

func rgbFG(c layout.RGB) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", int(c[0]), int(c[1]), int(c[2]))
}
func rgbBG(c layout.RGB) string {
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", int(c[0]), int(c[1]), int(c[2]))
}

// Category colours shared with the HTML page (same hex values).
var catColor = map[string]layout.RGB{
	"applications": {91, 141, 239}, "documents": {242, 166, 64}, "developer": {155, 109, 215}, "mail": {77, 182, 172},
	"messages": {98, 196, 98}, "photos": {236, 112, 99}, "icloud": {93, 173, 226}, "macos": {150, 156, 166},
	"system_data": {108, 114, 124},
}

func chartStyle(w io.Writer, lang string) chart.Style {
	cs := chart.Plain(termWidth(w))
	if fancy(w) {
		cs = chart.Terminal(termWidth(w))
	}
	cs.Lang = lang
	return cs
}

func printStorage(w io.Writer, st *storage.Report, lang string, s output.Style) {
	cs := chart.Plain(s.Width)
	if s.Color {
		cs = chart.Terminal(s.Width)
	}
	cs.Lang = lang
	fmt.Fprintln(w, cs.Title("💾", "Storage"))
	fmt.Fprintln(w)
	for _, l := range chart.Storage(st, cs) {
		fmt.Fprintln(w, l)
	}
	fmt.Fprintln(w)
	for _, v := range st.Volumes {
		if !v.Allowed || len(v.Top) == 0 {
			continue
		}
		fmt.Fprintln(w, v.Name+" · allowed, report only")
		for _, f := range v.Top {
			fmt.Fprintf(w, "  %10s  %s\n", core.HumanBytes(f.Bytes), f.Name)
		}
		fmt.Fprintln(w)
	}
	if st.Swap != nil {
		fmt.Fprintln(w, cs.Dim(fmt.Sprintf("Swap: %s used of %s (info only) · %s", core.HumanBytes(st.Swap.UsedBytes), core.HumanBytes(st.Swap.TotalBytes), storage.SwapNote)))
	}
	for _, n := range st.Notes {
		fmt.Fprintln(w, cs.Dim("note: "+n))
	}
	fmt.Fprintln(w, cs.Dim("Read-only: nothing was moved or deleted. ≈ = busboy's own count of the files in those folders."))
}

type seg struct {
	n int64
	c layout.RGB
	r rune
}

func bar(segs []seg, total int64, width int, color bool) string {
	if total <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for i, s := range segs {
		n := int(math.Round(float64(s.n) / float64(total) * float64(width)))
		if s.n > 0 && n == 0 {
			n = 1
		}
		if i == len(segs)-1 || used+n > width {
			n = width - used
		}
		if n < 0 {
			n = 0
		}
		used += n
		if color {
			b.WriteString(rgbFG(s.c) + strings.Repeat(string(s.r), n) + "\x1b[0m")
		} else {
			ch := "#"
			if s.r == '▒' {
				ch = "+"
			} else if s.r == '░' {
				ch = "."
			}
			b.WriteString(strings.Repeat(ch, n))
		}
	}
	return b.String()
}

// ---- busboy tree: the treemap drawn in the terminal ----

func runTree(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("tree", stderr)
	rows := fs.Int("rows", 0, "treemap height in lines (default: fits the terminal)")
	frame := fs.String("frame", "", "draw one colour frame of this size (e.g. 120x34) and exit")
	keys := fs.String("keys", "", "with --frame: keys to press first (\\r = Enter, \\e = Esc)")
	budget := fs.Duration("budget", 90*time.Second, "time budget for the folder walk")
	if !parseCmd(fs, args, stdout, "") { // flags may follow the folder
		return 2
	}
	if !maxPositionals(fs, 1, stdout, "", false) {
		return 2
	}
	root := "~"
	if fs.NArg() == 1 {
		root = fs.Arg(0)
	}
	// Followed like the system follows it, never cleaned lexically: a root that can't be followed keeps its "..", so the checks
	// below fail on it.
	root = core.Canonical(root)
	usageChecked()
	// Allowed volumes come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "tree", "", false); stop {
		return code
	}
	// Same rule as busboy map: another volume is walked only when the user allowed it.
	if _, err := mapVolumeCheck(root); err != nil {
		printErr(stderr, err)
		return 2
	}
	sp := startSpinner(stderr, "🔍 Mapping "+shortHome(root)+"…")
	opt := diskmap.DefaultOptions()
	opt.Config, opt.Budget = config.Default(), *budget
	opt.Progress = &diskmap.Progress{}
	opt.Measure = storage.MeasurePaths()
	sp.setPoll(func() string {
		return fmt.Sprintf("🔍 Mapping %s…", output.TruncMiddle(shortHome(opt.Progress.Current()), 50))
	})
	m, err := diskmap.Build(scanCtx, root, opt)
	sp.end()
	if err != nil {
		printErr(stderr, err)
		return 1
	}
	// A root that can't be listed is a failure, not an empty tree; a partial
	// walk says so and exits 1, after the view.
	code := markMapProblem(m)
	if m.RootReadError != nil {
		fmt.Fprintln(stderr, prog()+" tree: "+m.Error)
		return 1
	}
	if code != 0 {
		defer fmt.Fprintln(stderr, prog()+" tree: "+m.Error+".")
	}
	v := newTreeView(m)
	v.rows = *rows
	if code != 0 {
		v.warn = m.Error // shown while the view is open, not only after
	}
	if *frame != "" {
		if strings.ContainsAny(*keys, "\t23") {
			v.setStorage(buildStorage(m, root, startSpinner(io.Discard, "")))
		}
		W, H := 120, 34
		fmt.Sscanf(*frame, "%dx%d", &W, &H)
		if *rows > 0 {
			H = *rows + 4 // --rows sets the treemap height in a frame capture too
		}
		k := strings.NewReplacer("\\r", "\r", "\\e", "\x1b").Replace(*keys)
		v.frame(W, H)
		for _, part := range splitKeys(k) {
			v.key(part)
			v.frame(W, H)
		}
		fmt.Fprint(stdout, v.frame(W, H))
		return code
	}
	in, okIn := os.Stdin, isTTY(os.Stdin)
	if fancy(stdout) && okIn {
		go func() {
			defer recordGoroutinePanic()
			v.setStorage(buildStorage(m, root, startSpinner(io.Discard, "")))
		}()
		if err := v.interactive(in, stdout); err != nil {
			printErr(stderr, err)
			return 1
		}
		return code
	}
	if fancy(stdout) {
		W := termWidth(stdout)
		if *rows > 0 {
			fmt.Fprint(stdout, v.frame(W, *rows+4))
		} else {
			fmt.Fprint(stdout, v.frame(W, 34))
		}
		return code
	}
	printRanked(stdout, m)
	return code
}

// splitKeys turns a key string into presses (escape sequences stay whole).
func splitKeys(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+2 < len(s) && s[i+1] == '[' {
			out = append(out, s[i:i+3])
			i += 3
			continue
		}
		out = append(out, s[i:i+1])
		i++
	}
	return out
}

// printRanked is the plain view for pipes: biggest first with size bars.
func printRanked(w io.Writer, m *diskmap.Map) {
	fmt.Fprintf(w, "%s  %s\n", shortHome(m.Root), i18n.Size("en", m.TotalSize))
	tiles := diskmap.LevelTiles(m.Tree.Children, 12, false)
	for _, t := range tiles {
		n := int(float64(t.Size) / float64(m.TotalSize) * 30)
		fmt.Fprintf(w, "  %9s  %-30s %s\n", i18n.Size("en", t.Size), strings.Repeat("#", n), t.Name)
	}
}

type cell struct {
	r      string
	fg, bg layout.RGB
	bold   bool
	skip   bool
}

func pct(a, b int64) string {
	if b == 0 {
		return ""
	}
	p := float64(a) / float64(b) * 100
	if p >= 10 {
		return fmt.Sprintf("%.0f%%", p)
	}
	return fmt.Sprintf("%.1f%%", p)
}
