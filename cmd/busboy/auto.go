package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// bb auto: an opt-in daily check run by launchd. Off by default. A run scans,
// notifies when there is a lot to clear or little free space, writes a summary
// under ~/.busboy/auto, and only with auto_quick: true moves safe-to-clear items
// to holding through the bb quick code (undoable). It never touches review items
// or dependency folders and never empties holding.

const autoLabel = "sh.busboy.auto"

func autoPlistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", autoLabel+".plist")
}

func autoDir() string { return filepath.Join(clean.Dir(), "auto") }

// launchctl and autoNotify are swapped out in tests so nothing touches launchd or
// Notification Center.
var launchctl = func(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// launchctlPrint asks launchd about one job (launchctl print). Its error
// says the job is not loaded (or launchd could not be asked).
var launchctlPrint = func(target string) (string, error) {
	out, err := exec.Command("launchctl", "print", target).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("launchctl print %s: %v %s", target, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// launchdState is what launchd says about the auto job: loaded, and the time
// it will run ("" when it can't be read).
func launchdState() (loaded bool, at string, err error) {
	out, perr := launchctlPrint(guiDomain() + "/" + autoLabel)
	if perr != nil {
		if strings.Contains(out+perr.Error(), "Could not find service") || strings.Contains(out+perr.Error(), "not find") {
			return false, "", nil
		}
		return false, "", perr
	}
	return true, calendarTime(out, `"Hour" => `, `"Minute" => `), nil
}

var (
	plistHourRE = regexp.MustCompile(`<key>Hour</key>\s*<integer>(\d+)</integer>`)
	plistMinRE  = regexp.MustCompile(`<key>Minute</key>\s*<integer>(\d+)</integer>`)
)

// calendarTime finds the run time in launchctl print output (hourKey and
// minKey prefixes) as HH:MM, or "".
func calendarTime(out, hourKey, minKey string) string {
	num := func(key string) (int, bool) {
		i := strings.Index(out, key)
		if i < 0 {
			return 0, false
		}
		rest := out[i+len(key):]
		j := 0
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		n, err := strconv.Atoi(rest[:j])
		return n, err == nil
	}
	h, ok1 := num(hourKey)
	m, ok2 := num(minKey)
	if !ok1 || !ok2 {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", h, m)
}

// plistTime is the run time written in the LaunchAgent plist, or "".
func plistTime(b []byte) string {
	h, m := plistHourRE.FindSubmatch(b), plistMinRE.FindSubmatch(b)
	if h == nil || m == nil {
		return ""
	}
	hh, _ := strconv.Atoi(string(h[1]))
	mm, _ := strconv.Atoi(string(m[1]))
	return fmt.Sprintf("%02d:%02d", hh, mm)
}

var autoNotify = func(title, msg string) error {
	q := func(s string) string { return strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) }
	return exec.Command("osascript", "-e", "display notification \""+q(msg)+"\" with title \""+q(title)+"\"").Run()
}

type autoConf struct {
	Time   string  `json:"time"`
	SafeGB float64 `json:"notify_safe_gb"`
	LowPct float64 `json:"low_free_pct"`
	LowGB  float64 `json:"low_free_gb"`
	Quick  bool    `json:"auto_quick"`
}

func loadAuto() autoConf {
	s := loadSettings()
	c := autoConf{Time: "10:00", SafeGB: 1, LowPct: 10, LowGB: 20, Quick: s.AutoQuick}
	if s.AutoTime != "" {
		c.Time = s.AutoTime
	}
	if s.AutoNotifySafeGB > 0 {
		c.SafeGB = s.AutoNotifySafeGB
	}
	if s.AutoLowFreePct > 0 {
		c.LowPct = s.AutoLowFreePct
	}
	if s.AutoLowFreeGB > 0 {
		c.LowGB = s.AutoLowFreeGB
	}
	return c
}

func parseHHMM(s string) (int, int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, fmt.Errorf("time must be HH:MM (24-hour), like 09:30; got %q", s)
	}
	return hh, mm, nil
}

// autoPlist is the LaunchAgent: run "busboy auto run" once a day at h:m,
// low priority, output to ~/.busboy/auto/auto.log.
func autoPlist(exe string, h, m int) string {
	x := html.EscapeString
	log := filepath.Join(autoDir(), "auto.log")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + autoLabel + `</string>
	<key>ProgramArguments</key>
	<array><string>` + x(exe) + `</string><string>auto</string><string>run</string></array>
	<key>StartCalendarInterval</key>
	<dict><key>Hour</key><integer>` + strconv.Itoa(h) + `</integer><key>Minute</key><integer>` + strconv.Itoa(m) + `</integer></dict>
	<key>EnvironmentVariables</key>
	<dict><key>NO_COLOR</key><string>1</string><key>PATH</key><string>/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin</string></dict>
	<key>ProcessType</key><string>Background</string>
	<key>LowPriorityIO</key><true/>
	<key>Nice</key><integer>10</integer>
	<key>StandardOutPath</key><string>` + x(log) + `</string>
	<key>StandardErrorPath</key><string>` + x(log) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func autoExe() string {
	exe, err := os.Executable()
	if err != nil {
		return "busboy"
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe
}

func guiDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func runAuto(args []string, stdout, stderr io.Writer) int {
	sub := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "status":
		return runAutoStatus(args, stdout, stderr)
	case "on":
		return runAutoOn(args, stdout, stderr)
	case "off":
		return runAutoOff(args, stdout, stderr)
	case "run":
		return runAutoRun(args, stdout, stderr)
	}
	msg := fmt.Sprintf("unknown choice %q: use status, on, off or run", sub)
	// With --json the mistake is one JSON object, like status and run. --json is read as the shared parser reads it: every spelling
	// (--json=true), the last one winning, nothing after "--".
	if wantsJSON(args) {
		usageFail()
		return writeJSONCode(stdout, map[string]any{"schema": "busboy.auto.v1", "ok": false, "error": prog() + " auto: " + msg}, 2)
	}
	return usageErr(stderr, "auto", msg)
}

type autoStatus struct {
	Schema string `json:"schema"`
	OK     bool   `json:"ok"`
	// On is true only when launchd has the job loaded.
	On           bool     `json:"on"`
	Plist        string   `json:"plist"`
	PlistExists  bool     `json:"plist_exists"`
	Loaded       bool     `json:"loaded"`
	LaunchdTime  string   `json:"launchd_time,omitempty"`
	SettingsTime string   `json:"settings_time"`
	Problems     []string `json:"problems"`
	Error        string   `json:"error,omitempty"`
	Config       autoConf `json:"config"`
	Last         *autoRun `json:"last_run,omitempty"`
	Summaries    string   `json:"summaries"`
}

func readAutoStatus() autoStatus {
	c := loadAuto()
	st := autoStatus{Schema: "busboy.auto.status.v1", OK: true, Plist: autoPlistPath(), Config: c, Summaries: autoDir(), Problems: []string{}}
	if h, m, err := parseHHMM(c.Time); err == nil {
		st.SettingsTime = fmt.Sprintf("%02d:%02d", h, m)
	} else {
		st.SettingsTime = c.Time
	}
	// Whether the file exists is its own fact: a plist that exists
	// but can't be read is reported, never taken as absent or as read.
	_, lerr := os.Lstat(st.Plist)
	st.PlistExists = lerr == nil
	if lerr != nil && !errors.Is(lerr, os.ErrNotExist) {
		st.Problems = append(st.Problems, "can't check the plist: "+lerr.Error())
	} else if st.PlistExists {
		if _, rerr := os.ReadFile(st.Plist); rerr != nil {
			st.Problems = append(st.Problems, "the plist exists but can't be read: "+rerr.Error())
		}
	}
	loaded, at, err := launchdState()
	st.Loaded, st.On = loaded, loaded
	if loaded {
		// Only launchd's own answer is the time it runs the job; the
		// file's time is not a substitute for it.
		st.LaunchdTime = at
	}
	switch {
	case err != nil:
		st.Problems = append(st.Problems, "launchd could not be asked: "+err.Error())
	case st.PlistExists && !loaded:
		st.Problems = append(st.Problems, "the plist exists but launchd has not loaded it (run "+prog()+" auto on again, or "+prog()+" auto off)")
	case !st.PlistExists && loaded:
		st.Problems = append(st.Problems, "launchd has the job loaded but its plist is gone ("+prog()+" auto off unloads it)")
	case loaded && st.LaunchdTime == "":
		st.Problems = append(st.Problems, "launchd has the job loaded but didn't say when it runs, so it can't be checked against settings ("+st.SettingsTime+")")
	case loaded && st.LaunchdTime != st.SettingsTime:
		st.Problems = append(st.Problems, "launchd runs it at "+st.LaunchdTime+" but settings say "+st.SettingsTime+" (run "+prog()+" auto on to apply)")
	}
	if len(st.Problems) > 0 {
		st.OK = false
		st.Error = strings.Join(st.Problems, "; ")
	}
	if b, err := os.ReadFile(filepath.Join(autoDir(), "last.json")); err == nil {
		var r autoRun
		if json.Unmarshal(b, &r) == nil {
			st.Last = &r
		}
	}
	return st
}

func autoStatusLines(st autoStatus) []string {
	c := st.Config
	var l []string
	if st.On {
		l = append(l, "busboy auto is on: a check every day at "+st.LaunchdTime+".")
	} else {
		l = append(l, "busboy auto is off. Turn it on with: "+prog()+" auto on --time "+c.Time)
	}
	// The three facts, each on its own.
	yes := map[bool]string{true: "present", false: "absent"}
	ld := map[bool]string{true: "loaded", false: "not loaded"}
	launchdAt := st.LaunchdTime
	if launchdAt == "" {
		launchdAt = "-"
	}
	l = append(l, "  plist: "+yes[st.PlistExists]+" ("+shortHome(st.Plist)+") · launchd: "+ld[st.Loaded]+" · time: launchd "+launchdAt+", settings "+st.SettingsTime)
	for _, p := range st.Problems {
		l = append(l, "  Problem: "+p+".")
	}
	l = append(l, fmt.Sprintf("  Notifies when safe to clear is over %s, or free space is under %g%% or %s.", gbText(c.SafeGB), c.LowPct, gbText(c.LowGB)))
	if c.Quick {
		l = append(l, "  auto_quick is on: safe-to-clear items move to holding (undo with "+prog()+" undo). Review items, temp items, app data, dependency folders and holding are never touched, and nothing is deleted.")
	} else {
		l = append(l, "  auto_quick is off: runs only check and notify. Nothing is moved.")
	}
	if r := st.Last; r != nil {
		line := fmt.Sprintf("  Last run %s: %s safe to clear, %s free", r.At.Local().Format("Jan 2 15:04"), core.HumanBytes(r.SafeBytes), core.HumanBytes(r.FreeBytes))
		if r.Quick != nil && r.Quick.Moved > 0 {
			line += fmt.Sprintf(", moved %d to holding", r.Quick.Moved)
		}
		if r.Error != "" {
			line += " (" + r.Error + ")"
		}
		l = append(l, line+".")
	}
	l = append(l, "  Summaries: "+shortHome(st.Summaries)+" · settings: ~/.busboy/settings.json (auto_time, auto_notify_safe_gb, auto_low_free_pct, auto_low_free_gb, auto_quick)")
	return l
}

func gbText(gb float64) string { return core.HumanBytes(int64(gb * 1e9)) }

func runAutoStatus(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("auto status", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.auto.status.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.auto.status.v1", *asJSON) {
		return 2
	}
	usageChecked()
	if code, stop := settingsGate(stdout, stderr, "auto status", "busboy.auto.status.v1", *asJSON); stop {
		return code
	}
	st := readAutoStatus()
	code := 0
	if !st.OK {
		code = 1 // the plist, launchd and settings disagree
		setFailKind(kindOther)
	}
	if *asJSON {
		return writeJSONCode(stdout, st, code)
	}
	for _, l := range autoStatusLines(st) {
		fmt.Fprintln(stdout, l)
	}
	return code
}

func runAutoOn(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("auto on", stderr)
	at := fs.String("time", "", "daily time, HH:MM (24-hour); saved as auto_time")
	dry := fs.Bool("dry-run", false, "print the LaunchAgent plist and what would run; change nothing")
	if !parseCmd(fs, args, stdout, "") {
		return 2
	}
	if !noPositionals(fs, stdout, "", false) {
		return 2
	}
	// A --time given on the line is checked before anything else.
	if *at != "" {
		if _, _, err := parseHHMM(*at); err != nil {
			return usageErr(stderr, "auto on", "--time: "+err.Error())
		}
	}
	usageChecked()
	if code, stop := settingsGate(stdout, stderr, "auto on", "", false); stop {
		return code
	}
	t := loadAuto().Time
	if *at != "" {
		t = *at
	}
	h, m, err := parseHHMM(t)
	if err != nil {
		if *at == "" { // a bad auto_time in settings.json: a settings error, not a usage mistake
			fmt.Fprintln(stderr, prog()+" auto on: auto_time in ~/.busboy/settings.json: "+err.Error())
			return 2
		}
		return usageErr(stderr, "auto on", "--time: "+err.Error())
	}
	plist := autoPlist(autoExe(), h, m)
	path := autoPlistPath()
	if *dry {
		fmt.Fprint(stdout, plist)
		fmt.Fprintln(stdout, "")
		fmt.Fprintln(stdout, "Dry run: nothing written. "+prog()+" auto on would write "+path)
		fmt.Fprintln(stdout, "and run: launchctl bootstrap "+guiDomain()+" "+path)
		return 0
	}
	// Settings, plist and launchd change together under the state lock; if
	// launchd won't load the job, the plist and settings go back to what
	// they were.
	var fail error
	err = clean.WithStateLock(func() error {
		oldPlist, plistErr := os.ReadFile(path)
		hadPlist := plistErr == nil
		if plistErr != nil && !errors.Is(plistErr, os.ErrNotExist) {
			// A plist that can't be read can't be put back: change nothing.
			fail = fmt.Errorf("can't read the current plist %s, so nothing was changed: %w", path, plistErr)
			return nil
		}
		wasLoaded, _, lerr := launchdState()
		if lerr != nil {
			fail = fmt.Errorf("launchd could not be asked about the current job, so nothing was changed: %w", lerr)
			return nil
		}
		oldTime, hadTime := any(nil), false
		if *at != "" {
			if err := clean.UpdateSettingsLocked(func(s map[string]any) {
				oldTime, hadTime = s["auto_time"]
				s["auto_time"] = fmt.Sprintf("%02d:%02d", h, m)
			}); err != nil {
				fail = fmt.Errorf("can't save auto_time: %w", err)
				return nil
			}
		}
		// rollback puts settings, the plist and a job that was loaded back
		// as they were, and says what it could not put back.
		rollback := func(cause error) error {
			var bad []string
			if *at != "" {
				if err := clean.UpdateSettingsLocked(func(s map[string]any) {
					if hadTime {
						s["auto_time"] = oldTime
					} else {
						delete(s, "auto_time")
					}
				}); err != nil {
					bad = append(bad, "auto_time in settings.json ("+err.Error()+")")
				}
			}
			if hadPlist {
				if err := core.WriteFileAtomic(path, oldPlist, 0o644); err != nil {
					bad = append(bad, "the plist ("+err.Error()+")")
				}
			} else if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				bad = append(bad, "removing the new plist ("+err.Error()+")")
			}
			if wasLoaded && hadPlist {
				if now, _, _ := launchdState(); !now {
					if err := launchctl("bootstrap", guiDomain(), path); err != nil {
						bad = append(bad, "reloading the old job ("+err.Error()+")")
					}
				}
			}
			if len(bad) > 0 {
				return fmt.Errorf("%v, and putting things back failed for: %s", cause, strings.Join(bad, "; "))
			}
			return fmt.Errorf("%v, so the plist and settings were put back", cause)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fail = rollback(err)
			return nil
		}
		_ = os.MkdirAll(autoDir(), 0o700)
		if err := core.WriteFileAtomic(path, []byte(plist), 0o644); err != nil {
			fail = rollback(err)
			return nil
		}
		_ = launchctl("bootout", guiDomain()+"/"+autoLabel) // not loaded yet is fine
		if err := launchctl("bootstrap", guiDomain(), path); err != nil {
			fail = rollback(fmt.Errorf("launchd didn't load the job: %w", err))
		}
		return nil
	})
	if err == nil {
		err = fail
	}
	if err != nil {
		failErr(err)
		fmt.Fprintln(stderr, prog()+" auto on: "+err.Error())
		return 1
	}
	fmt.Fprintf(stdout, "busboy auto is on: a check every day at %02d:%02d.\n", h, m)
	fmt.Fprintln(stdout, "  It notifies you and writes a summary to "+shortHome(autoDir())+". It moves nothing unless you set \"auto_quick\": true, and it never deletes.")
	fmt.Fprintln(stdout, "  Try a run now: "+prog()+" auto run · turn off: "+prog()+" auto off")
	return 0
}

func runAutoOff(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("auto off", stderr)
	dry := fs.Bool("dry-run", false, "print what would change; change nothing")
	if !parseCmd(fs, args, stdout, "") {
		return 2
	}
	if !noPositionals(fs, stdout, "", false) {
		return 2
	}
	path := autoPlistPath()
	if *dry {
		_, perr := os.Lstat(path)
		loaded, _, lerr := launchdState()
		if lerr != nil {
			failErr(lerr)
			fmt.Fprintln(stderr, prog()+" auto off: "+lerr.Error())
			return 1
		}
		if perr != nil && !loaded {
			fmt.Fprintln(stdout, "busboy auto is already off.")
			return 0
		}
		fmt.Fprintln(stdout, "Dry run: would run launchctl bootout "+guiDomain()+"/"+autoLabel+" and remove "+path)
		return 0
	}
	// Under the state lock, so on and off never interleave; launchd is
	// asked, not only the file, and "off" is said only once launchd has
	// confirmed the job is not loaded.
	already := false
	var fail error
	err := clean.WithStateLock(func() error {
		_, perr := os.Lstat(path)
		if perr != nil && !errors.Is(perr, os.ErrNotExist) {
			fail = fmt.Errorf("can't check the plist %s: %w", path, perr)
			return nil
		}
		loaded, _, lerr := launchdState()
		if lerr != nil {
			fail = lerr
			return nil
		}
		if perr != nil && !loaded {
			already = true
			return nil
		}
		if loaded {
			berr := launchctl("bootout", guiDomain()+"/"+autoLabel)
			still, _, serr := launchdState()
			switch {
			case serr != nil:
				fail = fmt.Errorf("launchd could not be asked whether the job is still loaded, so the plist stays: %v", serr)
				return nil
			case still:
				msg := "launchd still has the job loaded, so the plist stays"
				if berr != nil {
					msg += ": " + berr.Error()
				}
				fail = errors.New(msg)
				return nil
			}
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			fail = fmt.Errorf("launchd no longer has the job loaded, but the plist couldn't be removed: %w", err)
		}
		return nil
	})
	if err == nil {
		err = fail
	}
	if err != nil {
		failErr(err)
		setFailKind(kindOther)
		fmt.Fprintln(stderr, prog()+" auto off: "+err.Error())
		return 1
	}
	if already {
		fmt.Fprintln(stdout, "busboy auto is already off.")
		return 0
	}
	fmt.Fprintln(stdout, "busboy auto is off. Summaries stay in "+shortHome(autoDir())+".")
	return 0
}

type autoQuickResult struct {
	Moved   int    `json:"moved"`
	Bytes   int64  `json:"bytes"`
	Batch   string `json:"batch,omitempty"`
	Skipped int    `json:"skipped"`
	Error   string `json:"error,omitempty"`
	// The items themselves, so a run that failed partway still names what
	// moved and why anything was skipped.
	MovedItems   []string           `json:"moved_items"`
	SkippedItems []autoSkippedEntry `json:"skipped_items"`
}

type autoSkippedEntry struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

type autoRun struct {
	Schema       string           `json:"schema"`
	At           time.Time        `json:"at"`
	DurationMs   int64            `json:"duration_ms"`
	DryRun       bool             `json:"dry_run,omitempty"`
	SafeBytes    int64            `json:"safe_to_clear_bytes"`
	SafeItems    int              `json:"safe_to_clear_items"`
	ReviewBytes  int64            `json:"review_bytes"`
	FreeBytes    int64            `json:"free_bytes"`
	TotalBytes   int64            `json:"total_bytes"`
	FreePct      float64          `json:"free_pct"`
	Reasons      []string         `json:"reasons"`
	Notified     bool             `json:"notified"`
	Notification string           `json:"notification,omitempty"`
	Quick        *autoQuickResult `json:"quick,omitempty"`
	OK           bool             `json:"ok"`
	Partial      bool             `json:"partial"`
	Incomplete   bool             `json:"incomplete"`
	Error        string           `json:"error,omitempty"`
}

// autoSafe picks what auto_quick may move: top-level removable items that
// aren't protected (sessions, pins, recent work) and aren't dependency folders.
func autoSafe(items []core.Item, prot map[string]bool) []core.Item {
	var out []core.Item
	for _, it := range items {
		if it.NestedIn != "" || it.Kind == "stale_registration" || it.Verdict != core.Removable || prot[it.Path] || deps.Is(it.Path) || onExternal(it.Path) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func runAutoRun(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("auto run", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	dry := fs.Bool("dry-run", false, "check only: no notification, no summary file, nothing moved")
	if !parseCmd(fs, args, stdout, "busboy.auto.run.v1") {
		return 2
	}
	// "auto run dry-run" is a mistake, never a real run.
	if !noPositionals(fs, stdout, "busboy.auto.run.v1", *asJSON) {
		return 2
	}
	usageChecked()
	// A settings file that can't be read never runs with defaults: auto_quick
	// may be off in it.
	if code, stop := settingsGate(stdout, stderr, "auto run", "busboy.auto.run.v1", *asJSON); stop {
		return code
	}
	start := time.Now()
	c := loadAuto()
	r := autoRun{Schema: "busboy.auto.run.v1", At: start, DryRun: *dry, Reasons: []string{}}
	lang := i18n.Detect("")
	// With auto_quick the holding lock comes before the plan.
	if c.Quick && !*dry {
		unlock, err := clean.Lock()
		if err != nil {
			failErr(err)
			r.Error = err.Error()
			if *asJSON {
				return writeJSONCode(stdout, r, 1)
			}
			fmt.Fprintln(stderr, prog()+" auto run: "+err.Error())
			return 1
		}
		defer unlock()
	}
	cfg, err := config.Load("")
	var items []core.Item
	if err == nil {
		var rep *scan.Report
		rep, err = scanReport(cfg, nil, lang, 90*time.Second, true, io.Discard)
		if rep != nil {
			items = rep.Items
			if rep.Incomplete {
				// A partial scan moves nothing.
				r.Partial, r.Incomplete = true, true
				setFailKind(kindIncomplete)
				r.Error = partialScanMsg + " Nothing moved."
			}
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	prot := map[string]bool{}
	for p := range newChecker().Apply(items) {
		prot[p] = true
	}
	safe := autoSafe(items, prot)
	for _, it := range items {
		if it.NestedIn != "" || it.Kind == "stale_registration" || prot[it.Path] {
			continue
		}
		switch it.Verdict {
		case core.Removable:
			r.SafeBytes += it.SizeBytes
			r.SafeItems++
		case core.Review:
			r.ReviewBytes += it.SizeBytes
		}
	}
	if c.Quick && !*dry && len(safe) > 0 && !r.Partial && r.Error == "" {
		if perr := protectionErr(); perr != nil {
			// Protections that can't be read stop the unattended move.
			setFailKind(kindOther)
			r.Error = "can't read your protections, so nothing moved: " + perr.Error()
		}
	}
	if c.Quick && !*dry && len(safe) > 0 && !r.Partial && r.Error == "" {
		q := &autoQuickResult{MovedItems: []string{}, SkippedItems: []autoSkippedEntry{}}
		plan, _ := clean.MakePlan(safe, clean.PlanOptions{})
		res, err := movePickedRemovable(plan, cfg, lang, io.Discard, true) // the lock is held since the plan
		q.Moved, q.Bytes, q.Skipped = len(res.Moved), res.Bytes, len(res.Skipped)
		for _, e := range res.Moved {
			q.MovedItems = append(q.MovedItems, e.Orig)
		}
		for _, sk := range res.Skipped {
			q.SkippedItems = append(q.SkippedItems, autoSkippedEntry{sk.Item.Path, sk.Why})
		}
		if res.Batch != nil {
			q.Batch = res.Batch.ID
		}
		if err != nil {
			q.Error = err.Error()
		}
		r.Quick = q
		r.SafeBytes -= q.Bytes
		if r.SafeBytes < 0 {
			r.SafeBytes = 0
		}
	}
	fr := freeSpace()
	r.FreeBytes, r.TotalBytes = fr.Available, fr.Total
	if fr.Total > 0 {
		r.FreePct = float64(fr.Available) / float64(fr.Total) * 100
	}
	if r.Quick != nil && r.Quick.Moved > 0 {
		r.Reasons = append(r.Reasons, fmt.Sprintf("moved %d safe %s (%s) to holding (space freed after %s empty); %s undo puts them back", r.Quick.Moved, plural(r.Quick.Moved, "item"), core.HumanBytes(r.Quick.Bytes), prog(), prog()))
	}
	if r.SafeBytes >= int64(c.SafeGB*1e9) && r.SafeBytes > 0 {
		r.Reasons = append(r.Reasons, core.HumanBytes(r.SafeBytes)+" is safe to clear ("+prog()+" quick)")
	}
	if r.TotalBytes > 0 && (r.FreePct < c.LowPct || r.FreeBytes < int64(c.LowGB*1e9)) {
		r.Reasons = append(r.Reasons, fmt.Sprintf("only %s free (%.0f%%)", core.HumanBytes(r.FreeBytes), r.FreePct))
	}
	if len(r.Reasons) > 0 {
		r.Notification = strings.ToUpper(r.Reasons[0][:1]) + r.Reasons[0][1:]
		if len(r.Reasons) > 1 {
			r.Notification += "; " + strings.Join(r.Reasons[1:], "; ")
		}
		r.Notification += "."
		if !*dry {
			if err := autoNotify("busboy", r.Notification); err == nil {
				r.Notified = true
			}
		}
	}
	r.DurationMs = time.Since(start).Milliseconds()
	if !*dry {
		if err := writeAutoSummary(r); err != nil && r.Error == "" {
			r.Error = "summary not saved: " + err.Error()
		}
	}
	code := 0
	if r.Error != "" || (r.Quick != nil && (r.Quick.Error != "" || r.Quick.Skipped > 0)) {
		code = 1
	}
	r.OK = code == 0
	if !r.OK && r.Error == "" && r.Quick != nil {
		if r.Quick.Error != "" {
			r.Error = r.Quick.Error
		} else {
			r.Error = fmt.Sprintf("%d %s skipped", r.Quick.Skipped, plural(r.Quick.Skipped, "item"))
		}
	}
	if *asJSON {
		writeJSON(stdout, r)
	} else {
		fmt.Fprintf(stdout, "busboy auto run · %s safe to clear · %s free (%.0f%%)\n", core.HumanBytes(r.SafeBytes), core.HumanBytes(r.FreeBytes), r.FreePct)
		if q := r.Quick; q != nil {
			// Never "nothing moved" when something moved.
			if q.Moved > 0 {
				fmt.Fprintf(stdout, "  auto_quick: moved %d to holding (%s; space freed after %s empty), batch %s. Undo: %s undo\n", q.Moved, core.HumanBytes(q.Bytes), prog(), q.Batch, prog())
				for _, p := range q.MovedItems {
					fmt.Fprintln(stdout, "    moved "+shortHome(p))
				}
			} else {
				fmt.Fprintln(stdout, "  auto_quick: nothing moved.")
			}
			for _, sk := range q.SkippedItems {
				fmt.Fprintln(stdout, "    skipped "+shortHome(sk.Path)+": "+sk.Why)
			}
			if q.Error != "" {
				fmt.Fprintln(stdout, "  auto_quick: "+q.Error)
			}
		}
		switch {
		case r.Notification != "" && *dry:
			fmt.Fprintln(stdout, "  Would notify: "+r.Notification)
		case r.Notified:
			fmt.Fprintln(stdout, "  Notified: "+r.Notification)
		case r.Notification != "":
			fmt.Fprintln(stdout, "  Couldn't show a notification: "+r.Notification)
		default:
			fmt.Fprintln(stdout, "  Nothing to report.")
		}
		if r.Error != "" {
			fmt.Fprintln(stdout, "  "+r.Error)
		}
		if *dry {
			fmt.Fprintln(stdout, "  Dry run: no notification, no summary, nothing moved.")
		}
	}
	return code
}

func writeAutoSummary(r autoRun) error {
	dir := autoDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	if err := core.WriteFileAtomic(filepath.Join(dir, "last.json"), append(b, '\n'), 0o600); err != nil {
		return err
	}
	line, _ := json.Marshal(r)
	f, err := os.OpenFile(filepath.Join(dir, "runs.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
