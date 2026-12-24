package main

import (
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/chart"
	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/layout"
	"github.com/burgoa-labs/busboy/internal/render"
	"github.com/burgoa-labs/busboy/internal/stats"
)

func pluralN(n int, w string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, w)
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func minutesText(m float64) string {
	if m < 60 {
		return fmt.Sprintf("%.0f min", m)
	}
	return fmt.Sprintf("%.1f h", m/60)
}

func costText(st stats.Stats) string {
	if st.CostSaved == nil {
		return "not set · set a price with " + prog() + " stats --price-per-gb X (estimate)"
	}
	amt := fmt.Sprintf("$%.2f", *st.CostSaved)
	if *st.CostSaved > 0 && *st.CostSaved < 0.01 {
		amt = fmt.Sprintf("$%.4f", *st.CostSaved)
	}
	return fmt.Sprintf("%s (estimate · $%.4g/GB × %s freed for good)", amt, *st.PricePerGB, render.Size(st.FreedBytes))
}

func sparkline(bs []stats.Bucket, freed bool) string {
	blocks := []rune("▁▂▃▄▅▆▇█")
	var max int64
	vals := make([]int64, len(bs))
	for i, b := range bs {
		vals[i] = b.Moved
		if freed {
			vals[i] = b.Freed
		}
		if vals[i] > max {
			max = vals[i]
		}
	}
	var sb strings.Builder
	for _, v := range vals {
		if max == 0 || v == 0 {
			sb.WriteRune('▁')
			continue
		}
		i := int(float64(v) / float64(max) * 7.999)
		sb.WriteRune(blocks[i])
	}
	return sb.String()
}

// statsLines renders the terminal/chat breakdown.
func statsLines(st stats.Stats, s chart.Style) []string {
	var out []string
	add := func(x string) { out = append(out, x) }
	since := ""
	if !st.TrackingSince.IsZero() {
		since = " · tracking since " + st.TrackingSince.Local().Format("Jan 2, 2006")
	}
	add(s.Title("📊", prog()+" stats · lifetime savings") + s.Dim(since))
	add("")
	if len(st.Items) == 0 {
		add("Nothing cleaned yet. After a cleanup, " + prog() + " stats shows what it saved.")
		add(s.Dim("Only counts what busboy itself moved or emptied, not cleanup done outside busboy."))
		return out
	}
	row := func(label, val string) { add("  " + chart.PadTo(label, 22) + val) }
	// Each figure says whether the space is free yet.
	row("Deleted for good", s.Title("", render.Size(st.FreedBytes))+"  "+s.Dim(pluralN(st.FreedItems, "item")+" emptied from holding"))
	row("In holding", render.Size(st.HoldingBytes)+"  "+s.Dim(pluralN(st.HoldingItems, "item")+" moved to holding (space freed after "+prog()+" empty)"))
	if st.TempItems > 0 {
		// macOS clears unused temp files itself: temp items are listed apart and
		// left out of the overall figure, so busboy takes no credit.
		row("Cleaned overall", render.Size(st.CleanedBytes-st.TempBytes)+"  "+s.Dim(pluralN(st.ItemsCleaned-st.TempItems, "item")+" kept cleaned, in "+pluralN(st.Cleanups, "cleanup")+", not counting temp items"))
		row("Temp items", render.Size(st.TempBytes)+"  "+s.Dim(pluralN(st.TempItems, "item")+" · may be cleared by macOS (not in Cleaned overall)"))
	} else {
		row("Cleaned overall", render.Size(st.CleanedBytes)+"  "+s.Dim(pluralN(st.ItemsCleaned, "item")+" kept cleaned, in "+pluralN(st.Cleanups, "cleanup")))
	}
	if st.RestoredItems > 0 {
		row("Put back", render.Size(st.RestoredBytes)+"  "+s.Dim(pluralN(st.RestoredItems, "item")+" restored or undone"))
	}
	if b := st.BiggestWin; b != nil {
		row("Biggest single win", render.Size(b.Bytes)+"  "+s.Dim(chart.ShortHome(b.Path)))
	}
	row("Reinstalls avoided", fmt.Sprint(st.ReinstallsSaved)+"  "+s.Dim("dependency folders brought back with undo or restore"))
	row("Time saved", minutesText(st.TimeSavedMin)+"  "+s.Dim(fmt.Sprintf("estimate · %g min per item", st.MinutesPerItem)))
	row("Storage cost saved", costText(st))

	groups := func(title string, gs []stats.Group) {
		if len(gs) == 0 {
			return
		}
		add("")
		add(s.Title("", title))
		lw := 0
		var max int64
		for _, g := range gs {
			if n := chart.Width(g.Name); n > lw {
				lw = n
			}
			if g.Bytes > max {
				max = g.Bytes
			}
		}
		for _, g := range gs {
			bar := strings.TrimRight(s.Bar([]chart.Seg{{N: g.Freed, C: layout.RGB{0x11, 0x11, 0x11}, Shade: '█'}, {N: g.Held, C: layout.RGB{0x99, 0x99, 0x99}, Shade: '▒'}}, max, 24), " ")
			add("  " + chart.PadTo(g.Name, lw) + "  " + chart.PadTo(bar, 24) + "  " + fmt.Sprintf("%9s", render.Size(g.Bytes)) + s.Dim("  "+pluralN(g.Items, "item")))
		}
	}
	groups("By category", st.ByCategory)
	groups("By tier", st.ByTier)
	if len(st.ByCategory) > 0 {
		add(s.Dim("  █ freed for good   ▒ still in holding"))
	}
	if len(st.Timeline) > 0 {
		add("")
		add(s.Title("", "Over time") + s.Dim(" · per week, last "+pluralN(len(st.Timeline), "week")))
		add("  moved to holding  " + sparkline(st.Timeline, false))
		add("  freed for good    " + sparkline(st.Timeline, true))
		add(s.Dim("  " + strings.Repeat(" ", 18) + st.Timeline[0].Start + " → " + st.Timeline[len(st.Timeline)-1].Start))
		for _, b := range st.Timeline {
			if b.Moved > 0 || b.Freed > 0 {
				add(s.Dim(fmt.Sprintf("  week of %s  moved %s · freed %s", b.Start, render.Size(b.Moved), render.Size(b.Freed))))
			}
		}
	}
	for _, n := range st.Notes {
		add(s.Dim("  " + n))
	}
	add("")
	add(s.Dim("Only counts what busboy itself moved or emptied. Cleanup done outside busboy"))
	add(s.Dim("(go clean, git worktree remove, emptying caches by hand) is not included."))
	add(s.Dim("Read-only: nothing was moved or deleted."))
	return out
}

func statsPNG(st stats.Stats) []byte {
	rows := []render.Bar{}
	for _, g := range st.ByCategory {
		rows = append(rows, render.Bar{Label: g.Name, Sub: pluralN(g.Items, "item") + " · freed " + render.Size(g.Freed) + " · holding " + render.Size(g.Held), Bytes: g.Bytes})
	}
	sub, foot := statsPNGText(st)
	return render.Bars("busboy stats · lifetime savings", sub, rows, foot)
}

// statsPNGText is the PNG's subtitle and footer.
func statsPNGText(st stats.Stats) (sub, foot string) {
	sub = fmt.Sprintf("freed for good %s · in holding %s · %s cleaned · time saved %s (estimate)", render.Size(st.FreedBytes), render.Size(st.HoldingBytes), pluralN(st.ItemsCleaned, "item"), minutesText(st.TimeSavedMin))
	if st.TempItems > 0 { // Temp items are named apart, with the macOS caveat
		sub += fmt.Sprintf(" · %s of temp items may be cleared by macOS", render.Size(st.TempBytes))
	}
	foot = "busboy · read-only · estimates are labeled"
	if st.ItemsCleaned > 0 { // The df caveat travels with the image
		foot = stats.DFNote
	}
	return sub, foot
}

func runStats(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("stats", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	open := fs.Bool("open", false, "open the HTML Stats view in the browser")
	htmlOut := fs.String("html", "", "save the HTML Stats view to this file")
	pngOut := fs.String("png", "", "save a PNG of the stats to this file")
	price := fs.String("price-per-gb", "", "set your storage price per GB (saved in settings.json)")
	force := fs.Bool("force", false, "replace an existing --png or --html file (never a symlink)")
	if !parseCmd(fs, args, stdout, "busboy.stats.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.stats.v1", *asJSON) {
		return 2
	}
	pricePerGB := 0.0
	if *price != "" {
		p, err := strconv.ParseFloat(*price, 64)
		if err != nil || math.IsNaN(p) || math.IsInf(p, 0) || p < 0 {
			msg := "--price-per-gb must be a number like 0.02"
			return usageJSONErr(stdout, stderr, "stats", "busboy.stats.v1", *asJSON, msg, msg)
		}
		pricePerGB = p
	}
	usageChecked()
	// Output paths go through the one path checker before anything is
	// read, created or replaced: a folder form, or a missing folder or file
	// before "..", is refused and nothing is written, even with --force.
	for _, o := range []struct {
		what string
		p    *string
	}{{"png", pngOut}, {"html", htmlOut}} {
		if *o.p == "" {
			continue
		}
		rp, err := core.ResolveOutputPath(*o.p)
		if err != nil {
			setFailKind(kindNotFound)
			msg := o.what + ": " + resolveWhy(*o.p, err) + "; nothing was written"
			if *asJSON {
				return writeJSONCode(stdout, map[string]any{"schema": "busboy.stats.v1", "ok": false, "error": msg, "failed": o.what, "files": map[string]string{}}, 1)
			}
			fmt.Fprintln(stderr, prog()+" stats: "+msg)
			return 1
		}
		*o.p = rp
	}
	if code, stop := settingsGate(stdout, stderr, "stats", "busboy.stats.v1", *asJSON); stop {
		return code
	}
	recoverHolding(stderr, *asJSON) // only once the arguments are good
	if *price != "" {
		if err := stats.SavePrice(pricePerGB); err != nil {
			failErr(err)
			msg := "can't save the price: " + err.Error()
			if *asJSON {
				// One object, ok false, like every other failure.
				return failJSON(stdout, "busboy.stats.v1", msg, 1)
			}
			fmt.Fprintln(stderr, prog()+" stats: "+msg)
			return 1
		}
	}
	st := stats.Build(time.Now())
	// Files are published without ever replacing one (unless --force) or
	// writing through a symlink. With --json their paths are fields of the
	// one JSON object; nothing else goes to stdout.
	files := map[string]string{}
	// A failure names the file that failed and the ones already written,
	// so a PNG published before the HTML failed is never a surprise
	exportFail := func(what string, err error) int {
		failErr(err)
		msg := what + ": " + err.Error()
		if p, ok := files["png"]; ok {
			msg += " (the PNG was written to " + p + ")"
		}
		if p, ok := files["html"]; ok {
			msg += " (the HTML was written to " + p + ")"
		}
		if *asJSON {
			return writeJSONCode(stdout, map[string]any{"schema": "busboy.stats.v1", "ok": false, "error": msg, "failed": what, "files": files}, 1)
		}
		fmt.Fprintln(stderr, prog()+" stats: "+msg)
		return 1
	}
	if *pngOut != "" {
		p := *pngOut // checked above
		if err := core.PublishFile(p, statsPNG(st), 0o644, *force); err != nil {
			return exportFail("png", err)
		}
		files["png"] = p
		if !*asJSON {
			fmt.Fprintln(stdout, "Wrote "+p)
		}
	}
	if *htmlOut != "" || *open {
		b, err := statsHTML(st)
		if err != nil {
			return exportFail("html", err)
		}
		path := *htmlOut // checked above
		if path == "" {
			dir := filepath.Join(clean.Dir(), "maps")
			if err = os.MkdirAll(dir, 0o700); err == nil {
				// A generated name never replaces anything.
				path, err = core.PublishUnique(filepath.Join(dir, "stats-"+time.Now().Format("20060102-150405")+".html"), b, 0o644)
			}
		} else {
			err = core.PublishFile(path, b, 0o644, *force)
		}
		if err != nil {
			return exportFail("html", err)
		}
		files["html"] = path
		if !*asJSON {
			fmt.Fprintln(stdout, "Wrote "+path)
		}
		if *open {
			// A browser that can't be opened is a failure, said as one.
			u := (&url.URL{Scheme: "file", Path: path, Fragment: "stats"}).String()
			if err := openTarget(u); err != nil {
				return exportFail("open", fmt.Errorf("couldn't open %s in the browser: %v", path, err))
			}
		}
	}
	// A log or holding that can't be read is an error: the
	// stats are still shown, marked incomplete, and the exit code is 1.
	code := 0
	if st.Incomplete {
		code = 1
		setFailKind(kindIncomplete)
	}
	if lastRecoverErr != nil {
		st.OK = false
		if st.Error == "" {
			st.Error = "crash recovery failed: " + lastRecoverErr.Error()
		}
	}
	if *asJSON {
		if len(files) == 0 {
			return writeJSONCode(stdout, st, code)
		}
		return writeJSONCode(stdout, struct {
			stats.Stats
			Files map[string]string `json:"files"`
		}{st, files}, code)
	}
	for _, e := range st.Errors {
		fmt.Fprintln(stderr, prog()+" stats: "+e)
	}
	if (*pngOut != "" || *htmlOut != "" || *open) && !isTTY(stdout) {
		return code
	}
	s := chart.Plain(termWidth(stdout))
	if fancy(stdout) {
		s = chart.Terminal(termWidth(stdout))
	}
	for _, l := range statsLines(st, s) {
		fmt.Fprintln(stdout, l)
	}
	return code
}
