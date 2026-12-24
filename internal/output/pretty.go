package output

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// Style says how to draw human output.
type Style struct {
	Color bool // ANSI colours and emoji; false = plain text for pipes and NO_COLOR
	Width int  // terminal columns
	All   bool // also list 0 B items
}

// ANSI helpers.
const (
	reset = "\x1b[0m"
	bold  = "\x1b[1m"
	dim   = "\x1b[2m"
)

var verdictColor = map[core.Verdict]string{
	heldBack:        "\x1b[38;5;75m",  // blue, like keep
	core.Removable:  "\x1b[38;5;78m",  // green
	core.Review:     "\x1b[38;5;214m", // amber
	core.ReportOnly: "\x1b[38;5;245m", // dim gray
	core.Keep:       "\x1b[38;5;75m",  // blue
}

var verdictEmoji = map[core.Verdict]string{core.Removable: "🧹", heldBack: "🛡️", core.Review: "👀", core.ReportOnly: "📄", core.Keep: "🔒"}

// verdictTitle uses the one tier vocabulary from the help text and bb paths:
// safe to clear, review, just so you know, keep. "Held back" is not a
// verdict: it is removable items a protection holds back.
var verdictTitle = map[core.Verdict]string{core.Removable: "Safe to clear", heldBack: "Held back", core.Review: "Review", core.ReportOnly: "Just so you know", core.Keep: "Keep"}

// heldBack groups removable items a protection holds back (core.Item.HeldBack).
const heldBack core.Verdict = "held_back"

// tierTotals is a group's count and bytes: safe to clear excludes held-back
// items, which are their own group; other tiers are the verdict totals.
func tierTotals(t scan.Totals, v core.Verdict) (int, int64) {
	switch v {
	case core.Removable:
		return t.SafeToClear, t.SafeToClearBytes
	case heldBack:
		return t.HeldBack, t.HeldBackBytes
	}
	return t.ByVerdict[string(v)], t.BytesByVerdict[string(v)]
}

// PlanPath is how a path is shown in a plan, a confirmation or a listing
// whose numbers or ids pick what moves: always in full, never shortened, so
// two items that differ only in a middle folder never look the same. A path
// longer than its column pushes what follows it to the right.
func PlanPath(p string) string { return p }

// TruncMiddle shortens s to at most n runes by cutting out its middle. It
// is never used for a path in a plan or confirmation (see PlanPath).
func TruncMiddle(s string, n int) string {
	if n <= 1 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	head := (n - 1) / 2
	tail := n - 1 - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

// Wrap breaks s into lines of at most n runes, at spaces where it can (a
// single word longer than n is split). Nothing is dropped: joining the lines
// with spaces gives s back (modulo repeated spaces).
func Wrap(s string, n int) []string {
	if n < 10 {
		n = 10
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for utf8.RuneCountInString(word) > n {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			r := []rune(word)
			lines = append(lines, string(r[:n]))
			word = string(r[n:])
		}
		switch {
		case cur == "":
			cur = word
		case utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(word) <= n:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines
}

// reasonRank orders keep/review reasons by how much they matter to a person
// deciding: unsaved work first, then "someone is using it", then the rest.
// A reason not listed ranks after the listed ones, in report order.
var reasonRank = map[string]int{
	core.UniqueCommits: 1, core.DirtyTracked: 2, core.UntrackedFiles: 3, core.NotableIgnoredFiles: 4,
	core.OpenPR: 5, core.CommitsAfterMerge: 6, core.NoUpstream: 7, core.LiveSession: 8, core.ProjectInUse: 8, core.AppRunning: 9, core.SelfCwd: 10,
	core.RecentActivity: 11, core.ContainsGit: 12, core.Locked: 13, core.StashMatch: 14,
	core.PRClosedUnmerged: 15, core.ProbeFailed: 16, core.NoPRProof: 17,
}

// checkKeep: a block from a PR, or from a check busboy couldn't make.
func checkKeep(code string) bool {
	return code == core.OpenPR || code == core.CommitsAfterMerge || code == core.ProbeFailed
}

// CheckKeeps is the message of each PR or couldn't-check block of a kept
// item; every text listing of it names these.
func CheckKeeps(it core.Item) []string {
	if it.Verdict != core.Keep {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range it.Reasons {
		if r.Severity == core.Block && checkKeep(r.Code) && r.Message != "" && !seen[r.Message] {
			seen[r.Message] = true
			out = append(out, r.Message)
		}
	}
	return out
}

func isWorktreeKind(it core.Item) bool {
	return it.Kind == "worktree" || it.Kind == "orphan_dir" || it.Kind == "stale_registration"
}

// why is the one-line reason shown under an item. Blocks beat warnings
// (an open PR must never hide behind an ".env looks important" note); for
// worktrees up to three blocks are joined so every reason is visible.
// Why is the reason line busboy shows for an item (see why).
func Why(it core.Item) string { return why(it) }

// WhySee is Why with see as the command whose output lists the reasons the
// line leaves out (Why's "+N more" points to --json).
func WhySee(it core.Item, see string) string { return whySee(it, see) }

func why(it core.Item) string { return whySee(it, "--json") }

func whySee(it core.Item, see string) string {
	for _, sev := range []core.Severity{core.Block, core.Warn} {
		var rs []core.Reason
		seen := map[string]bool{}
		for _, r := range it.Reasons {
			key := r.Code
			if checkKeep(r.Code) {
				key += " " + r.Message // each host or check it couldn't make
			}
			if r.Severity == sev && !seen[key] {
				seen[key] = true
				rs = append(rs, r)
			}
		}
		if len(rs) == 0 {
			continue
		}
		rank := func(c string) int {
			if n, ok := reasonRank[c]; ok {
				return n
			}
			return 100
		}
		sort.SliceStable(rs, func(i, j int) bool { return rank(rs[i].Code) < rank(rs[j].Code) })
		n := 1
		if isWorktreeKind(it) {
			n = min(3, len(rs))
		} else if len(rs) > 1 && rs[0].Code == core.LiveSession && rs[1].Code == core.AppRunning {
			// "working inside" and "the app is running" are two different
			// facts about one block; show both.
			n = 2
		}
		// A PR, or a check busboy couldn't make, is always named,
		// whatever outranks it.
		shown := append([]core.Reason(nil), rs[:n]...)
		for _, r := range rs[n:] {
			if checkKeep(r.Code) {
				shown = append(shown, r)
			}
		}
		var msgs []string
		for _, r := range shown {
			msgs = append(msgs, r.Message)
		}
		out := strings.Join(msgs, " · ")
		if extra := len(rs) - len(shown); extra > 0 && isWorktreeKind(it) {
			out += fmt.Sprintf(" · +%d more (see %s)", extra, see)
		}
		return out
	}
	for _, r := range it.Reasons {
		if r.Severity == core.Proof {
			return r.Message
		}
	}
	return ""
}

// writeWrapped prints text dimmed after first, wrapped to n columns, with
// continuation lines starting with cont (indented under the text).
func writeWrapped(w io.Writer, c func(code, s string) string, first, cont, text string, n int) {
	for i, line := range Wrap(text, n) {
		pre := cont
		if i == 0 {
			pre = first
		}
		fmt.Fprintln(w, c(dim, pre+line))
	}
}

// Pretty writes the scan grouped by verdict, sized to the terminal.
func Pretty(w io.Writer, rep *scan.Report, lang string, st Style) {
	if st.Width < 60 {
		st.Width = 100
	}
	home, _ := os.UserHomeDir()
	c := func(code, s string) string {
		if !st.Color {
			return s
		}
		return code + s + reset
	}
	em := func(e string) string {
		if !st.Color {
			return ""
		}
		return e + " "
	}
	title := fmt.Sprintf("busboy scan · %d items · %s found", rep.Totals.Items, i18n.Size(lang, rep.Totals.Bytes))
	fmt.Fprintln(w, c(bold, em("🔍")+title))
	fmt.Fprintln(w)
	// Removable items a protection holds back are not safe to clear: they get
	// their own group, as in bb now, bb map, bb storage and the clean plans.
	groups := map[core.Verdict][]core.Item{}
	for _, it := range rep.Items {
		if it.NestedIn != "" {
			continue
		}
		v := it.Verdict
		if v == core.Removable && it.HeldBack != "" {
			v = heldBack
		}
		groups[v] = append(groups[v], it)
	}
	order := []core.Verdict{core.Removable, heldBack, core.Review, core.ReportOnly, core.Keep}
	for _, v := range order {
		items := groups[v]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].SizeBytes > items[j].SizeBytes })
		_, gb := tierTotals(rep.Totals, v)
		head := fmt.Sprintf("%s · %d · %s", verdictTitle[v], len(items), i18n.Size(lang, gb))
		fmt.Fprintln(w, c(bold+verdictColor[v], em(verdictEmoji[v])+head))
		zero, zeroN := 0, 0
		// Group items that share the same reason (e.g. "Category logs.old is set
		// to review") so the reason shows once per group, not under every item.
		var shown []core.Item
		for _, it := range items {
			if it.SizeBytes == 0 && !st.All {
				zero++
				zeroN++
				continue
			}
			shown = append(shown, it)
		}
		type rgroup struct {
			reason string
			items  []core.Item
		}
		var rgroups []*rgroup
		byReason := map[string]*rgroup{}
		for _, it := range shown {
			r := why(it)
			if v == heldBack {
				r = "held back as protected: " + strings.TrimPrefix(it.HeldBack, "protected: ")
			}
			g, ok := byReason[r]
			// Worktrees are never grouped: each one's reasons sit under its own path.
			if !ok || r == "" || isWorktreeKind(it) {
				g = &rgroup{reason: r}
				byReason[r] = g
				rgroups = append(rgroups, g)
			}
			g.items = append(g.items, it)
		}
		prevShared := false
		for gi, g := range rgroups {
			shared := g.reason != "" && len(g.items) > 1
			// A blank line around each shared group, so its header can't be
			// read as the previous item's reason.
			if gi > 0 && (shared || prevShared) {
				fmt.Fprintln(w)
			}
			prevShared = shared
			if shared {
				pre := fmt.Sprintf("  ▸ %d items: ", len(g.items))
				writeWrapped(w, c, pre, strings.Repeat(" ", utf8.RuneCountInString(pre)), g.reason, st.Width-utf8.RuneCountInString(pre)-1)
			}
			for _, it := range g.items {
				p := it.Path
				if home != "" && strings.HasPrefix(p, home+"/") {
					p = "~" + p[len(home):]
				}
				size := i18n.Size(lang, it.SizeBytes)
				if !it.SizeComplete {
					size = "≥" + size
				}
				label := ""
				if it.Label != "" {
					label = " · " + it.Label
				}
				indent := "  "
				if shared {
					indent = "    "
				}
				// "  9.9 GB  path · label", then a dim reason line only when the reason is this item's own.
				pathW := st.Width - len(indent) - 10 - 2 - utf8.RuneCountInString(label)
				if pathW < 20 {
					pathW, label = st.Width-len(indent)-12, ""
				}
				fmt.Fprintf(w, "%s%s  %s%s\n", indent, c(bold, fmt.Sprintf("%9s", size)), TruncMiddle(p, pathW), c(dim, label))
				if r := g.reason; r != "" && !shared {
					// The full reason, wrapped under itself; never cut.
					writeWrapped(w, c, "             └ ", "               ", r, st.Width-16)
				}
			}
		}
		if zero > 0 {
			fmt.Fprintln(w, c(dim, fmt.Sprintf("  … %d empty items (0 B) hidden · use --all to list them", zeroN)))
		}
		fmt.Fprintln(w)
	}
	// Summary with a mini bar per verdict.
	var max int64
	for _, v := range order {
		if _, b := tierTotals(rep.Totals, v); b > max {
			max = b
		}
	}
	fmt.Fprintln(w, c(bold, "Summary"))
	for _, v := range order {
		n, b := tierTotals(rep.Totals, v)
		if n == 0 {
			continue
		}
		bar := 0
		if max > 0 {
			bar = int(float64(b) / float64(max) * 24)
		}
		if b > 0 && bar == 0 {
			bar = 1
		}
		fill, rest := strings.Repeat("█", bar), strings.Repeat("░", 24-bar)
		if !st.Color {
			fill, rest = strings.Repeat("#", bar), strings.Repeat(".", 24-bar)
		}
		fmt.Fprintf(w, "  %s%-12s %s %s  %s\n", em(verdictEmoji[v]), verdictTitle[v], c(verdictColor[v], fill)+c(dim, rest), c(bold, fmt.Sprintf("%9s", i18n.Size(lang, b))), c(dim, fmt.Sprintf("%d items", n)))
	}
	fmt.Fprintln(w)
	if rep.Incomplete {
		fmt.Fprintln(w, c(verdictColor[core.Review], i18n.T(lang, "ui.incomplete", nil)))
	}
	fmt.Fprintln(w, c(dim, i18n.T(lang, "ui.readonly", nil)))
}
