package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// appPhrases maps a few plain questions to commands. Fixed on purpose: no
// model guesses what a phrase means, and the app always shows what it ran.
var appPhrases = map[string]string{
	"how much can i free":       "now",
	"how much disk can i free":  "now",
	"how much space can i free": "now",
	"how much can i clear":      "now",
	"what can i free":           "now",
	"what can i clean":          "now",
	"where am i":                "now",
	"where are things":          "now",
	"clean up":                  "quick --dry-run",
	"clean up my mac":           "quick --dry-run",
	"free up space":             "quick --dry-run",
	"tidy up":                   "quick --dry-run",
	"what would you clean":      "clean --dry-run",
	"whats in holding":          "status",
	"what is in holding":        "status",
	"show holding":              "status",
	"whats expired":             "status",
	"what did you do":           "history",
	"what happened":             "history",
	"show history":              "history",
	"how much does docker use":  "docker",
	"docker usage":              "docker",
	"how much have i saved":     "stats",
	"lifetime savings":          "stats",
	"where did my space go":     "tree",
	"show the map":              "map",
	"put it back":               "undo",
	"undo that":                 "undo",
	"what can you do":           "help",
	"commands":                  "help",
}

// Commands run() knows that help doesn't list.
var appExtraCmds = map[string]bool{"version": true, "unprotect": true, "hooks": true, "standby": true}

func isAppCommand(s string) bool {
	_, ok := cmdHelp[s]
	return ok || appExtraCmds[s]
}

// normPhrase lowercases, drops punctuation and filler, and collapses spaces.
func normPhrase(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("’", "", "'", "", "?", " ", "!", " ", ".", " ", ",", " ", "\"", " ").Replace(s)
	f := strings.Fields(s)
	for len(f) > 0 && (f[0] == "please" || f[0] == "hey" || f[0] == "busboy" || f[0] == "bb") {
		f = f[1:]
	}
	return strings.Join(f, " ")
}

// resolveInput turns what was typed into run() args. A leading /, bb or
// busboy is optional. phrase is true when a plain phrase was mapped. Input
// that a shell would not accept (an unfinished quote, a trailing backslash)
// is an error: nothing runs.
func resolveInput(s string) (args []string, phrase bool) {
	args, phrase, _ = resolveInputErr(s)
	return args, phrase
}

func resolveInputErr(s string) (args []string, phrase bool, err error) {
	t := strings.TrimPrefix(strings.TrimSpace(s), "/")
	// A fixed phrase ("what's in holding") is matched first: its apostrophe
	// is not a quote.
	if c, ok := appPhrases[normPhrase(t)]; ok {
		return strings.Fields(c), true, nil
	}
	f, err := splitArgs(t)
	if err != nil {
		return nil, false, err
	}
	if len(f) > 0 && (f[0] == "bb" || f[0] == "busboy") {
		f = f[1:]
	}
	if len(f) == 0 {
		return []string{"help"}, false, nil
	}
	if isAppCommand(f[0]) {
		return f, false, nil
	}
	return nil, false, nil
}

// errUnfinishedQuote and errTrailingBackslash are input a shell would wait
// on: the app shows the error and runs nothing ("undo \" never becomes
// bare undo).
var (
	errUnfinishedQuote   = errors.New("unfinished quote: close it, then press Enter")
	errTrailingBackslash = errors.New("the line ends with a backslash: finish it, then press Enter")
)

// splitArgs splits like a shell for the simple cases: spaces separate words,
// single or double quotes keep spaces, a backslash escapes one character.
func splitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in, quote, esc := false, rune(0), false
	for _, c := range s {
		switch {
		case esc:
			cur.WriteRune(c)
			esc, in = false, true
		case c == '\\' && quote != '\'':
			esc = true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote, in = c, true
		case c == ' ' || c == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	if esc {
		return nil, errTrailingBackslash
	}
	if quote != 0 {
		return nil, errUnfinishedQuote
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

// ---------- frame captures ----------

// runAppFrame draws the app after scripted keys and exits: for screenshots
// and docs, like map --frame. Usage: busboy --app-frame 100x30 [--keys 'now\r'].
// Commands typed in the keys really run (in-process), so keep to read-only
// ones on a real machine.
func runAppFrame(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("--app-frame", stderr)
	keys := fs.String("keys", "", "keys to press first (\\r = Enter, \\t = Tab, \\e = Esc, \\d = Down)")
	noScan := fs.Bool("no-scan", false, "skip the header's safe-to-clear scan")
	if wantsHelp(args) {
		fmt.Fprint(stdout, usageText("--app-frame"))
		return 0
	}
	if !parseCmd(fs, args, stdout, "") {
		return 2
	}
	if fs.NArg() == 0 {
		return usageErr(stderr, "--app-frame", "give a size, like 100x30")
	}
	if !maxPositionals(fs, 1, stdout, "", false) {
		return 2
	}
	size := fs.Arg(0)
	w, h, ok := parseSize(size)
	if !ok {
		return usageErr(stderr, "--app-frame", fmt.Sprintf("bad size %q; use WxH, e.g. 100x30", size))
	}
	d := realAppDeps()
	d.fullScreen = nil
	if *noScan {
		d.safe = func(context.Context) appSafe { return appSafe{} }
	}
	m := newAppModel(d)
	inApp = true
	defer func() { inApp = false }()
	frame := appScript(m, w, h, *keys, !*noScan)
	profile := colorprofile.TrueColor
	if os.Getenv("NO_COLOR") != "" {
		profile = colorprofile.NoTTY
	}
	cw := &colorprofile.Writer{Forward: stdout, Profile: profile}
	fmt.Fprintln(cw, frame)
	return 0
}

func parseSize(s string) (int, int, bool) {
	if !sizeForm.MatchString(s) { // digits only: no sign, spaces or junk
		return 0, 0, false
	}
	a, b, _ := strings.Cut(strings.ToLower(s), "x")
	w, e1 := strconv.Atoi(a)
	h, e2 := strconv.Atoi(b)
	return w, h, e1 == nil && e2 == nil && w > 0 && h > 0
}

// appScript drives the model without a terminal: size, header data, then keys.
// After each key it waits for any command it started to finish or ask.
func appScript(m *appModel, w, h int, keys string, scan bool) string {
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.refreshHold()
	if scan {
		m.startSafe()
	}
	appPump(m)
	for _, k := range scriptKeys(keys) {
		m.Update(k)
		appPump(m)
	}
	m.spin = 0
	return m.render()
}

// appPump handles app events until nothing is running (or a command is
// asking) and the header data is in.
func appPump(m *appModel) {
	for (m.run != nil && !m.run.asking) || m.safeBusy || m.pending != "" || m.holdBusy > 0 {
		select {
		case msg := <-m.ev:
			m.Update(msg)
		case <-time.After(5 * time.Minute):
			return
		}
	}
	for {
		select {
		case msg := <-m.ev:
			m.Update(msg)
		default:
			return
		}
	}
}

func scriptKeys(s string) []tea.Msg {
	var out []tea.Msg
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'r', 'n':
				out = append(out, tea.KeyPressMsg{Code: tea.KeyEnter})
			case 't':
				out = append(out, tea.KeyPressMsg{Code: tea.KeyTab})
			case 'e':
				out = append(out, tea.KeyPressMsg{Code: tea.KeyEscape})
			case 'd':
				out = append(out, tea.KeyPressMsg{Code: tea.KeyDown})
			case 'u':
				out = append(out, tea.KeyPressMsg{Code: tea.KeyUp})
			default:
				out = append(out, tea.KeyPressMsg{Code: rune(s[i]), Text: string(s[i])})
			}
			continue
		}
		r := []rune(s[i:])[0]
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
		i += len(string(r)) - 1
	}
	return out
}
