package output

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// unwrap joins the dim reason lines that follow an item line back into one
// string, the way a person reads them.
func reasonText(out, after string) string {
	lines := strings.Split(out, "\n")
	var parts []string
	for i, l := range lines {
		if !strings.Contains(l, after) {
			continue
		}
		for _, r := range lines[i+1:] {
			t := strings.TrimSpace(r)
			if t == "" || !strings.HasPrefix(r, "             └ ") && !strings.HasPrefix(r, "               ") {
				break
			}
			parts = append(parts, strings.TrimPrefix(t, "└ "))
		}
		break
	}
	return strings.Join(parts, " ")
}

func longReasonReport() (*scan.Report, string) {
	reasons := []core.Reason{
		{Code: core.UniqueCommits, Severity: core.Block, Message: "1 commit exists only on this Mac"},
		{Code: core.RecentActivity, Severity: core.Block, Message: "Used in the last 7 days (last change Jan 5 10:00)"},
		{Code: core.NoPRProof, Severity: core.Block, Message: "No PR proves these commits are saved"},
	}
	it := core.Item{Path: "/x/code/app-worktrees/a-really-long-feature-branch-name", Kind: "worktree", Verdict: core.Keep,
		SizeBytes: 123456789, SizeComplete: true, Reasons: reasons}
	rep := &scan.Report{Items: []core.Item{it}, Totals: scan.Totals{Items: 1, Bytes: it.SizeBytes,
		ByVerdict: map[string]int{"keep": 1}, BytesByVerdict: map[string]int64{"keep": it.SizeBytes}}}
	want := "1 commit exists only on this Mac · Used in the last 7 days (last change Jan 5 10:00) · No PR proves these commits are saved"
	return rep, want
}

// Keep reasons used to be trimmed in the middle to the column width
// ("Used i…00)"). They now wrap onto indented continuation lines.
func TestPrettyKeepReasonIsNeverTruncated(t *testing.T) {
	for _, width := range []int{60, 80, 100, 200} {
		rep, want := longReasonReport()
		var b bytes.Buffer
		Pretty(&b, rep, "en", Style{Width: width})
		out := b.String()
		if got := reasonText(out, "branch-name"); got != want {
			t.Fatalf("width %d: reason\n got %q\nwant %q\n%s", width, got, want, out)
		}
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "             └ ") || strings.HasPrefix(l, "               ") {
				if strings.Contains(l, "…") {
					t.Fatalf("width %d: reason line was cut: %q", width, l)
				}
				if n := utf8.RuneCountInString(l); n > width {
					t.Fatalf("width %d: line is %d wide: %q", width, n, l)
				}
			}
		}
		if width < 120 && !strings.Contains(out, "\n               ") {
			t.Fatalf("width %d: expected an indented continuation line:\n%s", width, out)
		}
	}
}

// A reason shared by several items (the "▸ N items:" header) wraps too.
func TestPrettySharedReasonWraps(t *testing.T) {
	long := strings.Repeat("this reason is long and must survive intact ", 4)
	long = strings.TrimSpace(long)
	var items []core.Item
	for _, p := range []string{"/x/a", "/x/b"} {
		items = append(items, core.Item{Path: p, Kind: "category", Verdict: core.Keep, SizeBytes: 10, SizeComplete: true,
			Reasons: []core.Reason{{Code: core.LiveSession, Severity: core.Block, Message: long}}})
	}
	rep := &scan.Report{Items: items, Totals: scan.Totals{Items: 2, Bytes: 20,
		ByVerdict: map[string]int{"keep": 2}, BytesByVerdict: map[string]int64{"keep": 20}}}
	var b bytes.Buffer
	Pretty(&b, rep, "en", Style{Width: 60})
	var parts []string
	pre := "  ▸ 2 items: "
	in := false
	for _, l := range strings.Split(b.String(), "\n") {
		switch {
		case strings.HasPrefix(l, pre):
			in = true
			parts = append(parts, strings.TrimPrefix(l, pre))
		case in && strings.HasPrefix(l, strings.Repeat(" ", utf8.RuneCountInString(pre))):
			parts = append(parts, strings.TrimSpace(l))
		default:
			in = false
		}
	}
	if got := strings.Join(parts, " "); got != long {
		t.Fatalf("got %q\n%s", got, b.String())
	}
}

func TestWrapKeepsEveryWord(t *testing.T) {
	s := "a bb ccc " + strings.Repeat("x", 25) + " dddd"
	lines := Wrap(s, 10)
	for _, l := range lines {
		if utf8.RuneCountInString(l) > 10 {
			t.Fatalf("line too long: %q", l)
		}
	}
	if strings.ReplaceAll(strings.Join(lines, ""), " ", "") != strings.ReplaceAll(s, " ", "") {
		t.Fatalf("lost text: %q", lines)
	}
}
