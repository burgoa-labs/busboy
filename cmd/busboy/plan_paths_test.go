package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// twoLongPaths differ only in one middle folder, and are far longer than a
// narrow terminal.
func twoLongPaths() (a, b string) {
	pre := "/Users/someone/code/" + strings.Repeat("a-very-long-project-name-", 3)
	post := "/" + strings.Repeat("deeper-folder-", 4) + "/node_modules"
	return pre + "/alpha" + post, pre + "/bravo" + post
}

// The clean and quick plan (printPlan, also behind
// MCP clean_plan's text) and the session rows done and check print show
// every path in full at any width, so two items that differ only in a
// middle folder never look the same.
func TestPlanPathsKeepTheirDistinguishingMiddle(t *testing.T) {
	a, b := twoLongPaths()
	for _, width := range []int{40, 60, 100} {
		var buf bytes.Buffer
		printPlan(&buf, clean.Plan{
			Items:   []core.Item{{Path: a, Verdict: core.Removable, Label: "Build output", SizeBytes: 1}, {Path: b, Verdict: core.Removable, Label: "Build output", SizeBytes: 1}},
			Skipped: []clean.Skip{{Item: core.Item{Path: a + "x"}, Why: "protected"}, {Item: core.Item{Path: b + "x"}, Why: "protected"}},
		}, "en", false, width)
		out := buf.String()
		for _, p := range []string{a, b, a + "x", b + "x"} {
			if !strings.Contains(out, p) {
				t.Fatalf("width %d: the plan doesn't show %s in full:\n%s", width, p, out)
			}
		}
		buf.Reset()
		printRows(&buf, []deltaRow{{Path: a, Change: "new", Tier: "review", ID: "id1", N: 1}, {Path: b, Change: "new", Tier: "review", ID: "id2", N: 2}}, "en", width, true)
		if out := buf.String(); !strings.Contains(out, a) || !strings.Contains(out, b) {
			t.Fatalf("width %d: done/check rows don't show both paths in full:\n%s", width, out)
		}
	}
}
