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

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/docker"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
)

// ---------- crash recovery ----------

// lastRecovered is what recoverHolding fixed this run (status --json shows it).
var lastRecovered []clean.Recovery

// recoverHolding resolves batches left half-done by an interrupted run and
// says so on stderr. It never moves user files; it only finishes or rolls
// back busboy's own journal entries.
// With asJSON it prints nothing, so a JSON run's output is only its JSON;
// lastRecovered still has what it fixed.
// lastRecoverErr is a crash-recovery step of this command that failed.
var lastRecoverErr error

// recoveryRan: this command ran crash recovery, so its JSON carries the
// recovered list, success or not.
var recoveryRan bool

func recoverHolding(stderr io.Writer, asJSON bool) {
	if asJSON {
		stderr = io.Discard
	}
	rs, err := clean.Recover(context.Background(), core.RealRunner{})
	lastRecovered = rs
	recoveryRan = true
	if err != nil {
		// Reported, and the command exits 1: see run and writeJSON.
		lastRecoverErr = err
		setFailKind(kindOther)
		fmt.Fprintln(stderr, prog()+": crash recovery failed: "+err.Error())
	}
	for _, r := range rs {
		if r.Action == "failed" {
			lastRecoverErr = errors.New("crash recovery could not finish a repair: " + r.Why)
		}
	}
	if err != nil {
		return
	}
	for _, r := range rs {
		where := r.Path
		if where == "" {
			where = "batch " + r.Batch
		} else {
			where = shortHome(where)
		}
		fmt.Fprintf(stderr, "%s: recovered an interrupted run: %s %s (%s)\n", prog(), strings.ReplaceAll(r.Action, "_", " "), where, r.Why)
	}
}

// Commands that read or change holding (status, now, quick, clean, rm, undo,
// restore, empty, done, history, stats) run crash recovery first: each calls
// recoverHolding once its arguments are known to be good, so a usage mistake
// changes nothing.

// ---------- holding expiry ----------

type expiryInfo struct {
	Days    int      `json:"holding_days"`
	Batches int      `json:"batches"`
	Items   int      `json:"items"`
	Bytes   int64    `json:"bytes"`
	IDs     []string `json:"ids"`
	Auto    bool     `json:"auto_empty_expired"`
}

func holdingExpiry(bs []clean.Batch, now time.Time) expiryInfo {
	st := loadSettings()
	e := expiryInfo{Days: st.HoldingDays, IDs: []string{}, Auto: st.AutoEmptyExpired}
	for _, b := range clean.Expired(bs, st.HoldingDays, now) {
		e.Batches++
		e.Items += len(b.Items)
		e.Bytes += b.Bytes()
		e.IDs = append(e.IDs, b.ID)
	}
	return e
}

func expiresText(b clean.Batch, days int, now time.Time) string {
	at := b.ExpiresAt(days)
	if at.IsZero() {
		return "never expires"
	}
	if !now.Before(at) {
		return "expired"
	}
	d := at.Sub(now)
	if d < 24*time.Hour {
		return fmt.Sprintf("expires in %dh", int(d.Hours())+1)
	}
	return fmt.Sprintf("expires in %dd", int(d.Hours()/24)+1)
}

// expiredReminder is the auto-empty reminder: with
// auto_empty_expired on, quick and done only say what expired and how to
// delete it. Nothing is ever deleted without a confirmed bb empty.
type expiredReminder struct {
	Count int      `json:"count"`
	Bytes int64    `json:"bytes"`
	IDs   []string `json:"ids"`
	Text  string   `json:"text"`
}

// remindExpired returns the reminder (nil when auto_empty_expired is off or
// nothing expired) and prints it unless quiet.
func remindExpired(w io.Writer, quiet bool) *expiredReminder {
	st := loadSettings()
	if !st.AutoEmptyExpired || st.HoldingDays <= 0 {
		return nil
	}
	bs, err := clean.Batches()
	if err != nil {
		return nil
	}
	exp := clean.Expired(bs, st.HoldingDays, time.Now())
	if len(exp) == 0 {
		return nil
	}
	r := &expiredReminder{Count: len(exp), IDs: []string{}}
	for _, b := range exp {
		r.Bytes += b.Bytes()
		r.IDs = append(r.IDs, b.ID)
	}
	r.Text = fmt.Sprintf("%d %s expired (%s). Run %s empty --expired to delete them.", r.Count, plural(r.Count, "batch"), i18n.Size(i18n.Detect(""), r.Bytes), prog())
	if !quiet {
		pp := pal{fancy(w)}
		fmt.Fprintln(w, pp.c(cBold, pp.em("⏰")+r.Text))
		fmt.Fprintln(w)
	}
	return r
}

// ---------- typed confirmation ----------

// typedConfirm asks for the exact text "remove N items" before clean moves
// anything. It is a speed bump against mistakes, not a defense against a
// hostile agent with a shell (--yes still exists for scripts on purpose).
func typedConfirm(w io.Writer, n int, size string) bool {
	want := typedPhrase(n)
	fmt.Fprintf(w, "Move %d %s (%s) to the holding folder? Type \"%s\" to confirm: ", n, plural(n, "item"), size, want)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	return typedMatches(line, n)
}

// ---------- history ----------

func runHistory(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("history", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	limit := fs.Int("limit", 30, "how many events (0 = all)")
	all := fs.Bool("all", false, "also show skips, warnings and recovery notes")
	if !parseCmd(fs, args, stdout, "busboy.history.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.history.v1", *asJSON) {
		return 2
	}
	usageChecked()
	recoverHolding(stderr, *asJSON)
	evs, skipped, err := readHistoryChecked(*all)
	if err != nil && len(evs) == 0 {
		// A log that can't be opened or read is an error, never "no
		// history yet".
		failErr(err)
		msg := "the cleanup log " + shortHome(clean.LogPath()) + " could not be read: " + err.Error()
		if *asJSON {
			return writeJSONCode(stdout, map[string]any{"schema": "busboy.history.v1", "ok": false, "error": msg, "log": clean.LogPath(), "count": 0, "events": []historyEvent{}, "skipped_lines": skipped, "recovered": recoveredList()}, 1)
		}
		fmt.Fprintln(stderr, prog()+" history: "+msg)
		return 1
	}
	if *limit > 0 && len(evs) > *limit {
		evs = evs[:*limit]
	}
	// Lines that don't parse and holding that can't be read fail history: the events that could be read are still shown.
	var problems []string
	if err != nil {
		// Read partway: the events before the error are still shown.
		problems = append(problems, "the cleanup log "+shortHome(clean.LogPath())+" could not be read to the end: "+err.Error())
	}
	if skipped > 0 {
		problems = append(problems, fmt.Sprintf("%d %s of the cleanup log %s could not be parsed and %s skipped", skipped, plural(skipped, "line"), shortHome(clean.LogPath()), map[bool]string{true: "was", false: "were"}[skipped == 1]))
	}
	unreadable := []clean.Unreadable{}
	if _, herr := clean.Batches(); herr != nil {
		var ue *clean.ErrUnreadable
		if errors.As(herr, &ue) {
			unreadable = ue.Batches
		}
		problems = append(problems, herr.Error())
	}
	code := 0
	if len(problems) > 0 {
		setFailKind(kindOther)
		code = 1
	}
	if *asJSON {
		m := map[string]any{"schema": "busboy.history.v1", "ok": code == 0, "log": clean.LogPath(), "count": len(evs), "events": evs, "skipped_lines": skipped, "unreadable": unreadable, "recovered": recoveredList()}
		if code != 0 {
			m["error"] = strings.Join(problems, "; ")
		}
		return writeJSONCode(stdout, m, code)
	}
	for _, p := range problems {
		fmt.Fprintln(stderr, prog()+" history: "+p)
	}
	pp := pal{fancy(stdout)}
	lang := i18n.Detect("")
	width := termWidth(stdout)
	if width < 60 {
		width = 100
	}
	if len(evs) == 0 {
		if code == 0 {
			fmt.Fprintln(stdout, pp.em("📜")+"No history yet. Moves, restores and empties are logged in ~/.busboy/clean.log.")
		}
		return code
	}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("📜")+fmt.Sprintf("%s history · newest first · %d %s", prog(), len(evs), plural(len(evs), "event"))))
	fmt.Fprintln(stdout)
	for _, e := range evs {
		size := ""
		if e.Bytes > 0 {
			size = i18n.Size(lang, e.Bytes)
		}
		what := shortHome(e.Path)
		if what == "" {
			what = "batch " + e.Batch
			if e.Items > 0 {
				what += fmt.Sprintf(" (%d %s)", e.Items, plural(e.Items, "item"))
			}
		}
		col := cDim
		switch e.Verb {
		case "moved":
			col = cGreen
		case "restored":
			col = cCyan
		case "deleted", "emptied":
			col = cRed
		case "skipped", "warning", "restore failed":
			col = cAmber
		}
		via := ""
		if e.Via != "" {
			via = " · " + e.Via
		}
		if e.Chosen {
			via += " · chosen by you"
		}
		fmt.Fprintf(stdout, "  %s  %s  %9s  %s%s\n", pp.c(cDim, e.Time.Local().Format("Jan 02 15:04 MST")), pp.c(col, fmt.Sprintf("%-14s", e.Verb)), size,
			output.TruncMiddle(what, width-50), pp.c(cDim, via))
		if e.Why != "" && *all {
			fmt.Fprintln(stdout, pp.c(cDim, "                       └ "+output.TruncMiddle(e.Why, width-26)))
		}
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, pp.c(cDim, "  Full log: "+shortHome(clean.LogPath())+" · Undo the last batch: "+prog()+" undo"))
	return code
}

type historyEvent struct {
	Time   time.Time `json:"time"`
	Action string    `json:"action"`
	Verb   string    `json:"verb"`
	Batch  string    `json:"batch,omitempty"`
	Path   string    `json:"path,omitempty"`
	Bytes  int64     `json:"bytes,omitempty"`
	Items  int       `json:"items,omitempty"`
	Via    string    `json:"via,omitempty"`
	Why    string    `json:"why,omitempty"`
	Chosen bool      `json:"chosen,omitempty"`
}

var historyVerbs = map[string]string{"move": "moved", "restore": "restored", "restore_failed": "restore failed", "empty": "emptied",
	"empty_partial": "emptied (part)", "empty_finish": "finished delete", "empty_item": "deleted", "empty_gone": "already gone", "skip": "skipped", "warn": "warning", "recover": "recovered", "recover_rollback": "rolled back"}

var historyNoise = map[string]bool{"skip": true, "warn": true, "recover": true, "recover_rollback": true}

// readHistory reads ~/.busboy/clean.log newest first.
func readHistory(all bool) []historyEvent {
	out, _, _ := readHistoryChecked(all)
	return out
}

// readHistoryChecked is readHistory plus the number of lines that did not
// parse and any error opening or reading the log (a missing log is none).
func readHistoryChecked(all bool) (out []historyEvent, skipped int, err error) {
	out = []historyEvent{}
	f, err := os.Open(clean.LogPath())
	if errors.Is(err, os.ErrNotExist) {
		return out, 0, nil
	}
	if err != nil {
		return out, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			skipped++
			continue
		}
		act, isStr := m["action"].(string)
		if m == nil || !isStr || act == "" {
			// null, or an event with no action: not an event history can show.
			skipped++
			continue
		}
		verb, ok := historyVerbs[act]
		if !ok || (!all && historyNoise[act]) {
			continue
		}
		ts, _ := m["time"].(string)
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			skipped++ // a line without a readable time is not shown: count it
			continue
		}
		e := historyEvent{Time: t, Action: act, Verb: verb}
		e.Batch, _ = m["batch"].(string)
		e.Path, _ = m["path"].(string)
		e.Via, _ = m["via"].(string)
		e.Why, _ = m["why"].(string)
		if k, _ := m["kind"].(string); (k == "chosen" || k == "remembered") && act == "move" {
			e.Chosen = true // A path the user chose, also when moved again as a remembered item
		}
		if act == "recover" {
			if r, _ := m["result"].(string); r != "" {
				e.Verb = "recovered: " + strings.ReplaceAll(r, "_", " ")
			}
		}
		if b, ok := m["bytes"].(float64); ok {
			e.Bytes = int64(b)
		}
		if n, ok := m["items"].(float64); ok {
			e.Items = int(n)
		}
		out = append(out, e)
	}
	// A read error after some lines keeps the events read so far.
	scanErr := sc.Err()
	defer func() {
		if err == nil {
			err = scanErr
		}
	}()
	// Newest first; events logged in the same second keep log order, reversed.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, skipped, nil
}

// ---------- docker ----------

// dockerProbe is swappable for tests (never call the real docker in tests).
var dockerProbe = func(ctx context.Context, detail bool, timeout time.Duration) docker.Report {
	return docker.Probe(ctx, docker.Options{Runner: core.RealRunner{Timeout: timeout + 5*time.Second, KillGroup: true}, Timeout: timeout, Detail: detail})
}

func runDocker(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("docker", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	all := fs.Bool("all", false, "list every image, container and volume")
	timeout := fs.Duration("timeout", 15*time.Second, "how long to wait for each Docker call")
	if !parseCmd(fs, args, stdout, docker.Schema) {
		return 2
	}
	if !noPositionals(fs, stdout, docker.Schema, *asJSON) {
		return 2
	}
	usageChecked()
	spOut := stderr
	if *asJSON {
		spOut = io.Discard
	}
	sp := startSpinner(spOut, "🐳 Asking Docker…")
	r := dockerProbe(context.Background(), true, *timeout)
	sp.end()
	// An error or timeout talking to Docker, a failed docker system df or
	// missing Compose details: the report is still printed, marked
	// incomplete, and the exit code is 1.
	code := 0
	if r.Incomplete {
		setFailKind(kindIncomplete)
		code = 1
	}
	if *asJSON {
		return max(writeJSON(stdout, r), code)
	}
	printDocker(stdout, r, *all)
	for _, w := range r.Warnings {
		fmt.Fprintln(stderr, prog()+" docker: warning: "+w)
	}
	if code != 0 {
		fmt.Fprintln(stderr, prog()+" docker: "+r.Error)
	}
	return code
}

func printDocker(w io.Writer, r docker.Report, all bool) {
	pp := pal{fancy(w)}
	lang := i18n.Detect("")
	sz := func(n int64) string { return i18n.Size(lang, n) }
	head := prog() + " docker"
	if r.State == docker.StateOK {
		head += " · running"
	}
	if r.ServerVersion != "" {
		head += " · Docker " + r.ServerVersion
	}
	if r.OS != "" {
		head += " · " + r.OS
	}
	fmt.Fprintln(w, pp.c(cBold, pp.em("🐳")+head))
	fmt.Fprintln(w)
	if r.State != docker.StateOK {
		fmt.Fprintln(w, "  "+r.Note)
		if h := r.HostDisk; h != nil && h.LimitBytes > 0 {
			fmt.Fprintf(w, "  Disk image  %s: %s on disk of %s limit\n", shortHome(h.Image), sz(h.OnDiskBytes), sz(h.LimitBytes))
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cDim, "  "+docker.ReadOnlyNote))
		return
	}
	if r.DataRoot != "" {
		if h := r.HostDisk; h != nil {
			loc := h.Image
			if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(loc, home+"/") {
				loc = "~" + loc[len(home):]
			}
			fmt.Fprintf(w, "  %-12s %s\n", "Disk image", loc)
			if h.LimitBytes > 0 {
				fmt.Fprintf(w, "  %-12s %s of %s limit%s\n", "On disk", pp.c(cBold, sz(h.OnDiskBytes)), sz(h.LimitBytes),
					pp.c(cDim, " (Docker.raw grows as Docker stores more, up to the limit)"))
			} else if h.Note != "" {
				fmt.Fprintf(w, "  %-12s %s\n", "", pp.c(cDim, h.Note))
			}
		}
		fmt.Fprintf(w, "  %-12s %s\n", "Data root", r.DataRoot+pp.c(cDim, " (inside Docker's VM, as Docker reports it)"))
	}
	fmt.Fprintf(w, "  %-12s %s\n", "Uses", pp.c(cBold, sz(r.TotalBytes)))
	fmt.Fprintf(w, "  %-12s %s\n", "Reclaimable", pp.c(cBold+cGreen, sz(r.ReclaimableBytes))+pp.c(cDim, " (Docker's estimate for unused data)"))
	fmt.Fprintln(w)
	fmt.Fprintln(w, pp.c(cBold, fmt.Sprintf("  %-14s %6s %7s %10s %12s", "Type", "Count", "In use", "Size", "Reclaimable")))
	for _, t := range r.Types {
		fmt.Fprintf(w, "  %-14s %6d %7d %10s %12s\n", t.Type, t.Total, t.Active, sz(t.Size), sz(t.Reclaimable))
	}
	fmt.Fprintln(w, pp.c(cDim, "  Reclaimable everywhere here is "+docker.ReclaimableMeans+"."))
	n := 5
	if all {
		n = 1 << 30
	}
	if len(r.Images) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cBold, "  Biggest images"))
		for i, im := range r.Images {
			if i >= n {
				fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("  … %d more (bb docker --all)", len(r.Images)-n)))
				break
			}
			use := "unused"
			if im.Containers > 0 {
				use = fmt.Sprintf("used by %d %s", im.Containers, plural(im.Containers, "container"))
			}
			name := im.Repository + ":" + im.Tag
			if im.Repository == "<none>" || im.Repository == "" {
				name = "<untagged> " + im.ID
			}
			fmt.Fprintf(w, "  %10s  %s  %s\n", sz(im.Size), name, pp.c(cDim, use))
		}
		var unused, imgReclaim int64
		for _, im := range r.Images {
			if im.Containers == 0 {
				unused += im.Size
			}
		}
		for _, t := range r.Types {
			if strings.EqualFold(t.Type, "Images") {
				imgReclaim = t.Reclaimable
			}
		}
		if unused > imgReclaim {
			fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("  Unused images total %s including shared layers. Docker estimates removing them frees %s.", sz(unused), sz(imgReclaim))))
		}
	}
	if len(r.Volumes) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cBold, "  Volumes"))
		for i, v := range r.Volumes {
			if i >= n {
				fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("  … %d more", len(r.Volumes)-n)))
				break
			}
			use := "no container uses it"
			if v.Links > 0 {
				use = fmt.Sprintf("used by %d", v.Links)
			}
			fmt.Fprintf(w, "  %10s  %s  %s\n", sz(v.Size), v.Name, pp.c(cDim, use))
		}
	}
	if len(r.Containers) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cBold, "  Containers"))
		for i, c := range r.Containers {
			if i >= n {
				fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("  … %d more", len(r.Containers)-n)))
				break
			}
			fmt.Fprintf(w, "  %10s  %s  %s\n", sz(c.Size), c.Name, pp.c(cDim, c.Image+" · "+c.Status))
		}
	}
	if len(r.Projects) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cBold, "  Compose projects"))
		fmt.Fprintln(w, pp.c(cDim, fmt.Sprintf("  %-28s %14s %12s %12s %10s %12s", "Project", "Images", "Containers", "Volumes", "Total", "Unused")))
		for _, pr := range r.Projects {
			name := pr.Name
			fmt.Fprintf(w, "  %-28s %14s %12s %12s %10s %12s\n", name,
				fmt.Sprintf("%d · %s", pr.Images, sz(pr.ImagesBytes)),
				fmt.Sprintf("%d · %s", pr.Containers, sz(pr.ContainersBytes)),
				fmt.Sprintf("%d · %s", pr.Volumes, sz(pr.VolumesBytes)),
				sz(pr.TotalBytes), sz(pr.UnusedBytes))
		}
		fmt.Fprintln(w, pp.c(cDim, "  Grouped by the com.docker.compose.project label. Build cache has no project label, so it is only in the totals."))
		fmt.Fprintln(w, pp.c(cDim, "  Unused adds up the full sizes of unused images, stopped containers and unused volumes."))
		fmt.Fprintln(w, pp.c(cDim, "  Reclaimable above uses Docker's estimates, which account for shared image layers."))
	}
	if r.BuildCacheItems > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s  %d entries, %s\n", pp.c(cBold, "Build cache"), r.BuildCacheItems, sz(r.BuildCacheBytes))
	}
	fmt.Fprintln(w)
	if len(r.Suggestions) == 0 {
		fmt.Fprintln(w, "  Nothing reclaimable right now.")
	} else {
		fmt.Fprintln(w, pp.c(cBold, "  Commands you can run (busboy never runs these)"))
		for _, s := range r.Suggestions {
			frees := ""
			if s.Frees > 0 {
				frees = "up to " + sz(s.Frees) + " · "
			}
			fmt.Fprintf(w, "    %s\n", pp.c(cCyan, s.Command))
			fmt.Fprintln(w, pp.c(cDim, "      "+frees+s.What+"; "+s.Caution))
		}
	}
	if r.Note != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, pp.c(cDim, "  "+r.Note))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, pp.c(cDim, "  "+docker.ReadOnlyNote))
}

// dockerLine is the one-line Docker summary for bb now.
func dockerLine(r docker.Report, lang string) string {
	switch r.State {
	case docker.StateOK:
		v := ""
		if r.ServerVersion != "" {
			v = " · Docker " + r.ServerVersion
		}
		return fmt.Sprintf("running%s · %s reclaimable of %s · %s docker", v, i18n.Size(lang, r.ReclaimableBytes), i18n.Size(lang, r.TotalBytes), prog())
	case docker.StateNotInstalled:
		return "not installed"
	case docker.StateNotRunning:
		return "daemon not running (start Docker Desktop)"
	case docker.StateNoResponse:
		return "not responding (restart Docker Desktop, then " + prog() + " docker)"
	}
	return "couldn't read (" + prog() + " docker for details)"
}

// ---------- AI leftovers ----------

type aiRow struct {
	Category  string `json:"category"`
	Label     string `json:"label"`
	Tier      string `json:"tier"`
	Items     int    `json:"items"`
	Bytes     int64  `json:"bytes"`
	InUse     int    `json:"in_use"`
	InUseWhy  string `json:"in_use_why,omitempty"`
	SafeBytes int64  `json:"safe_bytes"`
}

// tierRank orders verdicts from least to most conservative.
var tierRank = map[core.Verdict]int{core.Removable: 0, core.Review: 1, core.ReportOnly: 2, core.Keep: 3}

// aiLeftovers groups top-level items from ai.* categories. A group's tier is
// the most conservative verdict its items actually got in the scan, the same
// verdict bb scan prints for them, not the category's configured default.
func aiLeftovers(cfg *config.Config, items []core.Item, protected map[string]bool) []aiRow {
	byID := map[string]*aiRow{}
	worst := map[string]core.Verdict{}
	var order []string
	for _, c := range cfg.Active() {
		if strings.HasPrefix(c.ID, "ai.") {
			byID[c.ID] = &aiRow{Category: c.ID, Label: c.Label("en")}
			worst[c.ID] = core.Removable
			order = append(order, c.ID)
		}
	}
	for _, it := range items {
		r := byID[it.Category]
		if r == nil || it.NestedIn != "" {
			continue
		}
		r.Items++
		r.Bytes += it.SizeBytes
		v := it.Verdict
		if protected[it.Path] {
			v = core.Keep
		}
		if tierRank[v] > tierRank[worst[it.Category]] {
			worst[it.Category] = v
		}
		switch {
		case protected[it.Path]:
			r.InUse++
			r.InUseWhy = "protected"
		case it.Verdict == core.Keep:
			r.InUse++
			if r.InUseWhy == "" {
				r.InUseWhy = "app running or changed"
				for _, rs := range it.Reasons {
					if rs.Code == core.LiveSession || rs.Code == core.AppRunning || rs.Code == core.ProjectInUse {
						r.InUseWhy = "app running"
					}
				}
			}
		case it.Verdict == core.Removable:
			r.SafeBytes += it.SizeBytes
		}
	}
	out := []aiRow{}
	for _, id := range order {
		if r := byID[id]; r.Items > 0 {
			r.Tier = tierName(worst[id])
			out = append(out, *r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

func printAILeftovers(w io.Writer, rows []aiRow, lang string, pp pal) {
	var total int64
	for _, r := range rows {
		total += r.Bytes
	}
	fmt.Fprintln(w, "  "+pp.c(cBold, "AI tool leftovers · "+i18n.Size(lang, total)))
	if len(rows) == 0 {
		fmt.Fprintln(w, pp.c(cDim, "    nothing found"))
		return
	}
	for _, r := range rows {
		col := cGreen
		if r.Tier != "safe to clear" {
			col = cAmber
		}
		tier := pp.c(col, r.Tier)
		switch {
		case r.InUse > 0 && r.InUse == r.Items:
			tier += pp.c(cDim, fmt.Sprintf(" · all kept for now (%s)", r.InUseWhy))
		case r.InUse > 0:
			tier += pp.c(cDim, fmt.Sprintf(" · %d kept (%s)", r.InUse, r.InUseWhy))
		}
		fmt.Fprintf(w, "    %-30s %9s · %3d %-5s · %s\n", output.TruncMiddle(r.Label, 30), i18n.Size(lang, r.Bytes), r.Items, plural(r.Items, "item"), tier)
	}
}

// ---------- paths ----------

func runPaths(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("paths", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	md := fs.Bool("markdown", false, "print the list as a Markdown table")
	def := fs.Bool("default", false, "list the built-in rules, not your config file")
	cfgPath := fs.String("config", "", "list the rules in this file (YAML or JSON)")
	if !parseCmd(fs, args, stdout, "busboy.paths.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.paths.v1", *asJSON) {
		return 2
	}
	// Two output formats, or two rule sources, at once are usage mistakes
	if *md && *asJSON {
		return usageJSONErr(stdout, stderr, "paths", "busboy.paths.v1", false, "--markdown and --json can't be used together", "--markdown and --json can't be used together")
	}
	if *def && *cfgPath != "" {
		return usageJSONErr(stdout, stderr, "paths", "busboy.paths.v1", *asJSON, "--default and --config can't be used together", "--default and --config can't be used together")
	}
	usageChecked()
	var cfg *config.Config
	if *def {
		cfg = config.Default()
	} else {
		c, err := config.Load(*cfgPath)
		if err != nil {
			return configJSONErr(stdout, stderr, "busboy.paths.v1", *asJSON, i18n.Detect(""), *cfgPath, err)
		}
		cfg = c
	}
	if *md {
		fmt.Fprint(stdout, config.PathsMarkdown(cfg))
		return 0
	}
	if *asJSON {
		cats := []map[string]any{}
		for _, c := range cfg.Categories {
			cats = append(cats, map[string]any{"id": c.ID, "label": c.Label("en"), "tier": c.Tier(), "verdict": c.Verdict, "enabled": c.IsEnabled(),
				"confirmed": c.Confirmed, "reason": c.Reason, "paths": c.Match.Paths, "names": c.Match.Names, "roots": c.Match.Roots,
				"min_age_days": c.Match.MinAgeDays, "block_if_running": c.BlockIfRunning})
		}
		return writeJSON(stdout, map[string]any{"schema": "busboy.paths.v1", "ok": true, "config_source": cfg.Source, "worktree_roots": cfg.WorktreeRoots, "categories": cats,
			"remembered_file": config.RememberedPath(), "remembered": len(cfg.Remembered)})
	}
	pp := pal{fancy(stdout)}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("🗺️")+prog()+" paths · every rule busboy checks · "+cfg.Source))
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "  Worktree roots: "+strings.Join(cfg.WorktreeRoots, ", "))
	fmt.Fprintln(stdout, pp.c(cDim, "  Temp folders: /private/tmp (also /tmp) and your user temp folder under /private/var/folders (temp.old, review)."))
	for _, c := range cfg.Categories {
		state := pp.c(cGreen, "on")
		if !c.IsEnabled() {
			state = pp.c(cDim, "off")
		}
		fmt.Fprintf(stdout, "\n  %s  %s  %s · %s\n", state, pp.c(cBold, c.ID), c.Label("en"), c.Tier())
		for _, p := range c.Match.Paths {
			fmt.Fprintln(stdout, pp.c(cDim, "       "+p))
		}
		if len(c.Match.Names) > 0 {
			fmt.Fprintln(stdout, pp.c(cDim, "       "+strings.Join(c.Match.Names, ", ")+" under "+strings.Join(c.Match.Roots, ", ")))
		}
	}
	fmt.Fprintln(stdout)
	// The remembered paths file and how many entries it has.
	fmt.Fprintln(stdout, pp.c(cDim, fmt.Sprintf("  Remembered paths (bb rm --remember): %s · %d %s, listed as review items.", shortHome(config.RememberedPath()), len(cfg.Remembered), map[bool]string{true: "entry", false: "entries"}[len(cfg.Remembered) == 1])))
	fmt.Fprintln(stdout, pp.c(cDim, "  Details and reasons: bb paths --markdown · Config, auth and credential files are never matched."))
	return 0
}

// tierName is the shared plain name of a verdict.
func tierName(v core.Verdict) string {
	switch v {
	case core.Removable:
		return "safe to clear"
	case core.Review:
		return "review"
	case core.ReportOnly:
		return "just so you know"
	}
	return "keep"
}
