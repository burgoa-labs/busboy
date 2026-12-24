package main

// The default text listing of review collapses big rule categories to their
// largest rows and one "+ N more" line; only the rows it shows are numbered
// and saved. --all, --category and --json list every row.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// manyLogsFixture is cacheFixture plus old logs: 12 logs.old items in all,
// old-00.log the largest and old-08.log the smallest of the new ones.
func manyLogsFixture(t *testing.T) *testfix.Fix {
	t.Helper()
	f := cacheFixture(t)
	old := time.Now().Add(-60 * 24 * time.Hour)
	for i := 0; i < 9; i++ {
		p := filepath.Join(f.Home, "Library/Logs", "old-0"+strconv.Itoa(i)+".log")
		f.SafePath(p)
		if err := os.WriteFile(p, make([]byte, 400000-i*30000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

var reviewIDRe = regexp.MustCompile(`· review ([0-9a-f]{6})`)

// numbered is the paths of the numbered rows a text listing printed, by number.
func numbered(t *testing.T, out string) map[int]string {
	t.Helper()
	rows := map[int]string{}
	re := regexp.MustCompile(`(?m)^\s+(\d+)\s+[0-9a-f-]+\s+\S+ \S+\s+(\S+)`)
	for _, m := range re.FindAllStringSubmatch(out, -1) {
		n, _ := strconv.Atoi(m[1])
		rows[n] = m[2]
	}
	return rows
}

func TestReviewCollapsesBigCategories(t *testing.T) {
	f := manyLogsFixture(t)

	// --json lists every item, as before.
	all := review(t)
	logs := 0
	for _, it := range all.Items {
		if it.Category == "logs.old" {
			logs++
		}
	}
	if logs != 12 {
		t.Fatalf("--json lists %d logs.old items, want 12: %+v", logs, all.Items)
	}

	code, out, errb := bb(t, "review")
	if code != 0 {
		t.Fatalf("review exit %d\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(out, "+  7 more logs.old items") ||
		!strings.Contains(out, "review --tier review --category logs.old") {
		t.Fatalf("no summary line for the collapsed logs:\n%s", out)
	}
	if !strings.Contains(out, "review --all") {
		t.Fatalf("no hint to list everything:\n%s", out)
	}
	want := len(all.Items) - 7
	if !strings.Contains(out, strconv.Itoa(len(all.Items))+" items · "+strconv.Itoa(want)+" shown") {
		t.Fatalf("header doesn't say how many are shown (want %d of %d):\n%s", want, len(all.Items), out)
	}
	// The largest logs are listed, the smallest are not.
	if !strings.Contains(out, "old-00.log") || strings.Contains(out, "old-08.log") || strings.Contains(out, "old-a.log") {
		t.Fatalf("wrong logs shown:\n%s", out)
	}
	// The saved snapshot is exactly the numbered rows that were shown.
	m := reviewIDRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no review id:\n%s", out)
	}
	snap, ok := clean.LoadReview()
	if !ok || snap.ID != m[1] {
		t.Fatalf("saved snapshot %q, listing %q", snap.ID, m[1])
	}
	shown := numbered(t, out)
	if len(shown) != want || len(snap.Items) != want {
		t.Fatalf("%d numbered rows, %d saved, want %d\n%s", len(shown), len(snap.Items), want, out)
	}
	for _, e := range snap.Items {
		if shown[e.N] != output0(e.Path, f.Home) {
			t.Fatalf("number %d is %s in the snapshot but %q on screen\n%s", e.N, e.Path, shown[e.N], out)
		}
		if strings.HasSuffix(e.Path, "old-08.log") || strings.HasSuffix(e.Path, "old-a.log") {
			t.Fatalf("a collapsed row was saved: %+v", e)
		}
	}

	// A shown number works; a number past the shown rows is refused and
	// nothing moves.
	var bigN int
	for _, e := range snap.Items {
		if strings.HasSuffix(e.Path, "old-00.log") {
			bigN = e.N
		}
	}
	past := strconv.Itoa(want + 1)
	code, out2, errb := bb(t, "rm", past, "--review", snap.ID, "--yes", "--json")
	if code == 0 || !strings.Contains(out2+errb, "was not shown in review") {
		t.Fatalf("rm of an unshown number: exit %d\n%s\n%s", code, out2, errb)
	}
	for i := 0; i < 9; i++ {
		if _, err := os.Stat(filepath.Join(f.Home, "Library/Logs", "old-0"+strconv.Itoa(i)+".log")); err != nil {
			t.Fatalf("a refused rm moved old-0%d.log", i)
		}
	}
	code, out2, errb = bb(t, "rm", strconv.Itoa(bigN), "--review", snap.ID, "--yes", "--json")
	if code != 0 {
		t.Fatalf("rm of a shown number: exit %d\n%s\n%s", code, out2, errb)
	}
	if _, err := os.Stat(filepath.Join(f.Home, "Library/Logs/old-00.log")); !os.IsNotExist(err) {
		t.Fatal("old-00.log was not moved")
	}
	for _, n := range []string{"old-01.log", "old-08.log", "old-a.log"} {
		if _, err := os.Stat(filepath.Join(f.Home, "Library/Logs", n)); err != nil {
			t.Fatalf("rm moved %s, which was not picked", n)
		}
	}
	// A stale id (a newer listing replaced it) and an unknown id are refused.
	if code, _, _ := bb(t, "review", "--all"); code != 0 {
		t.Fatal("review --all failed")
	}
	for _, id := range []string{snap.ID, "abcdef"} {
		code, out2, errb = bb(t, "rm", "1", "--review", id, "--yes", "--json")
		if code != 1 || !strings.Contains(out2+errb, "stale") {
			t.Fatalf("rm --review %s: exit %d\n%s\n%s", id, code, out2, errb)
		}
	}
}

// output0 is a path as the text listing prints it.
func output0(p, home string) string {
	if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + rel
	}
	return p
}

func TestReviewAllAndCategoryListEverything(t *testing.T) {
	manyLogsFixture(t)
	total := len(review(t).Items)
	for _, args := range [][]string{{"review", "--all"}, {"review", "--category", "logs.old"}, {"review", "--tier", "review", "--category", "logs.old"}} {
		code, out, errb := bb(t, args...)
		if code != 0 {
			t.Fatalf("%v exit %d\n%s\n%s", args, code, out, errb)
		}
		if strings.Contains(out, " more ") || strings.Contains(out, " shown") || strings.Contains(out, "summed up") {
			t.Fatalf("%v collapsed something:\n%s", args, out)
		}
		for i := 0; i < 9; i++ {
			if !strings.Contains(out, "old-0"+strconv.Itoa(i)+".log") {
				t.Fatalf("%v doesn't list old-0%d.log:\n%s", args, i, out)
			}
		}
		snap, _ := clean.LoadReview()
		want := total
		if args[1] != "--all" {
			want = 12
		}
		if len(snap.Items) != want || len(numbered(t, out)) != want {
			t.Fatalf("%v saved %d and numbered %d rows, want %d\n%s", args, len(snap.Items), len(numbered(t, out)), want, out)
		}
	}
	// --json with --all is the same list as --json.
	code, out, _ := bb(t, "review", "--json", "--all")
	if code != 0 || strings.Count(out, `"path"`) != total {
		t.Fatalf("review --json --all: exit %d, %d items, want %d", code, strings.Count(out, `"path"`), total)
	}
}

func TestCollapseReviewOrderAndSummary(t *testing.T) {
	row := func(tier, kind, cat string, size int64, path string) reviewRow {
		return reviewRow{ReviewEntry: clean.ReviewEntry{Kind: kind, Category: cat, SizeBytes: size, Path: path}, Tier: tier}
	}
	var rows []reviewRow
	// Review tier, largest first: caches crowd out everything else by size.
	for i := 0; i < 10; i++ {
		rows = append(rows, row("review", "category", "caches.system_user", int64(1000-i), "/c"+strconv.Itoa(i)))
	}
	for i := 0; i < 8; i++ {
		rows = append(rows, row("review", "category", "temp.old", int64(500-i), "/t"+strconv.Itoa(i)))
	}
	rows = append(rows,
		row("review", "category", "ai.codex_sessions", 50, "/ai"),
		row("review", "category", "logs.old", 40, "/log1"),
		row("review", "category", "dev.node_modules", 30, "/nm"),
		row("review", "worktree", "", 20, "/wt"),
		row("review", "category", "logs.old", 10, "/log2"))
	rem := row("review", "category", "caches.user", 5, "/remembered")
	rem.group = core.GroupRemembered
	rows = append(rows, rem)
	// Keep tier: worktrees and a few caches.
	for i := 0; i < 6; i++ {
		rows = append(rows, row("keep", "category", "caches.user", int64(100-i), "/k"+strconv.Itoa(i)))
	}
	rows = append(rows, row("keep", "worktree", "", 1, "/wt2"))

	out, more := collapseReview(rows, 5)
	var paths []string
	for _, r := range out {
		paths = append(paths, r.Path)
	}
	got := strings.Join(paths, " ")
	want := "/ai /nm /wt /remembered /c0 /c1 /c2 /c3 /c4 /t0 /t1 /t2 /t3 /t4 /log1 /log2 /wt2 /k0 /k1 /k2 /k3 /k4 /k5"
	if got != want {
		t.Fatalf("order:\n got %s\nwant %s", got, want)
	}
	if len(more) != 2 {
		t.Fatalf("more: %+v", more)
	}
	if m := more[8]; m.Category != "caches.system_user" || m.Tier != "review" || m.N != 5 || m.Bytes != 995+994+993+992+991 {
		t.Fatalf("caches summary: %+v", m)
	}
	if m := more[13]; m.Category != "temp.old" || m.N != 3 || m.Bytes != 495+494+493 {
		t.Fatalf("temp summary: %+v", m)
	}
	// Six caches (limit+1) are listed in full rather than as "+ 1 more".
	for _, m := range more {
		if m.Tier == "keep" {
			t.Fatalf("collapsed a group of limit+1: %+v", m)
		}
	}
}

// BuildReview orders rows by original verdict before size, and review then
// moves some into the protected or reinstall tier. Within one displayed
// tier and category, the largest rows are the ones shown.
func TestCollapseReviewRanksMixedVerdictsBySize(t *testing.T) {
	row := func(v core.Verdict, size int64, path string) reviewRow {
		return reviewRow{ReviewEntry: clean.ReviewEntry{Kind: "category", Category: "caches.user", Verdict: v, SizeBytes: size, Path: path}, Tier: "protected"}
	}
	// Kept rows (small) come first from BuildReview, then review rows (big).
	var rows []reviewRow
	for i := 0; i < 6; i++ {
		rows = append(rows, row(core.Keep, int64(10+i), "/keep"+strconv.Itoa(i)))
	}
	for i := 0; i < 3; i++ {
		rows = append(rows, row(core.Review, int64(1000+i), "/big"+strconv.Itoa(i)))
	}
	out, more := collapseReview(rows, 5)
	var paths []string
	for _, r := range out {
		paths = append(paths, r.Path)
	}
	if got, want := strings.Join(paths, " "), "/big2 /big1 /big0 /keep5 /keep4"; got != want {
		t.Fatalf("shown:\n got %s\nwant %s", got, want)
	}
	if m := more[4]; m.N != 4 || m.Bytes != 10+11+12+13 {
		t.Fatalf("summary: %+v", m)
	}
}

// shellWords splits a printed command the way a POSIX shell would for the
// quoting cliArg produces (bare words and '...' with '\” escapes).
func shellWords(s string) []string {
	var words []string
	var cur strings.Builder
	in, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in && c == '\'':
			in = false
		case in:
			cur.WriteByte(c)
		case c == '\'':
			in, quoted = true, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == ' ':
			if cur.Len() > 0 || quoted {
				words = append(words, cur.String())
			}
			cur.Reset()
			quoted = false
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 || quoted {
		words = append(words, cur.String())
	}
	return words
}

// blobsFixture is cacheFixture plus 9 old blobs that only the config file
// written at cfg (a test.blobs review category) matches.
func blobsFixture(t *testing.T, cfg string) *testfix.Fix {
	t.Helper()
	f := cacheFixture(t)
	old := time.Now().Add(-60 * 24 * time.Hour)
	for i := 0; i < 9; i++ {
		p := filepath.Join(f.Home, "blobs", "blob-"+strconv.Itoa(i))
		f.SafePath(p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 100000+i*1000), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, old, old)
	}
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`version: 1
categories:
  - id: test.blobs
    labels: {en: "Blobs"}
    safety_class: S1
    verdict: review
    confirmed: true
    reason: "Test blobs."
    match:
      paths: ["~/blobs/*"]
      type: any
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// moreCommand is the command on the "+ N more" line for category.
func moreCommand(t *testing.T, out, category string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "see them: "); i >= 0 && strings.Contains(line, category) {
			return line[i+len("see them: "):]
		}
	}
	t.Fatalf("no + more line for %s:\n%s", category, out)
	return ""
}

// The "+ N more" command scans the way the listing did: a category that
// only a --config file defines is still there when it runs.
func TestReviewMoreCommandKeepsScanOptions(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "my config's dir", "c.yaml")
	blobsFixture(t, cfg)

	code, out, errb := bb(t, "review", "--config", cfg, "--budget", "0")
	if code != 0 {
		t.Fatalf("review exit %d\n%s\n%s", code, out, errb)
	}
	cmd := moreCommand(t, out, "test.blobs")
	args := shellWords(cmd)
	want := []string{"review", "--tier", "review", "--category", "test.blobs", "--budget", "0s", "--config", cfg}
	if strings.Join(args[1:], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("printed command %q\n parsed %q\n want   %q", cmd, args[1:], want)
	}
	if !strings.Contains(out, "review --all --budget 0s --config '") {
		t.Fatalf("the --all hint drops --config:\n%s", out)
	}
	code, out, errb = bb(t, args[1:]...)
	if code != 0 || strings.Contains(out, "Nothing matches") || len(numbered(t, out)) != 9 {
		t.Fatalf("running %q: exit %d, %d rows\n%s\n%s", cmd, code, len(numbered(t, out)), out, errb)
	}
}

// A --config or --roots value that starts with "-" must be typed joined to
// its flag (--config=-rules.yaml); the printed commands keep it that way,
// so they run as printed.
func TestReviewMoreCommandDashLeadingValues(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conf")
	blobsFixture(t, filepath.Join(dir, "-rules.yaml"))
	if err := os.MkdirAll(filepath.Join(dir, "-roots"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	code, out, errb := bb(t, "review", "--config=-rules.yaml", "--roots=-roots", "--budget", "0")
	if code != 0 {
		t.Fatalf("review exit %d\n%s\n%s", code, out, errb)
	}
	cmd := moreCommand(t, out, "test.blobs")
	args := shellWords(cmd)
	want := []string{"review", "--tier", "review", "--category", "test.blobs", "--budget", "0s", "--config=-rules.yaml", "--roots=-roots"}
	if strings.Join(args[1:], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("printed command %q\n parsed %q\n want   %q", cmd, args[1:], want)
	}
	if !strings.Contains(out, "review --all --budget 0s --config=-rules.yaml --roots=-roots") {
		t.Fatalf("the --all hint splits a dash-leading value from its flag:\n%s", out)
	}
	code, out, errb = bb(t, args[1:]...)
	if code != 0 || len(numbered(t, out)) != 9 {
		t.Fatalf("running %q: exit %d, %d rows\n%s\n%s", cmd, code, len(numbered(t, out)), out, errb)
	}
}

func TestFlagArg(t *testing.T) {
	cases := map[[2]string]string{
		{"config", "/a/c.yaml"}:     "--config /a/c.yaml",
		{"config", "-rules.yaml"}:   "--config=-rules.yaml",
		{"roots", "-a b,c"}:         "--roots='-a b,c'",
		{"budget", "-1s"}:           "--budget=-1s", // not a number: the parser takes it for a flag
		{"budget", "-1"}:            "--budget -1",  // a negative number is a value word
		{"category", "--x"}:         "--category=--x",
		{"category", "logs.old"}:    "--category logs.old",
		{"config", "it's -here"}:    `--config 'it'\''s -here'`,
		{"config", ""}:              "--config ''",
		{"category", "-$(touch x)"}: "--category='-$(touch x)'",
	}
	for in, want := range cases {
		got := flagArg(in[0], in[1])
		if got != want {
			t.Errorf("flagArg(%q, %q) = %s, want %s", in[0], in[1], got, want)
		}
		w := shellWords(got)
		joined := strings.Join(w, " ")
		if joined != "--"+in[0]+" "+in[1] && joined != "--"+in[0]+"="+in[1] {
			t.Errorf("flagArg(%q, %q) does not round-trip: %q", in[0], in[1], w)
		}
	}
}

func TestCLIArg(t *testing.T) {
	cases := map[string]string{
		"logs.old":        "logs.old",
		"/a/b,~/c":        "'/a/b,~/c'",
		"1m30s":           "1m30s",
		"it's here":       `'it'\''s here'`,
		"":                "''",
		"$(touch x)":      "'$(touch x)'",
		"/Users/x/c.yaml": "/Users/x/c.yaml",
	}
	for in, want := range cases {
		if got := cliArg(in); got != want {
			t.Errorf("cliArg(%q) = %s, want %s", in, got, want)
		}
		if w := shellWords("x " + cliArg(in)); len(w) != 2 || w[1] != in {
			t.Errorf("cliArg(%q) does not round-trip: %q", in, w)
		}
	}
}
