package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/guard"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/session"
	"github.com/burgoa-labs/busboy/internal/space"
)

// settings are optional knobs in ~/.busboy/settings.json.
type settings struct {
	ProtectDays int     `json:"protect_days,omitempty"`
	LowSpaceGB  float64 `json:"low_space_gb,omitempty"`
	// HoldingDays: batches older than this count as expired (default 14; -1 = never).
	HoldingDays int `json:"holding_days,omitempty"`
	// AutoEmptyExpired: opt in to emptying expired batches at the start of quick and done. Off by default.
	AutoEmptyExpired bool `json:"auto_empty_expired,omitempty"`
	// bb auto (0.7.3, off until bb auto on): daily time and when to notify.
	AutoTime         string  `json:"auto_time,omitempty"`
	AutoNotifySafeGB float64 `json:"auto_notify_safe_gb,omitempty"`
	AutoLowFreePct   float64 `json:"auto_low_free_pct,omitempty"`
	AutoLowFreeGB    float64 `json:"auto_low_free_gb,omitempty"`
	// AutoQuick lets a run move safe-to-clear items to holding (the bb quick code, undoable).
	AutoQuick bool `json:"auto_quick,omitempty"`
	// Volumes are other volumes the user allowed busboy to walk, report only.
	Volumes []string `json:"volumes,omitempty"`
	// update_check, error_reports and install_id (0.8.0) are read separately by
	// supportSettings, so a bad value there can never drop the keys above.
}

// procLister is the process table scans use; tests pin it so verdicts don't
// depend on what happens to be running on the machine.
var procLister = func(r core.Runner) core.ProcLister { return core.SystemProcs{R: r} }

func loadSettings() settings {
	s, _, _ := readSettingsFile()
	return s
}

// settingsFields decode one key each, so one mistyped value can't reset the
// others.
var settingsFields = map[string]func(s *settings, raw json.RawMessage) error{
	"protect_days":        func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.ProtectDays) },
	"low_space_gb":        func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.LowSpaceGB) },
	"holding_days":        func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.HoldingDays) },
	"auto_empty_expired":  func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoEmptyExpired) },
	"auto_time":           func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoTime) },
	"auto_notify_safe_gb": func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoNotifySafeGB) },
	"auto_low_free_pct":   func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoLowFreePct) },
	"auto_low_free_gb":    func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoLowFreeGB) },
	"auto_quick":          func(s *settings, r json.RawMessage) error { return json.Unmarshal(r, &s.AutoQuick) },
	"volumes": func(s *settings, r json.RawMessage) error {
		var vs []any // a stray non-string entry doesn't drop the others
		if err := json.Unmarshal(r, &vs); err != nil {
			return err
		}
		var bad bool
		for _, v := range vs {
			if p, ok := v.(string); ok {
				s.Volumes = append(s.Volumes, p)
			} else {
				bad = true
			}
		}
		if bad {
			return errSomeValuesBad // the strings are kept; the key is named
		}
		return nil
	},
}

// errSomeValuesBad: a list key with some entries of the wrong type. Its
// good entries are used and the key is reported.
var errSomeValuesBad = errors.New("some values have the wrong type")

var errSettingsNotObject = errors.New("~/.busboy/settings.json must contain one JSON object; fix it first (busboy did not change it)")

// readSettingsFile reads ~/.busboy/settings.json. An absent file gives the
// defaults. A file that can't be read or isn't one JSON object (null
// included) is an error. A key with a value of the wrong type keeps its
// default and is named in bad; every other key keeps its value.
func readSettingsFile() (s settings, bad []string, err error) {
	s = settings{ProtectDays: guard.DefaultDays, LowSpaceGB: 15, HoldingDays: clean.DefaultHoldingDays}
	path := filepath.Join(clean.Dir(), "settings.json")
	b, rerr := os.ReadFile(path)
	if rerr != nil {
		if _, lerr := os.Lstat(path); errors.Is(rerr, fs.ErrNotExist) && errors.Is(lerr, fs.ErrNotExist) {
			return s, nil, nil
		}
		return s, nil, fmt.Errorf("can't read ~/.busboy/settings.json: %v", rerr)
	}
	var m map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if dec.Decode(&m) != nil || m == nil || dec.Decode(new(any)) != io.EOF {
		return s, nil, errSettingsNotObject
	}
	var u settings
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		set, ok := settingsFields[k]
		if !ok || string(m[k]) == "null" {
			continue // other keys belong to other readers; null is unset
		}
		if err := set(&u, m[k]); err != nil {
			bad = append(bad, k)
			if !errors.Is(err, errSomeValuesBad) {
				continue
			}
		}
		switch k {
		case "protect_days":
			if u.ProtectDays != 0 {
				s.ProtectDays = u.ProtectDays
			}
		case "low_space_gb":
			if u.LowSpaceGB > 0 {
				s.LowSpaceGB = u.LowSpaceGB
			}
		case "holding_days":
			if u.HoldingDays != 0 {
				s.HoldingDays = u.HoldingDays
			}
		case "auto_empty_expired":
			s.AutoEmptyExpired = u.AutoEmptyExpired
		case "auto_time":
			s.AutoTime = u.AutoTime
		case "auto_notify_safe_gb":
			s.AutoNotifySafeGB = u.AutoNotifySafeGB
		case "auto_low_free_pct":
			s.AutoLowFreePct = u.AutoLowFreePct
		case "auto_low_free_gb":
			s.AutoLowFreeGB = u.AutoLowFreeGB
		case "auto_quick":
			s.AutoQuick = u.AutoQuick
		case "volumes":
			dropped := false
			for _, v := range u.Volumes {
				if v = filepath.Clean(v); filepath.IsAbs(v) && v != "/" {
					s.Volumes = append(s.Volumes, v)
				} else {
					dropped = true
				}
			}
			if dropped && (len(bad) == 0 || bad[len(bad)-1] != k) {
				bad = append(bad, k) // an entry that isn't a folder path is named, never dropped silently
			}
		}
	}
	return s, bad, nil
}

// settingsGate is for commands that rely on settings.json: a file that can't
// be used stops the command with exit 1; a mistyped key is reported and the
// rest are used. It returns the exit code and whether to stop.
func settingsGate(stdout, stderr io.Writer, cmd, schema string, asJSON bool) (int, bool) {
	_, bad, err := readSettingsFile()
	if err != nil {
		if errors.Is(err, errSettingsNotObject) {
			setFailKind(kindBadJSON)
		}
		setFailKind(kindOther)
		if asJSON {
			return failJSON(stdout, schema, err.Error(), 1), true
		}
		fmt.Fprintln(stderr, prog()+" "+cmd+": "+err.Error())
		return 1, true
	}
	if len(bad) > 0 {
		fmt.Fprintln(stderr, prog()+": ~/.busboy/settings.json: "+strings.Join(bad, ", ")+" "+pickWord(len(bad) == 1, "has a value", "have values")+" of the wrong type, so "+pickWord(len(bad) == 1, "it uses its default", "they use their defaults")+" (a list keeps its valid entries); the other settings are used.")
	}
	return 0, false
}

// protectionErr reports a pin or session file that can't be read: a
// command that moves stops with exit 1 and names it, instead of only holding
// items back.
func protectionErr() error {
	if _, err := guard.LoadPins(); err != nil {
		return err
	}
	if _, err := guard.LoadSessions(); err != nil {
		return err
	}
	return nil
}

// protectionGate stops a command that moves when protections can't be read.
func protectionGate(stdout, stderr io.Writer, cmd, schema string, asJSON bool) (int, bool) {
	err := protectionErr()
	if err == nil {
		return 0, false
	}
	setFailKind(kindOther)
	msg := "can't read your protections, so nothing moves: " + err.Error()
	if asJSON {
		return failJSON(stdout, schema, msg, 1), true
	}
	fmt.Fprintln(stderr, prog()+" "+cmd+": "+msg)
	return 1, true
}

func pickWord(one bool, a, b string) string {
	if one {
		return a
	}
	return b
}

func lowThreshold() int64 { return int64(loadSettings().LowSpaceGB * 1e9) }

// freeSpace reads free space the way macOS Settings shows it.
func freeSpace() space.Result {
	home, _ := os.UserHomeDir()
	return space.Read(home)
}

func newChecker() *guard.Checker { return guard.New(loadSettings().ProtectDays) }

// heldBackText is how every screen words a protection that holds an item
// back: "held back as protected: <why>".
func heldBackText(why string) string {
	return "held back as protected: " + strings.TrimPrefix(why, "protected: ")
}

// markHeldBack records which removable items a protection holds back, so
// scan, map, storage, now and the cleanup plans all count "safe to clear"
// the same way: removable and not protected.
func markHeldBack(rep *scan.Report) {
	c := newChecker()
	scan.MarkHeldBack(rep, func(it core.Item) string {
		if p := c.Check(it); p != nil {
			return p.Why
		}
		return ""
	})
}

// currentItems scans and marks protection.
func currentItems(cfg *config.Config, roots []string, lang string, quiet bool, stderr io.Writer) ([]core.Item, map[string]guard.Protection, error) {
	items, err := doScanQuiet(cfg, roots, lang, 90*time.Second, quiet, stderr)
	if err != nil {
		return nil, nil, err
	}
	return items, newChecker().Apply(items), nil
}

// ---------- project detection ----------

// gitTopTimeout bounds the project lookup (a var so tests can shorten it).
var gitTopTimeout = 10 * time.Second

func gitTop(dir string) string {
	res, err := core.RealRunner{Timeout: gitTopTimeout}.Run(context.Background(), "", "git", "-C", dir, "rev-parse", "--show-toplevel")
	out := res.Stdout
	if err != nil {
		return ""
	}
	return core.Canonical(strings.TrimSpace(string(out)))
}

// projectFor picks the project: --project, else the git root of cwd, else cwd.
func projectFor(flag string) (string, error) {
	if flag != "" {
		// The one path checker every command uses: one that can't
		// be followed is refused, never cleaned lexically.
		p, err := core.CanonicalStrict(flag)
		if err != nil {
			return "", errors.New(resolveWhy(flag, err))
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			return "", fmt.Errorf("%s is not a folder", flag)
		}
		if onExternal(p) {
			return "", fmt.Errorf("%s is on another volume; %s", flag, comingLater)
		}
		if top := gitTop(p); top != "" {
			return top, nil
		}
		return p, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cwd = core.Canonical(cwd)
	if top := gitTop(cwd); top != "" {
		return top, nil
	}
	return cwd, nil
}

// pickSession finds the newest open session for this project, or the only
// open one when no project was named.
func pickSession(project string, explicit bool) (session.Session, []session.Session, error) {
	all := session.List()
	if s, ok := session.Find(project); ok {
		return s, all, nil
	}
	if !explicit && len(all) == 1 {
		return all[0], all, nil
	}
	if len(all) == 0 {
		return session.Session{}, all, errNoSession
	}
	var names []string
	for _, s := range all {
		names = append(names, shortHome(s.Project))
	}
	return session.Session{}, all, fmt.Errorf("no open session for %s; open sessions: %s (use --project)", shortHome(project), strings.Join(names, ", "))
}

// errNoSession: nothing is open at all (done and check exit 0 on it).
var errNoSession = errors.New("no open session")

// hookSession reads the Claude Code hook input (JSON on stdin) when busboy
// runs as a hook (BUSBOY_HOOK=1, set by the hook command bb hooks writes):
// the agent session's id and folder, so two Claude Code sessions in one
// project are two busboy sessions. Input that is missing, not JSON,
// has no session id, or doesn't arrive in time is an error: busboy never
// falls back to picking a session itself, which could close another
// agent's session.
var hookSession = func() (id, cwd string, err error) {
	if os.Getenv("BUSBOY_HOOK") != "1" {
		return "", "", nil
	}
	type in struct {
		SessionID *string `json:"session_id"`
		Cwd       string  `json:"cwd"`
	}
	type res struct {
		v   in
		err error
	}
	ch := make(chan res, 1)
	go func() {
		var v in
		err := json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&v)
		ch <- res{v, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return "", "", fmt.Errorf("the hook input isn't a JSON object (%v)", r.err)
		}
		if r.v.SessionID == nil || strings.TrimSpace(*r.v.SessionID) == "" {
			return "", "", errors.New("the hook input has no session_id")
		}
		return strings.TrimSpace(*r.v.SessionID), strings.TrimSpace(r.v.Cwd), nil
	case <-time.After(2 * time.Second):
		return "", "", errors.New("no hook input arrived on stdin")
	}
}

// hookInputErr reports a hook input busboy can't use: nothing is started
// or closed, exit 1.
func hookInputErr(cmd string, err error, fail func(string, int) int) int {
	setFailKind(kindOther)
	what := "no session was started"
	if cmd == "done" {
		what = "no session was closed"
	}
	return fail(err.Error()+"; "+what+" (BUSBOY_HOOK=1 needs Claude Code's hook input)", 1)
}

// projectErr reports a projectFor error. A bad --project is a usage mistake:
// the usage line, or the command's JSON error with --json.
func projectErr(stdout, stderr io.Writer, cmd string, asJSON bool, projFlag string, err error, fail func(string, int) int) int {
	if projFlag == "" {
		return fail(err.Error(), 2)
	}
	return usageJSONErr(stdout, stderr, cmd, "busboy."+cmd+".v1", asJSON, err.Error(), "--project: "+err.Error())
}

// ---------- start ----------

func runStart(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("start", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	projFlag := fs.String("project", "", "project folder (default: git root of the current folder)")
	cfgPath := fs.String("config", "", "config file (YAML or JSON)")
	fail := func(msg string, code int) int {
		if *asJSON {
			return failJSON(stdout, "busboy.start.v1", msg, code)
		}
		fmt.Fprintln(stderr, prog()+" start: "+msg)
		return code
	}
	if !parseCmd(fs, args, stdout, "busboy.start.v1") {
		return 2
	}
	for _, w := range fs.Args() {
		if strings.TrimSpace(w) == "" {
			msg := "a label word is blank"
			return usageJSONErr(stdout, stderr, "start", "busboy.start.v1", *asJSON, msg, msg)
		}
	}
	label := strings.Join(fs.Args(), " ") // the label: start adding payments == start "adding payments"
	// An explicit --project is checked before anything is read.
	if *projFlag != "" {
		if _, err := projectFor(*projFlag); err != nil {
			return projectErr(stdout, stderr, "start", *asJSON, *projFlag, err, fail)
		}
	}
	usageChecked()
	hookID, hookCwd, herr := hookSession()
	if herr != nil {
		return hookInputErr("start", herr, fail)
	}
	pf := *projFlag
	if pf == "" && hookCwd != "" {
		pf = hookCwd
	}
	project, err := projectFor(pf)
	if err != nil {
		return projectErr(stdout, stderr, "start", *asJSON, *projFlag, err, fail)
	}
	lang := i18n.Detect("")
	// The config is resolved once, by the one path checker: the
	// file start reads is the file it saves for check and done.
	savedCfg := ""
	if *cfgPath != "" {
		if rp, rerr := config.ResolvePath(*cfgPath); rerr == nil {
			savedCfg = rp
		}
	}
	cfg, err := config.Load(cmp.Or(savedCfg, *cfgPath))
	if err != nil {
		configFailKind(err)
		if *asJSON {
			return failJSON(stdout, "busboy.start.v1", "config error: "+err.Error(), 2)
		}
		printConfigErr(stderr, lang, *cfgPath, err)
		return 2
	}
	// The baseline's protections use settings.json.
	if code, stop := settingsGate(stdout, stderr, "start", "busboy.start.v1", *asJSON); stop {
		return code
	}
	rep, err := scanReport(cfg, nil, lang, 90*time.Second, true, stderr)
	if err != nil {
		failErr(err)
		return fail(err.Error(), 1)
	}
	if rep.Incomplete {
		// A partial scan is no baseline: everything it missed would look new at done.
		setFailKind(kindIncomplete)
		msg := "the scan is partial, so no baseline was saved and no session started; run " + prog() + " start again"
		if *asJSON {
			// A partial scan in JSON is incomplete: true with ok false.
			return max(writeJSON(stdout, map[string]any{"schema": "busboy.start.v1", "ok": false, "incomplete": true, "error": msg, "warnings": rep.Warnings}), 1)
		}
		for _, w := range rep.Warnings {
			fmt.Fprintln(stderr, "  "+w)
		}
		return fail(msg, 1)
	}
	items := rep.Items
	fr := freeSpace()
	id := session.NewID()
	if hookID != "" {
		id = session.IDFor(hookID)
	}
	_, existed := session.Get(id)
	// A record an earlier build saved for the same outside id (before ids
	// with capitals were hashed) is this session restarting: it is replaced.
	legacy, hasLegacy := session.Session{}, false
	if hookID != "" {
		if lid := session.LegacyIDFor(hookID); lid != "" {
			legacy, hasLegacy = session.Get(lid)
			existed = existed || hasLegacy
		}
	}
	s := session.Session{ID: id, Project: project, Label: label, Started: time.Now().UTC(), FreeStart: fr.Available, Config: savedCfg, Items: session.Snaps(items)}
	if err := session.Save(s); err != nil {
		failErr(err)
		return fail("can't save the session: "+err.Error(), 1)
	}
	if hasLegacy {
		if err := session.Close(legacy); err != nil && !errors.Is(err, session.ErrReplaced) {
			fmt.Fprintln(stderr, prog()+" start: the session record saved by an earlier build ("+legacy.ID+") could not be closed: "+err.Error())
		}
	}
	onProject := 0
	for _, x := range session.List() {
		if x.Project == project {
			onProject++
		}
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{"schema": "busboy.start.v1", "ok": true, "id": id, "project": project, "label": label,
			"started": s.Started, "free_bytes": fr.Available, "free_source": fr.Source, "items": len(s.Items), "restarted": existed,
			"open_sessions": len(session.List()), "sessions_on_project": onProject, "config": savedCfg})
	}
	pp := pal{fancy(stdout)}
	what := "Started"
	if existed {
		what = "Restarted"
	}
	name := shortHome(project)
	if label != "" {
		name += " (" + label + ")"
	}
	fmt.Fprintln(stdout, pp.c(cBold+cGreen, pp.em("▶️")+what+" a dev session for "+name))
	fmt.Fprintf(stdout, "  Free now: %s · snapshot of %d items · session %s\n", i18n.Size(lang, fr.Available), len(s.Items), id)
	if onProject > 1 {
		fmt.Fprintf(stdout, "  %d sessions are open on this project; it stays protected until every one is closed.\n", onProject)
	}
	fmt.Fprintln(stdout, pp.c(cDim, "  Everything under this project is protected while the session is open."))
	fmt.Fprintln(stdout, pp.c(cDim, "  During: "+prog()+" check · End: "+prog()+" done"))
	return 0
}

// deltaRow is one change since start, for output.
type deltaRow struct {
	Path      string `json:"path"`
	Change    string `json:"change"` // new or grew
	Before    int64  `json:"before_bytes"`
	After     int64  `json:"after_bytes"`
	Grown     int64  `json:"grown_bytes"`
	Tier      string `json:"tier"`
	Category  string `json:"category,omitempty"`
	Protected bool   `json:"protected"`
	Why       string `json:"protected_why,omitempty"`
	ID        string `json:"id,omitempty"`
	N         int    `json:"n,omitempty"`
}

func deltaRows(ds []session.Delta, prot map[string]guard.Protection) []deltaRow {
	rows := []deltaRow{}
	for _, d := range ds {
		r := deltaRow{Path: d.Item.Path, Change: "grew", Before: d.Before, After: d.After, Grown: d.After - d.Before,
			Tier: clean.Tier(d.Item.Verdict), Category: d.Item.Category, ID: clean.ReviewID(d.Item.Path, d.Item.Fingerprint)}
		if d.New {
			r.Change = "new"
		}
		if p, ok := prot[d.Item.Path]; ok {
			r.Protected, r.Why, r.Tier = true, p.Why, "protected"
		}
		rows = append(rows, r)
	}
	return rows
}

// sessionDeltas scans with the config start saved and returns what appeared
// or grew since start in the session's project, with protection as
// it will be once this session is closed. partial says the scan was
// incomplete; configErr marks a config that no longer loads.
func sessionDeltas(s session.Session, quiet bool, stderr io.Writer) (ds []session.Delta, prot map[string]guard.Protection, partial bool, configErr bool, err error) {
	lang := i18n.Detect("")
	cfg, err := config.Load(s.Config)
	if err != nil {
		configFailKind(err)
		return nil, nil, false, true, fmt.Errorf("config error (%s): %w", configSource(s.Config), err)
	}
	rep, err := scanReport(cfg, nil, lang, 90*time.Second, quiet, stderr)
	if err != nil {
		failErr(err)
		return nil, nil, false, false, err
	}
	prot = newChecker().Without(s.ID).Apply(rep.Items)
	for _, d := range session.Diff(s, rep.Items) {
		if session.InProject(d.Item, s.Project) {
			ds = append(ds, d)
		}
	}
	return ds, prot, rep.Incomplete, false, nil
}

func configSource(p string) string {
	if p == "" {
		return "~/.busboy/config.yaml"
	}
	return p
}

func printRows(w io.Writer, rows []deltaRow, lang string, width int, ids bool) {
	pp := pal{fancy(w)}
	for _, r := range rows {
		tag := "+" + i18n.Size(lang, r.Grown)
		tier := r.Tier
		col := cDim
		switch tier {
		case "removable":
			tier, col = "safe to clear", cGreen
		case "protected":
			tier, col = "protected", "\x1b[38;5;75m"
		case "review":
			col = cAmber
		}
		id := ""
		if ids {
			id = r.ID + "  "
			if r.N > 0 {
				id = fmt.Sprintf("%3d  ", r.N) + id
			}
		}
		fmt.Fprintf(w, "  %s%s  %s  %s  %s\n", pp.c(cDim, id), pp.c(cBold, fmt.Sprintf("%9s", tag)),
			output.PlanPath(shortHome(r.Path)), pp.c(cDim, r.Change), pp.c(col, tier))
	}
}

// ---------- check ----------

func runCheck(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("check", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	quiet := fs.Bool("quiet", false, "say nothing unless free space is below the warning level")
	projFlag := fs.String("project", "", "project whose session to check")
	fail := func(msg string, code int) int {
		if *asJSON {
			return failJSON(stdout, "busboy.check.v1", msg, code)
		}
		fmt.Fprintln(stderr, prog()+" check: "+msg)
		return code
	}
	if !parseCmd(fs, args, stdout, "busboy.check.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.check.v1", *asJSON) {
		return 2
	}
	lang := i18n.Detect("")
	project, err := projectFor(*projFlag)
	if err != nil {
		return projectErr(stdout, stderr, "check", *asJSON, *projFlag, err, fail)
	}
	usageChecked()
	// The low-space threshold and protections come from settings.json.
	if code, stop := settingsGate(stdout, stderr, "check", "busboy.check.v1", *asJSON); stop {
		return code
	}
	fr := freeSpace()
	thr := lowThreshold()
	low := fr.Available < thr
	if *quiet && *projFlag != "" {
		// a named project whose session isn't open while another is: the same
		// exit 1 as without --quiet
		if _, all, serr := pickSession(project, true); serr != nil && len(all) > 0 {
			return fail(serr.Error(), 1)
		}
	}
	if *quiet {
		msg := ""
		if low {
			msg = fmt.Sprintf("busboy: only %s free (below %s).", i18n.Size(lang, fr.Available), i18n.Size(lang, thr))
		}
		if *asJSON {
			// One JSON object, and never a notification.
			return writeJSON(stdout, map[string]any{"schema": "busboy.check.v1", "ok": true, "quiet": true, "free_bytes": fr.Available, "free_source": fr.Source,
				"low_space": low, "low_space_threshold_bytes": thr, "message": msg})
		}
		if low {
			fmt.Fprintln(stdout, msg)
			notify(msg)
		}
		return 0
	}
	s, all, serr := pickSession(project, *projFlag != "")
	haveSession := serr == nil
	if !haveSession && len(all) > 0 {
		return fail(serr.Error(), 1) // another project's session is open
	}
	rows := []deltaRow{}
	partial := false
	if haveSession {
		ds, prot, part, cfgErr, err := sessionDeltas(s, *asJSON, stderr)
		if err != nil {
			code := 1
			if cfgErr {
				code = 2
			}
			return fail(err.Error(), code)
		}
		rows, partial = deltaRows(ds, prot), part
	}
	if *asJSON {
		m := map[string]any{"schema": "busboy.check.v1", "ok": !partial, "session_open": haveSession, "open_sessions": len(all),
			"free_bytes": fr.Available, "free_source": fr.Source, "low_space": low, "low_space_threshold_bytes": thr, "changes": rows, "partial": partial, "incomplete": partial}
		if haveSession {
			m["id"], m["project"], m["started"], m["free_at_start_bytes"] = s.ID, s.Project, s.Started, s.FreeStart
		} else {
			m["note"] = "no open session"
		}
		if partial {
			setFailKind(kindIncomplete)
			m["error"] = partialScanMsg
			return writeJSONCode(stdout, m, 1)
		}
		return writeJSON(stdout, m)
	}
	pp := pal{fancy(stdout)}
	width := termWidth(stdout)
	if width < 60 {
		width = 100
	}
	if haveSession {
		fmt.Fprintln(stdout, pp.c(cBold, pp.em("🔎")+prog()+" check · "+shortHome(s.Project)+" · started "+ago(s.Started)))
	} else {
		fmt.Fprintln(stdout, pp.c(cBold, pp.em("🔎")+prog()+" check · no open session"))
	}
	fmt.Fprintln(stdout)
	fmt.Fprintf(stdout, "  Free now   %s", i18n.Size(lang, fr.Available))
	if haveSession {
		fmt.Fprintf(stdout, "  %s", pp.c(cDim, "(at start "+i18n.Size(lang, s.FreeStart)+")"))
	}
	fmt.Fprintln(stdout)
	if low {
		fmt.Fprintln(stdout, pp.c(cBold+cRed, fmt.Sprintf("  ⚠️  Low space: under %s free. Run %s review to see what can go.", i18n.Size(lang, thr), prog())))
	}
	fmt.Fprintln(stdout)
	if !haveSession {
		fmt.Fprintln(stdout, pp.c(cDim, "  Start one with "+prog()+" start to track what a dev session adds."))
		return 0
	}
	if partial {
		setFailKind(kindIncomplete)
		if len(rows) > 0 {
			fmt.Fprintln(stdout, pp.c(cBold, fmt.Sprintf("Appeared or grew since start (partial) · %d", len(rows))))
			printRows(stdout, rows, lang, width, false)
		}
		fmt.Fprintln(stdout, pp.c(cAmber, "  "+partialScanMsg))
		return 1
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "  Nothing new since start.")
		return 0
	}
	fmt.Fprintln(stdout, pp.c(cBold, fmt.Sprintf("Appeared or grew since start · %d", len(rows))))
	printRows(stdout, rows, lang, width, false)
	return 0
}

// notify posts a macOS notification; best effort.
// notify posts a macOS notification (a variable so tests can watch it).
var notify = func(msg string) {
	if space.GOOS != "darwin" {
		return
	}
	q, _ := json.Marshal(msg)
	_ = exec.Command("osascript", "-e", "display notification "+string(q)+" with title \"busboy\"").Run()
}

// ---------- done ----------

func runDone(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("done", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	projFlag := fs.String("project", "", "project whose session to finish")
	keep := fs.Bool("keep-open", false, "show the summary but leave the session open")
	fail := func(msg string, code int) int {
		if *asJSON {
			return failJSON(stdout, "busboy.done.v1", msg, code)
		}
		fmt.Fprintln(stderr, prog()+" done: "+msg)
		return code
	}
	if !parseCmd(fs, args, stdout, "busboy.done.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.done.v1", *asJSON) {
		return 2
	}
	lang := i18n.Detect("")
	// An explicit --project is checked before anything is read.
	if *projFlag != "" {
		if _, err := projectFor(*projFlag); err != nil {
			return projectErr(stdout, stderr, "done", *asJSON, *projFlag, err, fail)
		}
	}
	usageChecked()
	hookID, hookCwd, herr := hookSession()
	if herr != nil {
		return hookInputErr("done", herr, fail)
	}
	pf := *projFlag
	if pf == "" && hookCwd != "" {
		pf = hookCwd
	}
	project, err := projectFor(pf)
	if err != nil {
		return projectErr(stdout, stderr, "done", *asJSON, *projFlag, err, fail)
	}
	if code, stop := settingsGate(stdout, stderr, "done", "busboy.done.v1", *asJSON); stop {
		return code
	}
	recoverHolding(stderr, *asJSON) // only once the arguments are good
	noSession := func(note string) int {
		// Idempotent: a hook may call done twice. The result has
		// the same fields as a finished session's.
		var w io.Writer = stdout
		if *asJSON {
			w = io.Discard
		}
		reminder := remindExpired(w, *asJSON)
		if *asJSON {
			return writeJSON(stdout, map[string]any{"schema": "busboy.done.v1", "ok": true, "session_open": false, "note": note, "changes": []deltaRow{}, "safe_to_clear": []deltaRow{},
				"safe_bytes": 0, "rm_ids": []string{}, "rm_command": "", "rm_numbers_command": "", "review": "", "moved": []any{}, "expired_reminder": reminder, "partial": false})
		}
		fmt.Fprintln(stdout, "No open session: nothing to finish.")
		return 0
	}
	var s session.Session
	if hookID != "" {
		var ok bool
		// A session an earlier build started under the unhashed id is
		// found too, so the end hook closes it after an upgrade.
		if s, ok = session.GetHook(hookID); !ok {
			return noSession("no open session")
		}
	} else {
		var serr error
		s, _, serr = pickSession(project, *projFlag != "")
		if errors.Is(serr, errNoSession) {
			return noSession("no open session")
		}
		if serr != nil {
			return fail(serr.Error(), 1)
		}
	}
	var autoOut io.Writer = stdout
	if *asJSON {
		autoOut = io.Discard
	}
	reminder := remindExpired(autoOut, *asJSON)
	ds, prot, partial, cfgErr, err := sessionDeltas(s, *asJSON, stderr)
	if err != nil {
		code := 1
		if cfgErr {
			code = 2
		}
		return fail(err.Error(), code)
	}
	rows := deltaRows(ds, prot)
	// done's numbered rows are a review snapshot like review's: the
	// numbers it prints work only with --review and that id. A partial scan
	// saves none.
	shown := make([]clean.ReviewEntry, len(ds))
	for i, d := range ds {
		it := d.Item
		shown[i] = clean.ReviewEntry{ID: rows[i].ID, ItemID: it.ID, Kind: it.Kind, Path: it.Path, Verdict: it.Verdict,
			Category: it.Category, SizeBytes: it.SizeBytes, Fingerprint: it.Fingerprint}
	}
	snap := clean.Snapshot("done", shown)
	if !partial {
		// Numbers only with a snapshot that is saved and usable.
		for i := range rows {
			rows[i].N = snap.Items[i].N
		}
	}
	if len(rows) > 0 && !partial {
		if err := clean.SaveReview(snap); err != nil {
			failErr(err)
			return fail("can't save the review list: "+err.Error(), 1)
		}
	} else {
		snap.ID = ""
	}
	safe := []deltaRow{}
	var safeBytes int64
	for _, r := range rows {
		if !r.Protected && r.Tier == "removable" && !deps.Is(r.Path) {
			safe = append(safe, r)
			safeBytes += r.Grown
		}
	}
	// Close only the record read above; a partial scan keeps it open.
	open, closeNote := true, ""
	if !*keep && !partial {
		runAfterPlanHook() // tests: a newer start between the read and the close
		core.Pause("done.before-close", s.ID)
		switch err := session.Close(s); {
		case errors.Is(err, session.ErrReplaced):
			closeNote = "a newer " + prog() + " start replaced this session; that one stays open"
		case err != nil:
			failErr(err)
			return fail("can't close the session: "+err.Error(), 1)
		default:
			open = false
		}
	}
	fr := freeSpace()
	ids := []string{}
	nums := []string{}
	for _, r := range safe {
		ids = append(ids, r.ID)
		nums = append(nums, strconv.Itoa(r.N))
	}
	rmCmd, rmNumbers := "", ""
	if len(ids) > 0 && !partial {
		rmCmd = prog() + " rm " + strings.Join(ids, " ")
		rmNumbers = prog() + " rm " + strings.Join(nums, " ") + " --review " + snap.ID
	}
	if *asJSON {
		m := map[string]any{"schema": "busboy.done.v1", "ok": !partial, "session_open": open, "id": s.ID, "project": s.Project, "label": s.Label,
			"started": s.Started, "free_bytes": fr.Available, "free_source": fr.Source, "free_at_start_bytes": s.FreeStart,
			"changes": rows, "safe_to_clear": safe, "safe_bytes": safeBytes, "rm_ids": ids, "rm_command": rmCmd, "rm_numbers_command": rmNumbers,
			"review": snap.ID, "moved": []any{}, "expired_reminder": reminder, "partial": partial, "incomplete": partial}
		if closeNote != "" {
			m["note"] = closeNote
		}
		if partial {
			setFailKind(kindIncomplete)
			m["error"] = partialScanMsg + " The session stays open."
			return writeJSONCode(stdout, m, 1)
		}
		return writeJSON(stdout, m)
	}
	pp := pal{fancy(stdout)}
	width := termWidth(stdout)
	if width < 60 {
		width = 100
	}
	fmt.Fprintln(stdout, pp.c(cBold, pp.em("🏁")+prog()+" done · "+shortHome(s.Project)+" · started "+ago(s.Started)))
	fmt.Fprintln(stdout)
	fmt.Fprintf(stdout, "  Free now   %s  %s\n", i18n.Size(lang, fr.Available), pp.c(cDim, "(at start "+i18n.Size(lang, s.FreeStart)+")"))
	fmt.Fprintln(stdout)
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "  Nothing in this project appeared or grew since start.")
	} else {
		head := fmt.Sprintf("Appeared or grew since start · %d", len(rows))
		if snap.ID != "" {
			head += " · review " + snap.ID
		}
		fmt.Fprintln(stdout, pp.c(cBold, head))
		printRows(stdout, rows, lang, width, true)
	}
	fmt.Fprintln(stdout)
	if partial {
		setFailKind(kindIncomplete)
		fmt.Fprintln(stdout, pp.c(cAmber, "  "+partialScanMsg+" The session stays open; run "+prog()+" done again."))
		return 1
	}
	if len(safe) > 0 {
		fmt.Fprintln(stdout, "  Safe to clear: "+pp.c(cBold, i18n.Size(lang, safeBytes))+" · to move them to holding: "+pp.c(cCyan, rmNumbers))
	} else {
		fmt.Fprintln(stdout, "  Nothing here is safe to clear right now.")
	}
	fmt.Fprintln(stdout, pp.c(cDim, "  Nothing was moved or deleted. Protected items are never suggested."))
	if closeNote != "" {
		fmt.Fprintln(stdout, "  "+closeNote+".")
	}
	return 0
}

// ---------- protect ----------

func runProtect(args []string, stdout, stderr io.Writer, unprotect bool) int {
	name := "protect"
	if unprotect {
		name = "unprotect"
	}
	fs := newFlags(name, stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	list := new(bool)
	if !unprotect {
		list = fs.Bool("list", false, "list protected paths and open sessions")
	}
	if !parseCmd(fs, args, stdout, "busboy.protect.v1") {
		return 2
	}
	if *list && !maxPositionals(fs, 0, stdout, "busboy.protect.v1", *asJSON) {
		return 2 // --list takes no paths
	}
	if !*list && fs.NArg() == 0 {
		usageChecked() // help with nothing named is help
		msg := "give a path, e.g. " + prog() + " " + name + " ~/code/app"
		return usageJSONErr(stdout, stderr, name, "busboy.protect.v1", *asJSON, msg, msg)
	}
	usageChecked()
	pp := pal{fancy(stdout)}
	if *list && !unprotect {
		// The listing shows protect_days from settings.json.
		if code, stop := settingsGate(stdout, stderr, "protect", "busboy.protect.v1", *asJSON); stop {
			return code
		}
		// An unreadable pin or session file is an error, never "none
		// pinned".
		pins, err := guard.LoadPins()
		ss, serr := session.Load()
		if err == nil && serr != nil {
			err = serr
		}
		if err != nil {
			failErr(err)
			if *asJSON {
				return failJSON(stdout, "busboy.protect.v1", err.Error(), 1)
			}
			printErr(stderr, err)
			return 1
		}
		if *asJSON {
			if pins == nil {
				pins = []guard.Pin{}
			}
			if ss == nil {
				ss = []session.Session{}
			}
			return writeJSON(stdout, map[string]any{"schema": "busboy.protect.v1", "ok": true, "pinned": pins, "open_sessions": ss, "protect_days": loadSettings().ProtectDays, "worktree_recent_days": recentDaysShown()})
		}
		fmt.Fprintln(stdout, pp.c(cBold, pp.em("🛡️")+"Protected paths"))
		if len(pins) == 0 {
			fmt.Fprintln(stdout, "  none pinned")
		}
		for _, p := range pins {
			fmt.Fprintln(stdout, "  "+shortHome(p.Path))
		}
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, pp.c(cBold, "Open dev sessions (their projects are protected)"))
		if len(ss) == 0 {
			fmt.Fprintln(stdout, "  none")
		}
		for _, s := range ss {
			fmt.Fprintf(stdout, "  %s  %s\n", shortHome(s.Project), pp.c(cDim, "started "+ago(s.Started)))
		}
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, pp.c(cDim, "Also protected: projects with commits or file changes in the last %d days.\n"), loadSettings().ProtectDays)
		if d, ok := recentDaysShown().(int); ok {
			fmt.Fprintln(stdout, pp.c(cDim, fmt.Sprintf("Worktrees created or changed in the last %d %s are always kept (worktree_recent_days).", d, plural(d, "day"))))
		} else {
			fmt.Fprintln(stdout, pp.c(cDim, "The recent-worktree check is off (worktree_recent_days: \"off\")."))
		}
		if w := recentDaysWarning(); w != "" {
			fmt.Fprintln(stderr, "busboy: "+w)
		}
		return 0
	}
	paths := []string{}
	// Every path must be one the system can follow: a missing folder or a
	// file before "..", a symlink loop or an unreadable folder is refused,
	// and nothing is pinned or unpinned, never a lexical guess.
	for _, a := range fs.Args() {
		if _, err := core.CanonicalStrict(a); err != nil {
			setFailKind(kindNotFound)
			msg := resolveWhy(a, err) + "; nothing was " + map[bool]string{true: "unprotected", false: "protected"}[unprotect]
			if *asJSON {
				return failJSON(stdout, "busboy.protect.v1", msg, 1)
			}
			fmt.Fprintln(stderr, prog()+" "+name+": "+msg)
			return 1
		}
	}
	if unprotect {
		// Every path is checked first: one that is not pinned changes
		// nothing.
		done, notPinned, err := guard.UnpinAll(fs.Args())
		msg := ""
		if err != nil {
			failErr(err)
			msg = err.Error()
		} else if len(notPinned) > 0 {
			var names []string
			for _, p := range notPinned {
				names = append(names, shortHome(p))
			}
			msg = strings.Join(names, ", ") + " " + map[bool]string{true: "was", false: "were"}[len(names) == 1] + " not pinned; nothing was unprotected"
		}
		if msg != "" {
			if *asJSON {
				return failJSON(stdout, "busboy.protect.v1", msg, 1)
			}
			fmt.Fprintln(stderr, prog()+" unprotect: "+msg)
			return 1
		}
		if *asJSON {
			return writeJSON(stdout, map[string]any{"schema": "busboy.protect.v1", "ok": true, "action": name, "paths": done})
		}
		for _, p := range done {
			fmt.Fprintln(stdout, "Unprotected "+shortHome(p))
		}
		return 0
	}
	for _, a := range fs.Args() {
		p, err := guard.PinPath(a)
		if err != nil {
			failErr(err)
			if *asJSON {
				return failJSON(stdout, "busboy.protect.v1", err.Error(), 1)
			}
			printErr(stderr, err)
			return 1
		}
		paths = append(paths, p)
		if !*asJSON {
			fmt.Fprintln(stdout, pp.c(cGreen, "🛡️ Protected ")+shortHome(p)+"  "+pp.c(cDim, "(and everything inside; undo with "+prog()+" unprotect)"))
		}
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{"schema": "busboy.protect.v1", "ok": true, "action": name, "paths": paths})
	}
	return 0
}

// afterPlanHook, when a test sets it, runs once the plan is confirmed and
// right before the engine starts moving (a pin or session added "between plan
// and move"), and in done between reading the session and closing it.
var afterPlanHook func()

func runAfterPlanHook() {
	if afterPlanHook != nil {
		afterPlanHook()
	}
}

// overrides is what a person at the terminal confirmed by typing a path:
// for each item, the pins and open sessions that covered it at that moment.
type overrides map[string]map[string]bool

// ask takes the protections covering it now, before the prompt, then asks
// the person to type its path. Only the protections that were there when
// the question was shown are overridden: a pin or session added while the
// prompt was open still stops the item. A pin or session file that can't be
// read is an error: nothing is overridden.
func (o overrides) ask(w io.Writer, it core.Item) (bool, error) {
	ps, err := guard.AllNow(it)
	if err != nil {
		return false, err
	}
	if !confirmOverride(w, it.Path) {
		return false, nil
	}
	// By identity, never by reason text: a pin removed and added again at
	// the same path, or a session restarted with the same id, while the
	// prompt was open is a new protection the person never saw.
	set := map[string]bool{}
	for _, p := range ps {
		set[p.Key] = true
	}
	o[it.Path] = set
	return true, nil
}

// protectedNow is the engine's check right before each move, called
// with the state lock held through the move: pins and open sessions are
// re-read from disk, so one added after the plan stops that item. An
// override covers only the protections the person confirmed; a pin or
// session added since, or a file that can't be read, still stops the item.
//
// review, when set, is the review snapshot the picks came from: it must
// still be the latest saved one, checked under the same lock right before
// each move, or the run stops there.
func protectedNow(ov overrides, review ...string) func(core.Item) (string, error) {
	return func(it core.Item) (string, error) {
		if len(review) > 0 && review[0] != "" {
			if cur, ok := clean.LoadReview(); !ok || cur.ID != review[0] {
				return "", errors.New("review " + review[0] + " is stale (a newer listing replaced it); run " + prog() + " review again")
			}
		}
		ps, err := guard.AllNowLocked(it)
		if err != nil {
			return "", err
		}
		ok := ov[it.Path]
		for _, p := range ps {
			if p.Key == "" || !ok[p.Key] {
				return p.Why, nil
			}
		}
		return "", nil
	}
}

// confirmOverride asks a human to type the path. Only called on a real TTY.
func confirmOverride(w io.Writer, path string) bool {
	fmt.Fprintf(w, "⚠️  %s is protected. Type its path to remove it anyway: ", shortHome(path))
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	// The typed path goes through the same resolver as every named path:
	// one that can't be followed confirms nothing.
	for _, m := range []core.PathMode{{KeepLink: true}, {}} {
		if u, err := core.ResolveUserPath(line, m); err == nil && u.Exists && u.Path == path {
			return true
		}
	}
	return false
}

// overrideAllowed reports whether a protection override may even be offered.
func overrideAllowed(stdout io.Writer, override bool) bool {
	return override && isTTY(stdout) && stdinTTY()
}
