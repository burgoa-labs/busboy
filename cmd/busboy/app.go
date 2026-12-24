package main

// The full-screen app: bare busboy (or bb) on a terminal. It mirrors Claude
// Code's layout (header, scrolling output, an input line between rules, a
// status line) and runs every command in-process through run(), so output,
// flags and confirmations are exactly the CLI's.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
)

// Smallest window the app draws in; below it, it says so instead.
const appMinW, appMinH = 56, 14

// inApp is set while the app runs, so a command can never open a second app.
var inApp bool

// noUIEnv reports BUSBOY_NO_UI=1 (anything but empty, 0 or false).
func noUIEnv() bool {
	v := strings.TrimSpace(os.Getenv("BUSBOY_NO_UI"))
	return v != "" && v != "0" && !strings.EqualFold(v, "false")
}

// appTTY reports whether bare busboy may open the app: stdin and stdout must
// both be real terminals. Tests swap it.
var appTTY = func(stdout io.Writer) bool {
	if inApp || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := stdout.(*os.File)
	return ok && term.IsTerminal(int(f.Fd())) && term.IsTerminal(int(os.Stdin.Fd()))
}

// ---------- in-process command I/O ----------

// appSink collects one command's stdout and stderr, in order.
type appSink struct {
	mu     sync.Mutex
	buf    []byte
	notify func()
}

func (s *appSink) write(p []byte) {
	s.mu.Lock()
	s.buf = append(s.buf, p...)
	s.mu.Unlock()
	if s.notify != nil {
		s.notify()
	}
}

func (s *appSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.buf)
}

// appOut is the writer a command gets. stdout claims to be a terminal (so
// commands ask their usual questions and use colour); stderr does not (so
// spinners stay off: the app draws its own).
type appOut struct {
	sink  *appSink
	tty   bool
	width int
}

func (o *appOut) Write(p []byte) (int, error) { o.sink.write(p); return len(p), nil }
func (o *appOut) appTTY() bool                { return o.tty }
func (o *appOut) appWidth() int               { return o.width }

// appStdin feeds a command's questions from the app's input line. Each Read
// tells the app a command is waiting, then blocks for the line the user
// types. Cancelling (Esc, ctrl+c) returns EOF, which every prompt reads as no.
type appStdin struct {
	ctx   context.Context
	ask   func()
	lines chan string
	rest  []byte
}

func (r *appStdin) Read(p []byte) (int, error) {
	if len(r.rest) > 0 {
		n := copy(p, r.rest)
		r.rest = r.rest[n:]
		return n, nil
	}
	if r.ctx.Err() != nil {
		return 0, io.EOF
	}
	r.ask()
	select {
	case line := <-r.lines:
		n := copy(p, line)
		r.rest = []byte(line[n:])
		return n, nil
	case <-r.ctx.Done():
		return 0, io.EOF
	}
}

// appExec runs a full-screen command (map, tree) with the real terminal while
// the app steps aside.
type appExec struct{ args []string }

func (e *appExec) Run() error {
	stdin = os.Stdin
	run(e.args, os.Stdout, os.Stderr)
	return nil
}
func (e *appExec) SetStdin(io.Reader)  {}
func (e *appExec) SetStdout(io.Writer) {}
func (e *appExec) SetStderr(io.Writer) {}

// ---------- header and status data ----------

type holdInfo struct {
	Batches, Items int
	Bytes          int64
	Expired        expiryInfo
	Next           time.Time // soonest expiry of a batch that hasn't expired
	LastClean      time.Time
	Unreadable     bool // a batch or holding itself can't be read
}

func readHoldInfo() holdInfo {
	now := time.Now()
	bs, err := clean.Batches()
	h := holdInfo{Expired: holdingExpiry(bs, now), Unreadable: err != nil}
	for _, b := range bs {
		h.Batches++
		h.Items += len(b.Items)
		h.Bytes += b.Bytes()
		if at := b.ExpiresAt(h.Expired.Days); !at.IsZero() && now.Before(at) && (h.Next.IsZero() || at.Before(h.Next)) {
			h.Next = at
		}
	}
	for _, e := range readHistory(false) {
		if e.Action == "move" {
			h.LastClean = e.Time
			break
		}
	}
	return h
}

type appSafe struct {
	Bytes      int64
	Items      int
	Incomplete bool
	Err        error
}

// appSafeScan counts "safe to clear" the way now does. Read-only.
func appSafeScan(ctx context.Context) appSafe {
	cfg, err := config.Load("")
	if err != nil {
		return appSafe{Err: err}
	}
	rep, err := doScanCtx(ctx, cfg, nil, false, i18n.Detect(""), 90*time.Second, nil)
	if err != nil {
		return appSafe{Err: err}
	}
	if ctx.Err() != nil {
		return appSafe{Err: ctx.Err()}
	}
	_, _, plan, _, _ := nowPlan(rep.Items)
	return appSafe{Bytes: plan.Bytes, Items: len(plan.Items), Incomplete: rep.Incomplete}
}

// ---------- model ----------

type appDeps struct {
	exec       func(args []string, stdout, stderr io.Writer) int
	hold       func() holdInfo
	safe       func(ctx context.Context) appSafe
	fullScreen func(args []string) tea.Cmd // nil when there is no real terminal
	cwd        string
	lang       string
	now        func() time.Time
}

func realAppDeps() appDeps {
	wd, _ := os.Getwd()
	return appDeps{
		exec: run, hold: readHoldInfo, safe: appSafeScan, cwd: wd, lang: i18n.Detect(""), now: time.Now,
		fullScreen: func(args []string) tea.Cmd {
			return tea.Exec(&appExec{args: args}, func(error) tea.Msg { return appExecDone{args: args} })
		},
	}
}

type (
	appOutMsg  struct{}
	appAskMsg  struct{ run *appRun }
	appDoneMsg struct {
		run  *appRun
		code int
	}
	appHoldMsg struct{ h holdInfo }
	appSafeMsg struct {
		gen int
		s   appSafe
	}
	appPhTick   struct{}
	appSpinTick struct{}
	appExecDone struct{ args []string }
)

type appRun struct {
	label      string
	args       []string
	start      time.Time
	mark       core.MeterMark // live files · bytes · rate for this command
	sink       *appSink
	in         *appStdin
	cancel     context.CancelFunc
	asking     bool
	cancelling bool
}

type appStyles struct {
	title, dim, rule, white, sel, group lipgloss.Style
}

func newAppStyles() appStyles {
	white, ink := lipgloss.Color("#FFFFFF"), lipgloss.Color("#111111")
	return appStyles{
		title: lipgloss.NewStyle().Bold(true).Foreground(white),
		dim:   lipgloss.NewStyle().Foreground(lipgloss.Color("#8A8A8A")),
		rule:  lipgloss.NewStyle().Foreground(lipgloss.Color("#4A4A4A")),
		white: lipgloss.NewStyle().Foreground(white),
		sel:   lipgloss.NewStyle().Background(white).Foreground(ink).Bold(true),
		group: lipgloss.NewStyle().Foreground(lipgloss.Color("#B0B0B0")).Bold(true),
	}
}

var appPlaceholders = []string{`Try "how much can I free?"`, `Try "quick --dry-run"`, `Try "docker"`, `Try "history"`, `Try "what's in holding"`}

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Commands that never scan, so they run even while the header is scanning.
var appNoScan = map[string]bool{"history": true, "status": true, "docker": true, "help": true, "version": true, "paths": true, "stats": true, "storage": true, "telemetry": true}

// Commands that change holding or what's safe; the header rescans after them.
var appChanges = map[string]bool{"quick": true, "clean": true, "rm": true, "undo": true, "restore": true, "empty": true, "done": true, "protect": true, "unprotect": true}

type appModel struct {
	d          appDeps
	st         appStyles
	w, h       int
	in         textinput.Model
	lines      []string // finished transcript, raw (ANSI allowed)
	run        *appRun
	pending    string // a command typed while the startup scan finishes
	scroll     int    // lines scrolled up from the bottom
	menuForced bool
	menuSel    int
	hist       []string
	histPos    int
	ph         int
	spin       int
	spinning   bool
	hold       holdInfo
	safe       appSafe
	safeHave   bool
	safeBusy   bool
	safeGen    int
	safeCancel context.CancelFunc
	holdBusy   int
	safeStale  bool
	ev         chan tea.Msg
	lastCode   int
}

func newAppModel(d appDeps) *appModel {
	st := newAppStyles()
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = appPlaceholders[0]
	ts := textinput.DefaultDarkStyles()
	for _, s := range []*textinput.StyleState{&ts.Focused, &ts.Blurred} {
		s.Text, s.Placeholder, s.Prompt = st.white, st.dim, st.white
	}
	ts.Cursor.Color, ts.Cursor.Blink = lipgloss.Color("#FFFFFF"), false
	in.SetStyles(ts)
	in.Focus()
	if d.now == nil {
		d.now = time.Now
	}
	return &appModel{d: d, st: st, in: in, ev: make(chan tea.Msg, 256)}
}

func (m *appModel) listen() tea.Cmd {
	ch := m.ev
	return func() tea.Msg { return <-ch }
}

// refreshHold and startSafe report back on m.ev, like commands do, so the
// frame driver and tests see them without a Bubble Tea program.
func (m *appModel) refreshHold() tea.Cmd {
	hold, ev := m.d.hold, m.ev
	m.holdBusy++
	go func() {
		defer recordGoroutinePanic()
		ev <- appHoldMsg{hold()}
	}()
	return nil
}

func (m *appModel) startSafe() tea.Cmd {
	if m.safeCancel != nil {
		m.safeCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.safeGen++
	m.safeBusy, m.safeCancel = true, cancel
	gen, safe, ev := m.safeGen, m.d.safe, m.ev
	go func() {
		defer recordGoroutinePanic()
		ev <- appSafeMsg{gen, safe(ctx)}
	}()
	return m.ensureSpin()
}

func (m *appModel) ensureSpin() tea.Cmd {
	if m.spinning {
		return nil
	}
	m.spinning = true
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return appSpinTick{} })
}

func phTick() tea.Cmd {
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg { return appPhTick{} })
}

func (m *appModel) Init() tea.Cmd {
	return tea.Batch(m.listen(), m.refreshHold(), m.startSafe(), phTick())
}

func (m *appModel) busy() bool { return m.run != nil || m.pending != "" || m.safeBusy }

func (m *appModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.in.SetWidth(max(10, m.w-6))
		return m, nil
	case appOutMsg:
		return m, m.listen()
	case appAskMsg:
		if msg.run == m.run && m.run != nil {
			m.run.asking = true
			m.menuForced = false
			m.in.SetValue("")
			m.in.Placeholder = "type your answer, then Enter"
		}
		return m, m.listen()
	case appDoneMsg:
		return m, tea.Batch(m.listen(), m.finish(msg))
	case appHoldMsg:
		m.hold = msg.h
		m.holdBusy--
		return m, m.listen()
	case appSafeMsg:
		if msg.gen != m.safeGen {
			return m, m.listen()
		}
		m.safeBusy = false
		if errors.Is(msg.s.Err, context.Canceled) {
			m.safeStale = true // stopped for a command or by Esc; keep the last count
		} else {
			m.safe, m.safeHave, m.safeStale = msg.s, true, false
		}
		if p := m.pending; p != "" {
			m.pending = ""
			return m, tea.Batch(m.listen(), m.submit(p))
		}
		return m, m.listen()
	case appPhTick:
		m.ph++
		if m.run == nil || !m.run.asking {
			m.in.Placeholder = appPlaceholders[m.ph%len(appPlaceholders)]
		}
		return m, phTick()
	case appSpinTick:
		if !m.busy() {
			m.spinning = false
			return m, nil
		}
		m.spin++
		return m, tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return appSpinTick{} })
	case appExecDone:
		m.lines = append(m.lines, m.st.dim.Render("  back from "+prog()+" "+strings.Join(msg.args, " ")))
		return m, m.refreshHold()
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.scroll += 3
		case tea.MouseWheelDown:
			m.scroll = max(0, m.scroll-3)
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *appModel) menuOpen() bool {
	if m.run != nil && m.run.asking {
		return false
	}
	return m.menuForced || strings.HasPrefix(m.in.Value(), "/")
}

func (m *appModel) menuQuery() string {
	return strings.TrimSpace(strings.TrimPrefix(m.in.Value(), "/"))
}

func (m *appModel) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "ctrl+c":
		switch {
		case m.run != nil:
			m.cancelRun()
		case m.pending != "":
			m.pending = ""
		case m.in.Value() != "" || m.menuForced:
			m.in.SetValue("")
			m.menuForced = false
		default:
			return m, m.quit()
		}
		return m, nil
	case "ctrl+d":
		if m.run == nil && m.in.Value() == "" {
			return m, m.quit()
		}
		return m, nil
	case "esc":
		switch {
		case m.menuOpen():
			m.menuForced = false
			if strings.HasPrefix(m.in.Value(), "/") {
				m.in.SetValue("")
			}
		case m.run != nil:
			m.cancelRun()
		case m.safeBusy:
			m.safeCancel() // stop the header scan; its partial count stays marked
		default:
			m.in.SetValue("")
		}
		return m, nil
	case "tab":
		if m.run != nil && m.run.asking {
			return m, nil
		}
		m.menuForced = !m.menuOpen()
		if !m.menuForced && strings.HasPrefix(m.in.Value(), "/") {
			m.in.SetValue("")
		}
		m.menuSel = 0
		return m, nil
	case "up", "down":
		up := k.String() == "up"
		if m.menuOpen() {
			n := len(menuFilter(m.menuQuery()))
			if n > 0 {
				if up {
					m.menuSel = (m.menuSel + n - 1) % n
				} else {
					m.menuSel = (m.menuSel + 1) % n
				}
			}
			return m, nil
		}
		if m.run == nil && len(m.hist) > 0 {
			if up && m.histPos > 0 {
				m.histPos--
			} else if !up && m.histPos < len(m.hist) {
				m.histPos++
			}
			if m.histPos < len(m.hist) {
				m.in.SetValue(m.hist[m.histPos])
			} else {
				m.in.SetValue("")
			}
			m.in.CursorEnd()
		}
		return m, nil
	case "pgup":
		m.scroll += max(1, m.bodyHeight()-1)
		return m, nil
	case "pgdown":
		m.scroll = max(0, m.scroll-max(1, m.bodyHeight()-1))
		return m, nil
	case "ctrl+l":
		if m.run == nil {
			m.lines, m.scroll = nil, 0
		}
		return m, nil
	case "enter":
		if m.menuOpen() {
			return m, m.pickMenu()
		}
		v := m.in.Value()
		if m.run != nil {
			if m.run.asking {
				m.answer(v) // Enter answers the running command's question
				return m, nil
			}
			// Enter while a command runs (no question): say so instead of
			// dropping it silently. What was typed stays.
			m.say("  " + commandRunning + ".")
			return m, nil
		}
		m.in.SetValue("")
		return m, m.submit(v)
	}
	before := m.in.Value()
	var cmd tea.Cmd
	m.in, cmd = m.in.Update(k)
	if m.in.Value() != before {
		m.menuSel = 0
	}
	return m, cmd
}

// quit stops the header scan and leaves. Quitting is only offered while no
// command runs (ctrl+c cancels a running command first).
func (m *appModel) quit() tea.Cmd {
	if m.safeCancel != nil {
		m.safeCancel()
	}
	return tea.Quit
}

func (m *appModel) pickMenu() tea.Cmd {
	list := menuFilter(m.menuQuery())
	m.menuForced = false
	if m.run != nil || m.pending != "" {
		m.in.SetValue("")
		m.say("  " + commandRunning + ".")
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	e := list[min(m.menuSel, len(list)-1)]
	m.menuSel = 0
	if menuNeedsArgs[e.name] {
		m.in.SetValue(e.name + " ")
		m.in.CursorEnd()
		return nil
	}
	m.in.SetValue("")
	return m.submit(e.name)
}

func (m *appModel) answer(v string) {
	r := m.run
	r.sink.write([]byte(v + "\n")) // echo, as a terminal would
	r.asking = false
	m.in.SetValue("")
	m.in.Placeholder = appPlaceholders[m.ph%len(appPlaceholders)]
	r.in.lines <- v + "\n"
}

func (m *appModel) cancelRun() {
	if m.run == nil || m.run.cancelling {
		return
	}
	m.run.cancelling, m.run.asking = true, false
	m.in.SetValue("")
	m.in.Placeholder = appPlaceholders[m.ph%len(appPlaceholders)]
	m.run.cancel()
}

func (m *appModel) echo(v string) string {
	return m.st.white.Render("❯ " + v)
}

func (m *appModel) say(s string) {
	m.lines = append(m.lines, m.st.dim.Render(s))
}

// commandRunning is what the app says when something tries to start a
// command while another one (or its question) is still running.
const commandRunning = "a command is running; wait for it to finish (Esc or ctrl+c cancels it)"

// submit resolves what was typed and runs it. Only one command runs at a
// time: while one (or its prompt) is running, or one is waiting for the
// header scan to stop, nothing else starts.
func (m *appModel) submit(v string) tea.Cmd {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if m.run != nil || m.pending != "" {
		m.say("  " + commandRunning + ".")
		return nil
	}
	if len(m.hist) == 0 || m.hist[len(m.hist)-1] != v {
		m.hist = append(m.hist, v)
	}
	m.histPos = len(m.hist)
	switch strings.ToLower(v) {
	case "exit", "quit", ":q", "/exit", "/quit":
		return m.quit()
	case "clear", "/clear":
		m.lines, m.scroll = nil, 0
		return nil
	}
	args, phrase, perr := resolveInputErr(v)
	if perr != nil {
		m.lines = append(m.lines, "", m.echo(v))
		m.say("  " + perr.Error() + ". Nothing ran.")
		return nil
	}
	if args == nil {
		m.lines = append(m.lines, "", m.echo(v))
		m.say("  Not a command or a phrase busboy knows. Press / for commands, or try \"how much can I free?\"")
		return nil
	}
	if m.safeBusy && !appNoScan[args[0]] {
		// Scans never overlap: stop the header's scan, run this when it has stopped.
		m.safeCancel()
		m.pending = v
		return m.ensureSpin()
	}
	m.lines = append(m.lines, "", m.echo(v))
	label := prog() + " " + strings.Join(args, " ")
	if phrase || strings.Join(strings.Fields(strings.TrimPrefix(v, "/")), " ") != strings.Join(args, " ") {
		m.say("  → " + label)
	}
	m.scroll = 0
	switch args[0] {
	case "map", "tree":
		if m.d.fullScreen != nil {
			return m.d.fullScreen(args)
		}
		m.say("  " + label + " opens its own full-screen view. Run it from your shell.")
		return nil
	case "mcp":
		m.say("  mcp is a server for AI agents. Add it to your agent's config instead (" + prog() + " help mcp).")
		return nil
	}
	return m.startRun(args, label)
}

func (m *appModel) bodyWidth() int { return max(20, m.w-2) }

func (m *appModel) startRun(args []string, label string) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	ev := m.ev
	sink := &appSink{notify: func() {
		select {
		case ev <- appOutMsg{}:
		default:
		}
	}}
	r := &appRun{label: label, args: args, start: m.d.now(), sink: sink, cancel: cancel, mark: core.Read.Mark()}
	r.in = &appStdin{ctx: ctx, lines: make(chan string, 1), ask: func() { ev <- appAskMsg{r} }}
	w := m.bodyWidth()
	out, errw := &appOut{sink: sink, tty: true, width: w}, &appOut{sink: sink, width: w}
	stdin, scanCtx = r.in, ctx
	m.run = r
	exec := m.d.exec
	go func() {
		defer recordGoroutinePanic()
		code := exec(args, out, errw)
		ev <- appDoneMsg{r, code}
	}()
	return m.ensureSpin()
}

func (m *appModel) finish(msg appDoneMsg) tea.Cmd {
	r := msg.run
	if r != m.run || r == nil {
		return nil
	}
	m.run = nil
	stdin, scanCtx = os.Stdin, context.Background()
	m.lines = append(m.lines, splitOutput(r.sink.String())...)
	switch {
	case r.cancelling && appChanges[r.args[0]]:
		m.say("  Cancelled. Anything you had already confirmed finished first (" + prog() + " status shows holding).")
	case r.cancelling:
		m.say("  Cancelled.")
	case msg.code != 0:
		m.say(fmt.Sprintf("  exit %d", msg.code))
	}
	m.lastCode = msg.code
	m.in.Placeholder = appPlaceholders[m.ph%len(appPlaceholders)]
	cmds := []tea.Cmd{m.refreshHold()}
	if appChanges[r.args[0]] || (m.safeStale && !m.safeBusy && !appNoScan[r.args[0]]) {
		cmds = append(cmds, m.startSafe())
	}
	return tea.Batch(cmds...)
}

// splitOutput turns command output into lines: CRLF and carriage-return
// redraws collapse to what a terminal would show, tabs become spaces.
func splitOutput(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	out := strings.Split(s, "\n")
	for i, l := range out {
		if j := strings.LastIndex(l, "\r"); j >= 0 {
			if rest := l[j+1:]; rest != "" {
				l = rest
			} else {
				l = l[:j]
			}
		}
		out[i] = strings.ReplaceAll(l, "\t", "    ")
	}
	return out
}

// ---------- view ----------

func (m *appModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "busboy"
	return v
}

// render draws one frame as text; frame captures and tests read it directly.
func (m *appModel) render() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	if m.w < appMinW || m.h < appMinH {
		return fmt.Sprintf("busboy needs a window at least %d×%d (this one is %d×%d).", appMinW, appMinH, m.w, m.h)
	}
	cw := m.w - 2
	var rows []string
	rows = append(rows, m.header(cw)...)
	rows = append(rows, "")
	foot := m.footer(cw)
	bodyH := m.h - len(rows) - 1 - 3 - len(foot)
	rows = append(rows, m.body(cw, bodyH)...)
	rows = append(rows, m.activity(cw))
	rule := m.st.rule.Render(strings.Repeat("─", cw))
	prompt := m.st.white.Render("❯ ")
	if m.run != nil && m.run.asking {
		prompt = m.st.title.Render("? ")
	}
	rows = append(rows, rule, prompt+m.in.View(), rule)
	rows = append(rows, foot...)
	for i, r := range rows {
		rows[i] = " " + ansi.Truncate(r, cw, "…")
	}
	return strings.Join(rows, "\n")
}

func (m *appModel) bodyHeight() int {
	return max(1, m.h-headerRows-1-1-3-len(m.footer(max(20, m.w-2))))
}

const headerRows = 5

// appMark approximates assets/brand/busboy-mark.svg: two sparkles and a
// tilted broom, inside a small rounded box.
var appMark = [3]string{"  ✧  ╱ ", " ✦  ╱  ", " ▟██▛  "}

func (m *appModel) header(cw int) []string {
	b, w := m.st.rule, m.st.white
	box := []string{b.Render("╭───────╮")}
	for _, l := range appMark {
		box = append(box, b.Render("│")+w.Render(l)+b.Render("│"))
	}
	box = append(box, b.Render("╰───────╯"))
	text := []string{
		"",
		m.st.title.Render("busboy v" + version),
		m.st.dim.Render(m.summary()),
		m.st.dim.Render(shortHome(m.d.cwd)),
		"",
	}
	out := make([]string, headerRows)
	for i := range out {
		out[i] = box[i] + "  " + text[i]
	}
	return out
}

// summary is the header's live line, e.g. "698.5 MB safe to clear · 500.0 MB in holding".
func (m *appModel) summary() string {
	var safe string
	switch {
	case m.safeBusy && !m.safeHave:
		safe = spinFrames[m.spin%len(spinFrames)] + " scanning…"
	case !m.safeHave && m.safeStale:
		safe = "scan stopped"
	case !m.safeHave:
		safe = "not scanned"
	case m.safe.Err != nil:
		safe = "couldn't scan"
	case m.safe.Items == 0 && !m.safe.Incomplete:
		safe = "nothing safe to clear"
	default:
		safe = i18n.Size(m.d.lang, m.safe.Bytes) + " safe to clear"
		if m.safe.Incomplete {
			safe += " (partial)"
		}
	}
	if m.safeBusy && m.safeHave {
		safe += " " + spinFrames[m.spin%len(spinFrames)]
	}
	hold := "nothing in holding"
	if m.hold.Items > 0 {
		hold = i18n.Size(m.d.lang, m.hold.Bytes) + " in holding"
	}
	return safe + " · " + hold
}

func (m *appModel) body(cw, h int) []string {
	src := m.lines
	if m.run != nil {
		src = append(append([]string{}, m.lines...), splitOutput(m.run.sink.String())...)
		// a prompt with no newline yet is still the last line
		if s := m.run.sink.String(); strings.HasSuffix(s, "\n\n") {
			src = append(src, "")
		}
	}
	var lines []string
	for _, l := range src {
		lines = append(lines, strings.Split(ansi.Wrap(l, cw, ""), "\n")...)
	}
	if h < 1 {
		return nil
	}
	maxScroll := max(0, len(lines)-h)
	if m.scroll > maxScroll {
		m.scroll = maxScroll
	}
	end := len(lines) - m.scroll
	start := max(0, end-h)
	out := append([]string{}, lines[start:end]...)
	for len(out) < h {
		out = append(out, "")
	}
	return out
}

// activity is the line above the input: what's running, what's asked, or a
// quiet reminder that nothing moves without a yes.
func (m *appModel) activity(cw int) string {
	sp := spinFrames[m.spin%len(spinFrames)]
	switch {
	case m.run != nil && m.run.cancelling:
		return m.st.dim.Render(sp + " cancelling " + m.run.label + "…")
	case m.run != nil && m.run.asking:
		return m.st.white.Render("? "+m.run.label+" is asking.") + m.st.dim.Render(" Type your answer, then Enter · esc answers no")
	case m.run != nil:
		secs := int(m.d.now().Sub(m.run.start).Seconds())
		live := ""
		if t := core.Read.ProgressText(m.run.mark); t != "" {
			live = " · " + t
		}
		return m.st.white.Render(sp+" "+m.run.label) + m.st.dim.Render(fmt.Sprintf(" · %ds%s · esc to cancel", secs, live))
	case m.pending != "":
		return m.st.dim.Render(sp + " stopping the header scan, then " + m.pending + " · ctrl+c drops it")
	}
	if m.scroll > 0 {
		return m.st.dim.Render(fmt.Sprintf("↑ scrolled %d lines · pgdn for newer", m.scroll))
	}
	hint := "◐ nothing moves until you confirm"
	return strings.Repeat(" ", max(0, cw-ansi.StringWidth(hint))) + m.st.dim.Render(hint)
}

func agoText(d time.Duration) string {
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

// footer is the status line, or the commands menu while it's open.
func (m *appModel) footer(cw int) []string {
	if m.menuOpen() {
		return m.menuRows(cw)
	}
	now := m.d.now()
	var left []string
	switch {
	case m.hold.Unreadable:
		left = append(left, "holding unreadable ("+prog()+" status)")
	case m.hold.Items == 0:
		left = append(left, "holding empty")
	default:
		s := "holding " + i18n.Size(m.d.lang, m.hold.Bytes)
		if m.hold.Expired.Batches > 0 {
			s += fmt.Sprintf(" · %s expired (%s empty --expired)", i18n.Size(m.d.lang, m.hold.Expired.Bytes), prog())
		} else if !m.hold.Next.IsZero() {
			s += " · next expiry in " + strings.TrimSuffix(agoText(m.hold.Next.Sub(now)), " ago")
		}
		left = append(left, s)
	}
	if m.hold.LastClean.IsZero() {
		left = append(left, "no cleans yet")
	} else {
		left = append(left, "last clean "+agoText(now.Sub(m.hold.LastClean)))
	}
	right := "/ commands · ctrl+c quit"
	if m.run != nil {
		right = "esc cancel"
	}
	l := strings.Join(left, " · ")
	gap := cw - ansi.StringWidth(l) - ansi.StringWidth(right)
	if gap < 2 {
		l = ansi.Truncate(l, max(0, cw-ansi.StringWidth(right)-2), "…")
		gap = max(2, cw-ansi.StringWidth(l)-ansi.StringWidth(right))
	}
	return []string{m.st.dim.Render(l + strings.Repeat(" ", gap) + right)}
}

// ---------- commands menu ----------

type menuEntry struct{ group, name, desc string }

// Commands that need an argument: picking one fills the input instead of running it.
var menuNeedsArgs = map[string]bool{"rm": true, "protect": true}

func menuEntries() []menuEntry {
	var out []menuEntry
	for _, g := range helpGroups {
		for _, c := range g.cmds {
			out = append(out, menuEntry{g.title, c, cmdHelp[c].short})
		}
	}
	return out
}

// menuFilter fuzzy-matches q against command names (strongest) and
// descriptions. An empty q keeps help's grouped order.
func menuFilter(q string) []menuEntry {
	all := menuEntries()
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return all
	}
	type scored struct {
		e menuEntry
		s int
	}
	var hits []scored
	for _, e := range all {
		s := 0
		desc := strings.ToLower(e.desc)
		switch {
		case e.name == q:
			s = 100
		case strings.HasPrefix(e.name, q):
			s = 80
		case strings.Contains(e.name, q):
			s = 60
		case subsequence(q, e.name):
			s = 40
		case strings.Contains(desc, q):
			s = 20
		}
		if s > 0 {
			hits = append(hits, scored{e, s})
		}
	}
	// stable: higher score first, then help order
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].s > hits[j-1].s; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	out := make([]menuEntry, len(hits))
	for i, h := range hits {
		out[i] = h.e
	}
	return out
}

func subsequence(q, s string) bool {
	i := 0
	for _, c := range s {
		if i < len(q) && rune(q[i]) == c {
			i++
		}
	}
	return i == len(q)
}

func (m *appModel) menuRows(cw int) []string {
	q := m.menuQuery()
	list := menuFilter(q)
	if len(list) == 0 {
		return []string{m.st.dim.Render("  no command matches \"" + q + "\" · esc closes")}
	}
	sel := min(m.menuSel, len(list)-1)
	type row struct {
		text  string
		entry int // -1 for a group heading
	}
	var rows []row
	last := ""
	for i, e := range list {
		if q == "" && e.group != last {
			rows = append(rows, row{m.st.group.Render(e.group), -1})
			last = e.group
		}
		line := fmt.Sprintf("  %-9s %s", e.name, e.desc)
		if i == sel {
			rows = append(rows, row{m.st.sel.Render(ansi.Truncate(padRight(line, cw), cw, "…")), i})
		} else {
			rows = append(rows, row{"  " + m.st.white.Render(fmt.Sprintf("%-9s", e.name)) + " " + m.st.dim.Render(e.desc), i})
		}
	}
	limit := max(3, min(14, m.h-headerRows-1-1-3-4))
	selRow := 0
	for i, r := range rows {
		if r.entry == sel {
			selRow = i
		}
	}
	start := 0
	if len(rows) > limit {
		start = min(max(0, selRow-limit/2), len(rows)-limit)
		rows = rows[start : start+limit]
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.text
	}
	return out
}

// ---------- entry points ----------

// startApp opens the app; tests swap it.
var startApp func(stdout, stderr io.Writer) int

func init() { startApp = runApp }

func runApp(stdout, stderr io.Writer) int {
	inApp = true
	defer func() { inApp = false }()
	m := newAppModel(realAppDeps())
	p := tea.NewProgram(m, tea.WithOutput(stdout))
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(stderr, prog()+":", err)
		recordAppError(err)
		return 1
	}
	return 0
}
