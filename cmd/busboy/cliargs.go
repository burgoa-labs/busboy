package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
)

// Argument handling shared by every command. A usage mistake (unknown flag,
// bad flag value, a word the command doesn't take) is reported on stderr as
//
//	bb volumes: unexpected argument "bogus"
//	usage: bb volumes [--json] | volumes (allow|deny) <path>
//	Run 'bb help volumes' for details.
//
// (or as the command's JSON error with --json), exits 2, and always happens
// before the command reads or changes anything.

// subUsage is the usage of sub-commands and of commands without a help page.
var subUsage = map[string]string{
	"auto status":     "auto status [--json]",
	"auto on":         "auto on [--time HH:MM] [--dry-run]",
	"auto off":        "auto off [--dry-run]",
	"auto run":        "auto run [--dry-run] [--json]",
	"volumes allow":   "volumes allow <path>",
	"volumes deny":    "volumes deny <path>",
	"hooks":           "hooks install [--apply]",
	"hooks install":   "hooks install [--apply]",
	"standby":         "standby install [--apply]",
	"standby install": "standby install [--apply]",
	"version":         "version",
	"--app-frame":     "--app-frame WxH [--keys keys] [--no-scan]",
	"report":          "report [--print] [--json] [--yes] [--include-names] [--scan]",
}

// helpTopic is the "help <topic>" page for a command name like "auto on".
func helpTopic(cmd string) string {
	top, _, _ := strings.Cut(cmd, " ")
	if _, ok := cmdHelp[top]; ok {
		return top
	}
	return ""
}

// usageText is the usage line (and help pointer) for cmd, named as this
// binary was called: "bb" through the alias, "busboy" otherwise.
func usageText(cmd string) string {
	if cmd == "" {
		return "usage: " + prog() + " <command> [flags]\nRun '" + prog() + " help' to see every command.\n"
	}
	u, ok := subUsage[cmd]
	if !ok {
		if d, found := cmdHelp[cmd]; found {
			u = d.usage
		} else {
			u = cmd + " [flags]"
		}
	}
	s := "usage: " + prog() + " " + u + "\n"
	if t := helpTopic(cmd); t != "" && t != "help" {
		s += "Run '" + prog() + " help " + t + "' for details.\n"
	}
	return s
}

// usageErr prints a usage mistake for cmd on w and returns 2. cmd "" is
// busboy itself (an unknown command).
func usageErr(w io.Writer, cmd, msg string) int {
	usageFail()
	name := prog()
	if cmd != "" {
		name += " " + cmd
	}
	fmt.Fprintf(w, "%s: %s\n%s", name, msg, usageText(cmd))
	return 2
}

// usageJSONErr is usageErr for a run that asked for JSON: the error goes to
// stdout as the command's JSON error, nothing to stderr. Without JSON (or
// without a schema) it is usageErr.
func usageJSONErr(stdout, stderr io.Writer, cmd, schema string, asJSON bool, jsonMsg, msg string) int {
	if asJSON && schema != "" {
		usageFail()
		return failJSON(stdout, schema, jsonMsg, 2)
	}
	return usageErr(stderr, cmd, msg)
}

// configJSONErr reports a config file mistake (exit 2): with JSON as the
// command's JSON error on stdout, else the full config message on stderr.
func configJSONErr(stdout, stderr io.Writer, schema string, asJSON bool, lang, src string, err error) int {
	if asJSON && schema != "" {
		configFailKind(err)
		return failJSON(stdout, schema, "config error: "+err.Error(), 2)
	}
	printConfigErr(stderr, lang, src, err)
	return 2
}

// flagErrOut is a flag set's output: the flag package writes one line per
// parse error ("flag provided but not defined: -bogus"); it is printed as
// "bb volumes: flag provided but not defined: -bogus".
type flagErrOut struct {
	w   io.Writer
	cmd string
}

func (o *flagErrOut) Write(p []byte) (int, error) {
	if _, err := fmt.Fprintf(o.w, "%s %s: %s", prog(), o.cmd, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// usageOut is where a flag set's usage mistakes are printed.
func usageOut(fs *flag.FlagSet) io.Writer {
	if o, ok := fs.Output().(*flagErrOut); ok {
		return o.w
	}
	return fs.Output()
}

// parseArgs parses fs's flags wherever they are on the line, before or after
// the positional arguments ("rm 3 --yes"), using fs to know which flags take
// a value. "--" ends the flags: every word after it is positional, even one
// that starts with "-". A lone "-" is positional.
//
// A flag that takes a value gets the next word, unless that word is "--" or
// looks like a flag: "map . --out" and "map . --out --no-open" are a missing
// value (exit 2), never a file named "--" or "--no-open". A value that starts
// with "-" is given as --flag=value; negative numbers ("-1", "-0.5") and a
// lone "-" are taken as values as they are.
//
// Every value is checked as it is read (strictValue): an empty value
// ("--project=", --project ""), trailing junk, a negative count or a zero or
// negative duration is a usage mistake naming the flag and the value.
func parseArgs(fs *flag.FlagSet, args []string) error {
	probe := len(args) > 0 && args[len(args)-1] == helpProbeArg
	if probe {
		args = args[:len(args)-1]
	}
	strictValues(fs)
	if !probe {
		// A blank help flag (--help=) is a usage mistake, reported by the
		// command in its own format (JSON with --json), never a help page.
		if w := blankHelpWord(args); w != "" {
			name, v, _ := strings.Cut(strings.TrimLeft(w, "-"), "=")
			return fmt.Errorf("invalid value %q for flag -%s: blank value", v, name)
		}
		if err := fs.Parse(interspersed(fs, args)); err != nil {
			return err
		}
		return blankOperand(fs)
	}
	// A help probe (see helpFlagError): parse quietly and stop the command
	// here, before it does anything, with what the parse found. A command
	// that checks more of its line after parsing (incompatible flags, a
	// malformed id) goes on to those checks and stops at usageChecked.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	err := fs.Parse(interspersed(fs, args))
	if err == nil {
		err = blankOperand(fs)
	}
	p := helpProbe{err: err, name: fs.Name(), args: fs.Args()}
	if err != nil || !checksAfterParse[fs.Name()] {
		panic(p)
	}
	probing = &p
	return nil
}

// probing is set while a help probe runs a command on to its usage checks.
var probing *helpProbe

// checksAfterParse names the commands that call usageChecked once every
// usage check on their line is done and before anything else (no recovery,
// lock, settings, config, scan or write before it). A help probe runs only
// these past their flag parsing, so "undo bogus --help" or "clean --dry-run
// --yes --help" is the usage mistake it is.
var checksAfterParse = map[string]bool{
	"undo": true, "restore": true, "empty": true, "clean": true, "rm": true, "quick": true,
	"review": true, "now": true, "scan": true, "map": true, "tree": true, "storage": true,
	"stats": true, "start": true, "check": true, "done": true, "protect": true, "unprotect": true,
	"history": true, "status": true, "auto on": true, "auto run": true, "auto status": true,
	"volumes": true, "volumes allow": true, "volumes deny": true, "paths": true, "docker": true,
}

// usageChecked marks the end of a command's usage checks. In a help probe
// it stops the command there: the line has no usage mistake, so help is
// printed. Otherwise it does nothing.
func usageChecked() {
	if p := probing; p != nil {
		probing = nil
		panic(*p)
	}
}

// errBlankOperand: an operand that is empty or only spaces is never taken
// to mean the current folder, the newest batch or anything else.
var errBlankOperand = errors.New(`an operand is blank ("" is not a path, id or word)`)

// blankOperand reports a blank operand the way the flag package reports a
// bad flag: one line, then the usage.
func blankOperand(fs *flag.FlagSet) error {
	for _, a := range fs.Args() {
		if strings.TrimSpace(a) == "" {
			fmt.Fprintln(fs.Output(), errBlankOperand.Error())
			fs.Usage()
			return errBlankOperand
		}
	}
	return nil
}

// helpProbeArg, as the last argument, makes parseArgs stop the command right
// after parsing; only helpFlagError adds it.
const helpProbeArg = "\x00busboy-help-probe"

type helpProbe struct {
	err  error
	name string   // the flag set's name ("scan", "auto run")
	args []string // operands left after the flags
}

// maxOperands is how many operands each command takes (a name not listed
// takes any number), so a help request can report a stray word as the usage
// mistake it is. It matches each command's own positional check.
var maxOperands = map[string]int{
	"access": 0, "status": 0, "auto status": 0, "auto on": 0, "auto off": 0, "auto run": 0,
	"check": 0, "done": 0, "hooks install": 0, "standby install": 0, "scan": 0, "mcp": 0,
	"stats": 0, "history": 0, "docker": 0, "paths": 0, "storage": 0, "now": 0, "review": 0,
	"quick": 0, "volumes": 0, "report": 0,
	"restore": 1, "map": 1, "telemetry": 1, "tree": 1, "undo": 1, "volumes allow": 1, "volumes deny": 1,
}

// isHelpWord reports whether a is a help flag in any spelling the flag
// package reads as one: -h, --h, -help, --help, also with "=value".
func isHelpWord(a string) bool {
	if t := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"); t != a {
		name, _, _ := strings.Cut(t, "=")
		return name == "h" || name == "help"
	}
	return false
}

// withoutHelpWords is args without its help flags (up to "--").
func withoutHelpWords(args []string) []string {
	rest := []string{}
	for i, a := range args {
		if a == "--" {
			return append(rest, args[i:]...)
		}
		if !isHelpWord(a) {
			rest = append(rest, a)
		}
	}
	return rest
}

// helpFlagError runs a command (cmd) on a line that asks for help only as far
// as its argument parsing, without the help flags, and returns the usage
// mistake anywhere on the line: a bad or unknown flag, a flag missing
// its value, a blank or stray operand. nil means print the help. Every
// command parses its arguments before doing anything, so the probe never
// acts; its output is discarded.
func helpFlagError(cmd func(args []string, stdout, stderr io.Writer) int, args []string) (err error) {
	rest := withoutHelpWords(args)
	code := 0
	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(helpProbe)
			if !ok {
				panic(r)
			}
			switch max, limited := maxOperands[p.name]; {
			case p.err != nil && !errors.Is(p.err, flag.ErrHelp):
				err = p.err
			case limited && len(p.args) > max:
				err = fmt.Errorf("unexpected argument %q", p.args[max])
			}
			return
		}
		// The command stopped before parsing flags (an unknown subcommand):
		// its exit code says whether the line was a mistake.
		if code == 2 {
			err = errors.New("usage mistake")
		}
	}()
	probe := append(append([]string{}, rest...), helpProbeArg)
	defer func() { probing = nil }()
	code = cmd(probe, io.Discard, io.Discard)
	return nil
}

// strictValue checks a value flag's value as the flag package sets it.
type strictValue struct {
	flag.Value
	name string
}

func (v *strictValue) Get() any {
	if g, ok := v.Value.(flag.Getter); ok {
		return g.Get()
	}
	return v.Value.String()
}

func (v *strictValue) Set(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("blank value")
	}
	if check := valueChecks[v.name]; check != nil {
		if err := check(s); err != nil {
			return err
		}
	}
	if err := v.Value.Set(s); err != nil {
		return err
	}
	switch x := v.Get().(type) {
	case int:
		if x < 0 {
			return errors.New("must not be negative")
		}
	case int64:
		if x < 0 {
			return errors.New("must not be negative")
		}
	case time.Duration:
		if x < 0 || (x == 0 && !zeroDurationOK[v.name]) {
			return errors.New("must be more than 0 (e.g. 30s, 2m)")
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
			return errors.New("must be a number, 0 or more")
		}
	}
	return nil
}

// strictValues wraps every value flag of fs in a strictValue (once).
func strictValues(fs *flag.FlagSet) {
	fs.VisitAll(func(f *flag.Flag) {
		switch f.Value.(type) {
		case *strictValue, *strictBool:
			return
		}
		if isBoolFlag(f) {
			f.Value = &strictBool{Value: f.Value}
			return
		}
		f.Value = &strictValue{Value: f.Value, name: f.Name}
	})
}

// strictBool is a switch (--yes) whose spelled-out value may not be blank:
// --yes= is a blank value, not a parse error about booleans.
type strictBool struct{ flag.Value }

func (b *strictBool) IsBoolFlag() bool { return true }

func (b *strictBool) Set(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("blank value")
	}
	return b.Value.Set(s)
}

func (b *strictBool) Get() any {
	if g, ok := b.Value.(flag.Getter); ok {
		return g.Get()
	}
	return b.Value.String()
}

// blankHelpWord is a help flag given a blank value (--help=, -h=" "): a
// usage mistake like any other blank value, never a help request.
func blankHelpWord(args []string) string {
	for _, a := range args {
		if a == "--" {
			return ""
		}
		if isHelpWord(a) {
			if _, v, ok := strings.Cut(a, "="); ok && strings.TrimSpace(v) == "" {
				return a
			}
		}
	}
	return ""
}

// zeroDurationOK are the duration flags where 0 has a meaning of its own:
// --budget 0 is "no time limit" on every command. Every other duration
// (docker --timeout) must be more than 0.
var zeroDurationOK = map[string]bool{"budget": true}

var (
	sizeForm = regexp.MustCompile(`^[0-9]+[xX][0-9]+$`)
	hhmmForm = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}$`)
)

// checkRootList rejects a root list with an empty entry or a glob that does
// not parse, naming the entry, so no root is ever dropped silently.
func checkRootList(s string) error {
	for i, r := range strings.Split(s, ",") {
		r = strings.TrimSpace(r)
		if r == "" {
			return fmt.Errorf("entry %d of the root list is empty", i+1)
		}
		if _, err := filepath.Match(r, ""); err != nil {
			return fmt.Errorf("root %q is not a valid pattern", r)
		}
	}
	return nil
}

// valueChecks are the value formats of flags that are read as text and
// parsed later, by flag name (the same in every command that has it).
var valueChecks = map[string]func(string) error{
	"roots": checkRootList,
	"depth": func(s string) error { // map: 0 levels would map nothing
		if n, err := strconv.Atoi(s); err == nil && n < 1 {
			return errors.New("must be 1 or more")
		}
		return nil
	},
	"older": func(s string) error {
		_, err := clean.ParseAge(s)
		return err
	},
	"frame": func(s string) error {
		if _, _, ok := parseSize(s); !ok {
			return errors.New("use WxH, e.g. 120x34")
		}
		return nil
	},
	"time": func(s string) error {
		if !hhmmForm.MatchString(s) {
			return errors.New("use HH:MM (24-hour), like 09:30")
		}
		_, _, err := parseHHMM(s)
		return err
	},
	"price-per-gb": func(s string) error {
		if p, err := strconv.ParseFloat(s, 64); err != nil || math.IsNaN(p) || math.IsInf(p, 0) || p < 0 {
			return errors.New("must be a number like 0.02")
		}
		return nil
	},
}

// parseCmd parses args into fs and reports a usage mistake: as the command's
// JSON error on stdout (nothing on stderr) when the line asks for JSON and
// the command has a JSON schema, else on stderr with the usage line. It
// returns false after a mistake: exit 2, before anything runs.
func parseCmd(fs *flag.FlagSet, args []string, stdout io.Writer, schema string) bool {
	return parseCmdJSON(fs, args, schema != "" && wantsJSON(args), func(msg string) { failJSON(stdout, schema, msg, 2) })
}

// parseCmdJSON is parseCmd for commands whose JSON error has more fields:
// with asJSON a mistake is reported only through jsonFail.
func parseCmdJSON(fs *flag.FlagSet, args []string, asJSON bool, jsonFail func(msg string)) bool {
	if !asJSON {
		return parseArgs(fs, args) == nil
	}
	out, usage := fs.Output(), fs.Usage
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	err := parseArgs(fs, args)
	fs.SetOutput(out)
	fs.Usage = usage
	if err != nil {
		usageFail()
		jsonFail(err.Error())
		return false
	}
	return true
}

// interspersed rewrites args for the flag package: every flag first (a value
// that is its own word joined as -name=value, so the flag package never
// takes a word as a value by itself), then "--" and the positionals. A value
// flag with no value is left last and bare, so the flag package reports
// "flag needs an argument" after any earlier mistake, and nothing else.
func interspersed(fs *flag.FlagSet, args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !isFlagWord(a) {
			pos = append(pos, a)
			continue
		}
		name, hasValue := flagName(a)
		f := fs.Lookup(name)
		if hasValue || f == nil || isBoolFlag(f) {
			flags = append(flags, a)
			continue
		}
		if i+1 >= len(args) || !isValueWord(args[i+1]) {
			return append(flags, a) // flag needs an argument
		}
		flags = append(flags, "-"+name+"="+args[i+1])
		i++
	}
	if len(pos) == 0 {
		return flags
	}
	return append(append(flags, "--"), pos...)
}

// isFlagWord: "-x", "--x", "-x=v"; not "-" or "--".
func isFlagWord(a string) bool { return len(a) >= 2 && a[0] == '-' && a != "--" }

// flagName is the name in "-name", "--name" or "--name=value", the way the
// flag package reads it.
func flagName(a string) (name string, hasValue bool) {
	t := strings.TrimPrefix(a, "-")
	t = strings.TrimPrefix(t, "-")
	name, _, hasValue = strings.Cut(t, "=")
	return name, hasValue
}

// isValueWord reports whether w can be the value of the flag before it: any
// word but "--" and words that look like flags. A lone "-" and negative
// numbers ("-1", "-0.5", "-.5", "-1e3") are values; "-1file" is not.
func isValueWord(w string) bool {
	if !isFlagWord(w) {
		return w != "--"
	}
	return negativeNumber.MatchString(w)
}

var negativeNumber = regexp.MustCompile(`^-([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][-+]?[0-9]+)?$`)

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// maxPositionals reports a usage error when fs got more than max positional
// arguments: as JSON on stdout when asJSON (and the command has a schema),
// else on stderr with the usage line.
func maxPositionals(fs *flag.FlagSet, max int, stdout io.Writer, schema string, asJSON bool) bool {
	if fs.NArg() <= max {
		return true
	}
	usageFail()
	if asJSON && schema != "" {
		failJSON(stdout, schema, "unexpected positional argument", 2)
	} else {
		fmt.Fprintf(usageOut(fs), "%s %s: unexpected argument %q\n%s", prog(), fs.Name(), fs.Arg(max), usageText(fs.Name()))
	}
	return false
}

// noPositionals reports a usage error for commands that only accept flags.
func noPositionals(fs *flag.FlagSet, stdout io.Writer, schema string, asJSON bool) bool {
	return maxPositionals(fs, 0, stdout, schema, asJSON)
}
