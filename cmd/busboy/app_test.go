package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/burgoa-labs/busboy/internal/clean"
)

func fakeAppDeps(exec func([]string, io.Writer, io.Writer) int) appDeps {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	return appDeps{
		exec: exec,
		hold: func() holdInfo {
			return holdInfo{Batches: 1, Items: 3, Bytes: 500_000_000, Next: now.Add(11 * 24 * time.Hour), LastClean: now.Add(-3 * time.Hour)}
		},
		safe: func(context.Context) appSafe { return appSafe{Bytes: 698_500_000, Items: 30} },
		cwd:  "/tmp/code/web-app", lang: "en", now: func() time.Time { return now },
	}
}

// recorder is a fake run() that remembers what it was asked to run.
type recorder struct {
	mu   sync.Mutex
	runs [][]string
}

func (r *recorder) exec(args []string, out, _ io.Writer) int {
	r.mu.Lock()
	r.runs = append(r.runs, args)
	r.mu.Unlock()
	io.WriteString(out, "ran "+strings.Join(args, " ")+"\n")
	return 0
}

func (r *recorder) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.runs) == 0 {
		return ""
	}
	return strings.Join(r.runs[len(r.runs)-1], " ")
}

func plain(m *appModel) string { return ansi.Strip(m.render()) }

func typeKeys(m *appModel, keys string) {
	for _, k := range scriptKeys(keys) {
		m.Update(k)
		appPump(m)
	}
}

func newTestApp(t *testing.T, exec func([]string, io.Writer, io.Writer) int, w, h int) *appModel {
	t.Helper()
	m := newAppModel(fakeAppDeps(exec))
	appScript(m, w, h, "", true)
	return m
}

// Startup draws Claude Code's structure: header, rules around the
// input, a status line. Runs through a real Bubble Tea program (teatest).
func TestAppStartupRender(t *testing.T) {
	rec := &recorder{}
	m := newAppModel(fakeAppDeps(rec.exec))
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("busboy v1.0.0-dev")) && bytes.Contains(b, []byte("ctrl+c quit"))
	}, teatest.WithDuration(10*time.Second))
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	fm := tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*appModel)
	got := plain(fm)
	for _, want := range []string{"╭───────╮", "busboy v1.0.0-dev", "698.5 MB safe to clear · 500.0 MB in holding", "/tmp/code/web-app",
		"❯ Try \"how much can I free?\"", "holding 500.0 MB · next expiry in 11d · last clean 3h ago", "/ commands · ctrl+c quit"} {
		if !strings.Contains(got, want) {
			t.Fatalf("startup frame lacks %q:\n%s", want, got)
		}
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 30 {
		t.Fatalf("frame is %d lines, want 30", len(lines))
	}
	if strings.Count(got, strings.Repeat("─", 90)) != 2 {
		t.Fatalf("want two rules around the input:\n%s", got)
	}
	if v := fm.View(); !v.AltScreen {
		t.Fatal("the app must use the alternate screen")
	}
}

// / opens the grouped commands menu; typing filters it; Enter runs.
func TestAppCommandsMenu(t *testing.T) {
	if n := len(menuFilter("")); n != len(commands) {
		t.Fatalf("menu lists %d commands, help has %d", n, len(commands))
	}
	for q, first := range map[string]string{"hist": "history", "dock": "docker", "emp": "empty", "undo": "undo", "hsty": "history"} {
		if got := menuFilter(q); len(got) == 0 || got[0].name != first {
			t.Fatalf("filter %q: got %v, want %s first", q, got, first)
		}
	}
	if len(menuFilter("zzzz")) != 0 {
		t.Fatal("nonsense should match nothing")
	}
	rec := &recorder{}
	m := newTestApp(t, rec.exec, 100, 30)
	typeKeys(m, "/")
	f := plain(m)
	for _, want := range []string{"Everyday", "Look around", "now       Where things are now"} {
		if !strings.Contains(f, want) {
			t.Fatalf("menu lacks %q:\n%s", want, f)
		}
	}
	typeKeys(m, "\\u") // wraps to the last entry; the list scrolls to it
	if f := plain(m); !strings.Contains(f, "Setup") || !strings.Contains(f, "help      Show help") {
		t.Fatalf("menu should scroll to the selection:\n%s", f)
	}
	typeKeys(m, "dock")
	if f := plain(m); strings.Contains(f, "Everyday") || !strings.Contains(f, "docker    What Docker uses") {
		t.Fatalf("filtered menu:\n%s", f)
	}
	typeKeys(m, `\r`)
	if rec.last() != "docker" {
		t.Fatalf("Enter on docker ran %q", rec.last())
	}
	if f := plain(m); !strings.Contains(f, "ran docker") || strings.Contains(f, "Look around") {
		t.Fatalf("after run:\n%s", f)
	}
	// Tab opens it too; arrows move; commands that need a path fill the input.
	typeKeys(m, `\t`)
	if !m.menuOpen() {
		t.Fatal("tab should open the menu")
	}
	typeKeys(m, `\d\u`)
	typeKeys(m, `\e`)
	if m.menuOpen() {
		t.Fatal("esc should close the menu")
	}
	typeKeys(m, `/rm\r`)
	if m.in.Value() != "rm " || rec.last() != "docker" {
		t.Fatalf("rm should fill the input, got %q (last run %q)", m.in.Value(), rec.last())
	}
}

// Plain phrases map to fixed commands, and the app shows what it ran.
func TestAppPhraseMapping(t *testing.T) {
	cases := map[string]string{
		"how much can I free?":      "now",
		"How much disk can I free?": "now",
		"clean up":                  "quick --dry-run",
		"what's in holding":         "status",
		"What’s in holding?":        "status",
		"bb now":                    "now",
		"/docker":                   "docker",
		"busboy history --all":      "history --all",
		`rm "a b" --dry-run`:        "rm|a b|--dry-run",
		"please clean up":           "quick --dry-run",
	}
	for in, want := range cases {
		args, _ := resolveInput(in)
		got := strings.Join(args, " ")
		if strings.Contains(want, "|") {
			got = strings.Join(args, "|")
		}
		if got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
	if args, _ := resolveInput("delete everything now"); args != nil {
		t.Fatalf("unknown phrase resolved to %v", args)
	}
	rec := &recorder{}
	m := newTestApp(t, rec.exec, 100, 30)
	typeKeys(m, `how much can I free?\r`)
	f := plain(m)
	if rec.last() != "now" || !strings.Contains(f, "❯ how much can I free?") || !strings.Contains(f, "→ "+prog()+" now") || !strings.Contains(f, "ran now") {
		t.Fatalf("phrase run:\n%s", f)
	}
	typeKeys(m, `delete everything now\r`)
	if rec.last() != "now" || !strings.Contains(plain(m), "Not a command or a phrase busboy knows") {
		t.Fatalf("unknown input must not run anything:\n%s", plain(m))
	}
}

var typedRE = regexp.MustCompile(`Type "(remove \d+ items?)" to confirm`)

// Destructive commands keep the CLI's confirmations inside the app,
// on a fixture HOME: quick asks y/N, clean wants "remove N items", Esc
// and wrong answers move nothing; a phrase that does not match is a decline
// that says so.
func TestAppDestructiveConfirmFixture(t *testing.T) {
	f := cacheFixture(t)
	stdinTTY = func() bool { return true } // the app is a terminal
	t.Cleanup(func() { stdin = os.Stdin; scanCtx = context.Background() })
	d := fakeAppDeps(run)
	d.hold, d.safe = readHoldInfo, appSafeScan
	m := newAppModel(d)
	appScript(m, 120, 40, "", false)
	logs := filepath.Join(f.Home, ".bun/install/cache")
	held := func() int { bs, _ := clean.Batches(); return len(bs) }

	typeKeys(m, `quick\r`)
	if m.run == nil || !m.run.asking || !strings.Contains(plain(m), "[y/N]") || !strings.Contains(plain(m), "is asking") {
		t.Fatalf("quick should ask y/N in the app:\n%s", plain(m))
	}
	typeKeys(m, `n\r`)
	if m.run != nil || held() != 0 || !strings.Contains(plain(m), "Nothing moved.") {
		t.Fatalf("n must move nothing:\n%s", plain(m))
	}

	typeKeys(m, `clean\r`)
	match := typedRE.FindStringSubmatch(plain(m))
	if m.run == nil || !m.run.asking || match == nil {
		t.Fatalf("clean should ask for the typed confirmation:\n%s", plain(m))
	}
	typeKeys(m, `y\r`)
	if held() != 0 || !strings.Contains(plain(m), "That didn't match the phrase, so nothing moved.") {
		t.Fatalf("y is not the typed confirmation:\n%s", plain(m))
	}
	if _, err := os.Stat(logs); err != nil {
		t.Fatal("fixture file moved without confirmation")
	}

	typeKeys(m, `clean\r`)
	if m.run == nil || !m.run.asking {
		t.Fatal("clean should ask again")
	}
	typeKeys(m, `\e`)
	if m.run != nil || held() != 0 || !strings.Contains(plain(m), "Cancelled.") {
		t.Fatalf("esc must answer no:\n%s", plain(m))
	}

	typeKeys(m, `clean\r`)
	match = typedRE.FindStringSubmatch(plain(m))
	if match == nil {
		t.Fatalf("no typed prompt:\n%s", plain(m))
	}
	typeKeys(m, match[1]+`\r`)
	if held() != 1 {
		t.Fatalf("the exact typed confirmation should move the plan:\n%s", plain(m))
	}
	if _, err := os.Stat(logs); !os.IsNotExist(err) {
		t.Fatal("confirmed item should be in holding")
	}
	if stdin != io.Reader(os.Stdin) {
		t.Fatal("stdin must be restored after a run")
	}
}

// Off a terminal, bare busboy prints plain help, never the app.
func TestAppNonTTYFallback(t *testing.T) {
	called := false
	old := startApp
	startApp = func(io.Writer, io.Writer) int { called = true; return 0 }
	t.Cleanup(func() { startApp = old })
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 0 || called {
		t.Fatalf("exit %d, app opened %v", code, called)
	}
	if !strings.Contains(out.String(), "Usage: busboy <command> [flags]") || strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("want plain help:\n%q", out.String())
	}
	if appTTY(&out) {
		t.Fatal("a buffer is not a terminal")
	}
	inApp = true
	if appTTY(os.Stdout) {
		t.Fatal("no app inside the app")
	}
	inApp = false
}

// --no-ui and BUSBOY_NO_UI=1 keep today's plain behavior, even on a terminal.
func TestAppNoUI(t *testing.T) {
	called := 0
	oldS, oldT := startApp, appTTY
	startApp = func(io.Writer, io.Writer) int { called++; return 0 }
	appTTY = func(io.Writer) bool { return true }
	t.Cleanup(func() { startApp, appTTY = oldS, oldT })
	if code, _, _ := bb(t); code != 0 || called != 1 {
		t.Fatalf("on a terminal, bare busboy opens the app (called %d)", called)
	}
	code, out, _ := bb(t, "--no-ui")
	if code != 0 || called != 1 || !strings.Contains(out, "Usage: busboy") {
		t.Fatalf("--no-ui: exit %d, app %d:\n%s", code, called, out)
	}
	if _, out, _ := bb(t, "--no-ui", "version"); !strings.HasPrefix(out, "busboy 1.0.0-dev") {
		t.Fatalf("--no-ui version: %q", out)
	}
	t.Setenv("BUSBOY_NO_UI", "1")
	if _, out, _ := bb(t); called != 1 || !strings.Contains(out, "Usage: busboy") {
		t.Fatalf("BUSBOY_NO_UI=1 must print help (app %d)", called)
	}
	t.Setenv("BUSBOY_NO_UI", "0")
	if bb(t); called != 2 {
		t.Fatal("BUSBOY_NO_UI=0 leaves the app on")
	}
	if bb(t, "help"); called != 2 {
		t.Fatal("subcommands must stay plain")
	}
}

// Esc cancels a long scan; the spinner line says what's running.
func TestAppEscCancelsScan(t *testing.T) {
	started := make(chan struct{})
	exec := func(args []string, out, _ io.Writer) int {
		close(started)
		<-scanCtx.Done() // a scan honours the app's per-command context
		return 1
	}
	m := newTestApp(t, exec, 100, 30)
	t.Cleanup(func() { stdin = os.Stdin; scanCtx = context.Background() })
	for _, k := range scriptKeys(`scan\r`) {
		m.Update(k)
	}
	<-started
	if f := plain(m); !strings.Contains(f, prog()+" scan · ") || !strings.Contains(f, "esc to cancel") {
		t.Fatalf("running line:\n%s", f)
	}
	typeKeys(m, `\e`)
	appPump(m)
	if m.run != nil || !strings.Contains(plain(m), "Cancelled.") {
		t.Fatalf("esc should cancel:\n%s", plain(m))
	}
}

// Resize-aware with a minimum size; every line fits the width.
func TestAppSizes(t *testing.T) {
	rec := &recorder{}
	m := newTestApp(t, rec.exec, 40, 10)
	if !strings.Contains(plain(m), "needs a window at least") {
		t.Fatalf("tiny window: %s", plain(m))
	}
	for _, sz := range [][2]int{{80, 24}, {56, 14}, {160, 50}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		typeKeys(m, `history\r`)
		for _, open := range []bool{false, true} {
			if open {
				typeKeys(m, "/")
			}
			lines := strings.Split(plain(m), "\n")
			if len(lines) != sz[1] {
				t.Fatalf("%dx%d (menu %v): %d lines", sz[0], sz[1], open, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > sz[0] {
					t.Fatalf("%dx%d: line is %d wide: %q", sz[0], sz[1], w, l)
				}
			}
			if open {
				typeKeys(m, `\e`)
			}
		}
	}
}

// NO_COLOR frames carry no escape codes; colour frames use only the
// brand black and white plus grays for the app's own chrome.
func TestAppColorAndFrame(t *testing.T) {
	cacheFixture(t) // sets NO_COLOR
	code, out, errb := bb(t, "--app-frame", "90x24", "--no-scan", "--keys", `history\r`)
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "busboy v1.0.0-dev") || !strings.Contains(out, "❯ history") {
		t.Fatalf("NO_COLOR frame (exit %d, %s):\n%q", code, errb, out)
	}
	os.Unsetenv("NO_COLOR")
	_, out, _ = bb(t, "--app-frame", "90x24", "--no-scan", "--keys", "/")
	colors := regexp.MustCompile(`\x1b\[[0-9;]*?[34]8;2;(\d+);(\d+);(\d+)`).FindAllStringSubmatch(out, -1)
	if len(colors) == 0 {
		t.Fatal("colour frame has no colours")
	}
	for _, c := range colors {
		if c[1] != c[2] || c[2] != c[3] {
			t.Fatalf("app chrome must be black, white or gray, found rgb(%s,%s,%s)", c[1], c[2], c[3])
		}
	}
}

func TestAppVersionAndHelp(t *testing.T) {
	if version != "1.0.0-dev" {
		t.Fatal(version)
	}
	_, out, _ := bb(t, "help")
	if !strings.Contains(out, "--no-ui") || !strings.Contains(out, "full-screen") {
		t.Fatalf("help should mention the app and --no-ui:\n%s", out)
	}
}
