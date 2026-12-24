package main

// Support plumbing added in 0.8.0: the wrapper every command runs through.
// It adds three things around dispatch, none of which can change what a
// command does or its exit code:
//
//   - the daily update check (update.go), on interactive runs only;
//   - the one-time "share anonymous error reports?" question (telemetry.go);
//   - a local record of the last error (~/.busboy/last-error.json, see
//     lasterror.go): structured fields only, which bb report includes.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// recordErrors turns the last-error record on. Tests turn it off in TestMain
// (many tests run without a fixture HOME) and back on with a fixture.
var recordErrors = true

// noHooks are commands the wrapper leaves completely alone.
var noHooks = map[string]bool{"help": true, "version": true, "": true}

// noAsk are commands that never ask the error-report question: help and
// version stay instant, report and telemetry are about it already, and hooks
// and standby run from other tools.
var noAsk = map[string]bool{"report": true, "telemetry": true, "help": true, "version": true, "unknown": true, "hooks": true, "standby": true, "mcp": true}

func run(args []string, stdout, stderr io.Writer) (code int) {
	name := commandName(args)
	if len(args) > 0 && args[0] == "--app-frame" {
		name = ""
	}
	// A panic anywhere (the app, report, telemetry, any command) is recorded
	// on this Mac and then raised again, marked recorded so an outer boundary
	// doesn't record it twice; the outermost one (main, or the goroutine's
	// recordGoroutinePanic) raises the original value, so the crash and its
	// exit code stay exactly what they were.
	defer func() {
		if p := recover(); p != nil {
			panic(recordPanic(name, args, p))
		}
	}()
	if len(args) > 0 && args[0] == "--app-frame" {
		return dispatch(args, stdout, stderr)
	}
	jsonOut := supportJSON(args)
	interactive := !inApp && !jsonOut && name != "mcp" && supportTTY() && isTTY(stdout) && isTTY(stderr)

	var upd *updateRun
	if interactive && name != "unknown" && name != "report" {
		upd = startUpdateCheck(time.Now())
	}
	lastRecoverErr, recoveryRan, lastRecovered = nil, false, nil // set by recoverHolding during this command only
	if !noHooks[name] {
		takeFailKind() // a kind left over from an earlier command the app ran
		code = dispatch(args, stdout, stderr)
		if code == 0 && lastRecoverErr != nil {
			// A repair step that failed fails the command.
			code = 1
		}
		if code != 0 {
			// The kind was set where the error happened (failkind.go); the
			// command's output is never read.
			recordFailure(name, args, code, exitKind(code))
		}
	} else {
		code = dispatch(args, stdout, stderr)
	}
	// A cleanup log that could not be written is reported, never skipped
	// silently.
	if err := clean.TakeLogError(); err != nil {
		fmt.Fprintln(stderr, prog()+": warning: could not write the cleanup log "+shortHome(clean.LogPath())+": "+err.Error()+"; history and stats will miss part of this run")
	}
	// No command asks about error reports on its own: they stay off
	// until bb telemetry on.
	if upd != nil {
		upd.notify(stderr, time.Now())
	}
	return code
}

// cmdArgs are args as dispatch sees them: --no-ui dropped, then normalized
// ("history --json" as one argument, flags before the command).
func cmdArgs(args []string) []string {
	if len(args) > 0 && args[0] == "--no-ui" {
		args = args[1:]
	}
	return normalizeArgs(args)
}

// supportTTY is stricter than stdinTTY: stdin must be a real terminal, not
// just any character device (/dev/null is one). Only the 0.8.0 support
// prompts use it (the error-report question, the update notice, bb report's
// browser question); the cleanup prompts keep stdinTTY. Tests swap it.
var supportTTY = func() bool { return fileIsTerminal(os.Stdin) }

func fileIsTerminal(f *os.File) bool { return f != nil && term.IsTerminal(int(f.Fd())) }

// commandName is the command run would dispatch to: "" for bare busboy (the
// app), "unknown" for anything busboy doesn't know. Never an argument.
func commandName(args []string) string {
	args = cmdArgs(args)
	if len(args) == 0 {
		return ""
	}
	switch a := args[0]; a {
	case "-h", "--help", "-help":
		return "help"
	case "--version", "-v", "-version":
		return "version"
	default:
		if isCommand(a) || a == "report" || a == "telemetry" {
			return a
		}
	}
	return "unknown"
}

// ---------- 0.8.0 settings: update_check, error_reports, install_id ----------

// supportSettings reads the 0.8.0 keys from ~/.busboy/settings.json on their
// own, leniently: true/false, "on"/"off", 1/0. Anything else counts as unset.
type supportPrefs struct {
	UpdateCheck  *bool
	ErrorReports *bool
	InstallID    string
}

func supportSettings() supportPrefs {
	var p supportPrefs
	b, err := os.ReadFile(filepath.Join(clean.Dir(), "settings.json"))
	if err != nil {
		return p
	}
	var m map[string]any
	if json.Unmarshal(bytes.TrimSpace(b), &m) != nil {
		return p
	}
	p.UpdateCheck = looseBool(m["update_check"])
	p.ErrorReports = looseBool(m["error_reports"])
	if s, ok := m["install_id"].(string); ok && validInstallID(s) {
		p.InstallID = s
	}
	return p
}

func looseBool(v any) *bool {
	t, f := true, false
	switch x := v.(type) {
	case bool:
		return &x
	case json.Number:
		n, _ := x.Float64()
		return looseBool(n)
	case float64:
		if x == 0 {
			return &f
		}
		return &t
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "on", "yes", "1":
			return &t
		case "false", "off", "no", "0":
			return &f
		}
	}
	return nil
}

func validInstallID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := strconv.ParseUint(s[:16], 16, 64)
	_, err2 := strconv.ParseUint(s[16:], 16, 64)
	return err == nil && err2 == nil
}

// envOn reports an env var set to something other than empty, 0 or false.
func envOn(name string) bool {
	v := strings.TrimSpace(os.Getenv(name))
	return v != "" && v != "0" && !strings.EqualFold(v, "false") && !strings.EqualFold(v, "no")
}

// inCI reports a CI environment (CI=true and the common CI-specific variables).
func inCI() bool {
	for _, v := range []string{"CI", "CONTINUOUS_INTEGRATION", "GITHUB_ACTIONS", "GITLAB_CI", "BUILDKITE", "CIRCLECI", "TF_BUILD", "JENKINS_URL", "TEAMCITY_VERSION"} {
		if envOn(v) {
			return true
		}
	}
	return false
}

// cleanupCommands never get the error-report question before them: nothing
// optional comes between the user and a cleanup plan or confirmation.
var cleanupCommands = map[string]bool{"quick": true, "clean": true, "rm": true, "undo": true, "restore": true, "empty": true, "done": true}

// supportJSON reports whether this run prints JSON, as the command's own
// flag parser sees it: normalized, flags anywhere before a "--" that ends
// them, the last --json setting wins ("report -- --json" is text).
func supportJSON(args []string) bool {
	a := cmdArgs(args)
	if len(a) == 0 {
		return false
	}
	return wantsJSON(a[1:])
}

func init() {
	core.RecordPanic = recordGoroutinePanic
	storage.RecordPanic = recordGoroutinePanic
}

// recordAppError records an error the terminal UI returned (busboy exits 1).
func recordAppError(err error) {
	defer func() { _ = recover() }()
	kind := errKind(err)
	if errors.Is(err, tea.ErrProgramPanic) {
		kind = kindPanic // Bubble Tea recovered a panic in the UI
	}
	recordFailure("app", nil, 1, kind)
}

// claimAsk lets only one of several concurrent first runs ask the
// error-report question: it creates ~/.busboy/error-reports-asked with
// O_EXCL. A claim left by a run that died before saving an answer expires
// after askClaimFor. If the claim can't be written at all, nobody asks.
const askClaimFor = 10 * time.Minute

// askLock is held (flock) while this run shows the question. The kernel drops
// it if the run dies, so there is no stale claim to clean up.
var askLock *os.File

func claimAsk() bool {
	if os.MkdirAll(clean.Dir(), 0o700) != nil {
		return false
	}
	p := filepath.Join(clean.Dir(), "error-reports-asked")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return false // another first run is asking right now
	}
	if fi, err := f.Stat(); err != nil || fi.Size() > 0 {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		return false // asked before (or by a run that died while asking)
	}
	askLock = f
	return true
}

// releaseAskUnasked drops the lock without marking the question as asked.
func releaseAskUnasked() {
	if askLock == nil {
		return
	}
	syscall.Flock(int(askLock.Fd()), syscall.LOCK_UN)
	askLock.Close()
	askLock = nil
}

// releaseAsk marks the question as asked and drops the lock.
func releaseAsk() {
	if askLock == nil {
		return
	}
	_, _ = askLock.WriteAt([]byte("asked\n"), 0)
	syscall.Flock(int(askLock.Fd()), syscall.LOCK_UN)
	askLock.Close()
	askLock = nil
}
