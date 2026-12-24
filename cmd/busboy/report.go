package main

// bb report (0.8.0): a problem report to paste into a GitHub issue. It
// prints everything first, then asks before opening a prefilled issue in
// the browser. Nothing is ever sent by busboy itself: the user reads the
// report and submits the issue (or doesn't).
//
// The report is an allowlist: it is built only from fields busboy defines
// (versions, settings states, the command name, busboy's own flag names, an
// error kind, the exit code, a panic's function names and file base names,
// counts, sizes, reason codes and salted hashes). Free text (paths, URLs,
// branch and repo names, argument values, error messages, scan messages,
// warnings, evidence, commit ids, labels from the user's config) is never
// put in it. --include-names adds names back only as structured fields of
// each scan item (path, branch, repo, category label).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/redact"
	"github.com/burgoa-labs/busboy/internal/scan"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

const (
	issueNewURL = "https://github.com/burgoa-labs/busboy/issues/new"
	// maxIssueURL keeps the prefilled link well under what browsers and
	// GitHub accept; a longer report is cut and saved to a file to attach.
	maxIssueURL = 6000
)

// openURL opens a link in the browser. Tests stub it, so no test opens anything.
// On Linux xdg-open can block until the browser exits, so it is only
// started, never waited for; whether it worked can't be known, so the link
// is printed too (openPrintsLink).
var openURL = func(u string) error {
	switch runtime.GOOS {
	case "darwin":
		_, err := (core.RealRunner{}).Run(context.Background(), "", "open", u)
		return err
	case "linux":
		return startDetached("xdg-open", u)
	}
	return errors.New("can't open a browser here")
}

// openPrintsLink: after opening, also print the link (the opener isn't waited for).
var openPrintsLink = runtime.GOOS == "linux"

// startDetached starts argv in its own session with no stdio and doesn't wait.
func startDetached(argv ...string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reaped if busboy is still running when it exits
	return nil
}

// bugReport is what bb report shows (schema/report.v1.json). Every field is
// one busboy defines; there is no free-text field.
type bugReport struct {
	Schema           string       `json:"schema"`
	Version          string       `json:"version"`
	OS               string       `json:"os"`
	Arch             string       `json:"arch"`
	Go               string       `json:"go"`
	Install          string       `json:"install"`
	ErrorReports     string       `json:"error_reports"`                 // on, off, not_asked
	UpdateCheck      string       `json:"update_check"`                  // on, off
	UpdateCheckOffBy string       `json:"update_check_off_by,omitempty"` // what turned it off
	SettingsWarnings []string     `json:"settings_warnings,omitempty"`   // fixed codes, never the setting's text
	LastError        *lastError   `json:"last_error"`
	Scan             *scanSummary `json:"scan,omitempty"`
	ScanError        string       `json:"scan_error,omitempty"` // an error kind, never the message
	NamesIncluded    bool         `json:"names_included"`
	Privacy          string       `json:"privacy"`
}

const (
	privacyNoNames = "only fields busboy defines: no paths, names, arguments, error text, evidence or commit ids; items, repos and custom categories are salted hashes"
	privacyNames   = "only fields busboy defines; --include-names adds each scan item's path, branch, repo and category label (home as ~ and username path components redacted); still no arguments, error text, evidence or commit ids"
)

// scanSummary is the structured summary of a scan bb report --scan includes.
type scanSummary struct {
	Offline      bool       `json:"offline"` // GitHub was not asked
	Incomplete   bool       `json:"incomplete"`
	DurationMs   int64      `json:"duration_ms"`
	Config       string     `json:"config"` // default or custom
	Roots        int        `json:"roots"`
	Warnings     int        `json:"warnings"` // how many; never their text
	WarningCodes []string   `json:"warning_codes,omitempty"`
	Totals       scanTotals `json:"totals"`
	Items        []scanItem `json:"items"`
}

type scanTotals struct {
	Items          int              `json:"items"`
	Bytes          int64            `json:"bytes"`
	ByVerdict      map[string]int   `json:"by_verdict"`
	BytesByVerdict map[string]int64 `json:"bytes_by_verdict"`
}

type scanItem struct {
	ID            string       `json:"id"` // salted hash of the item's path (a stale registration: its repo and path)
	Kind          string       `json:"kind"`
	Rule          string       `json:"rule"`
	Category      string       `json:"category,omitempty"` // built-in id, or a hash for the user's own
	SafetyClass   string       `json:"safety_class"`
	Verdict       string       `json:"verdict"`
	SizeBytes     int64        `json:"size_bytes"`
	SizeComplete  bool         `json:"size_complete"`
	AgeDays       *int         `json:"age_days,omitempty"` // days since the newest change seen
	UniqueCommits *int         `json:"unique_commits"`     // nil when the commit graph was not checked
	RepoID        string       `json:"repo_id,omitempty"`  // hash of the owning repo's path (matches that repo's id)
	NestedInID    string       `json:"nested_in_id,omitempty"`
	Reasons       []scanReason `json:"reasons"`
	// --include-names only:
	Path   string `json:"path,omitempty"`
	Branch string `json:"branch,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Label  string `json:"label,omitempty"`
}

type scanReason struct {
	Code     string           `json:"code"`
	Severity string           `json:"severity"`
	Args     map[string]int64 `json:"args,omitempty"`     // numeric arguments only (count, days, pr)
	Evidence int              `json:"evidence,omitempty"` // how many pieces of evidence; never the evidence
}

type reportOpts struct {
	includeNames bool
	keepSalt     bool                         // save a new salt (bb report); MCP never writes
	scan         func() (*scan.Report, error) // nil: no scan in the report
}

// reportScanner is the scan bb report --scan runs; tests swap it.
var reportScanner = reportScan

// reportSalt is this install's secret salt for report hashes
// (~/.busboy/report-salt, 0600). It never leaves the machine. When keep is
// false (MCP, which writes nothing) and there is none yet, a one-off salt is
// used: hashes still match within that report.
func reportSalt(keep bool) string {
	p := filepath.Join(clean.Dir(), "report-salt")
	if b, err := os.ReadFile(p); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 32 {
			return s
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	s := hex.EncodeToString(b)
	if keep && os.MkdirAll(clean.Dir(), 0o700) == nil {
		if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			_, werr := f.WriteString(s + "\n")
			if f.Close() == nil && werr == nil {
				return s
			}
		} else if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
			return strings.TrimSpace(string(b)) // another run saved one first
		}
	}
	return s
}

// buildReport gathers the report from busboy's own fields.
func buildReport(o reportOpts) (*bugReport, error) {
	r := &bugReport{Schema: "busboy.report.v1", Version: canonicalVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Go: goVersionOnly(runtime.Version()), Install: installKind(), LastError: readLastError(), NamesIncluded: o.includeNames, Privacy: privacyNoNames}
	if o.includeNames {
		r.Privacy = privacyNames
	}
	r.ErrorReports = readTelemetryStatus().Choice
	r.UpdateCheck = "on"
	if off := updateCheckOff(); off != "" {
		r.UpdateCheck, r.UpdateCheckOffBy = "off", off
	}
	if recentDaysWarning() != "" {
		r.SettingsWarnings = append(r.SettingsWarnings, warnRecentDaysInvalid)
	}
	if o.scan != nil {
		if rep, err := o.scan(); err != nil {
			r.ScanError = errKind(err)
		} else {
			r.Scan = summarizeScan(rep, redact.NewHasher(reportSalt(o.keepSalt)), o.includeNames)
		}
	}
	return r, nil
}

var (
	knownVerdicts = map[string]bool{verdictUnknown: true, string(core.Removable): true, string(core.Review): true, string(core.Keep): true, string(core.ReportOnly): true}
	knownSev      = map[string]bool{string(core.Proof): true, string(core.Warn): true, string(core.Block): true, string(core.Info): true}
	knownClasses  = map[string]bool{string(core.S0): true, string(core.S1): true, string(core.S2): true, string(core.S3): true, string(core.S4): true}
	knownKindsIt  = map[string]bool{"worktree": true, "orphan_dir": true, "stale_registration": true, "main_worktree": true, "category": true}
	knownCodes    = func() map[string]bool {
		m := map[string]bool{}
		for _, c := range []string{core.ReachableFromRemote, core.MergedPRContainsHead, core.CleanTree, core.RegenerableByRule, core.AppNotRunning,
			core.UniqueCommits, core.DirtyTracked, core.UntrackedFiles, core.Locked, core.LiveSession, core.OpenPR, core.NoPRProof,
			core.CommitsAfterMerge, core.MainWorktree, core.ProbeFailed, core.PathEscape, core.NotGitignored, core.ContainsGit,
			core.PRClosedUnmerged, core.NotableIgnoredFiles, core.PatchEquivalentOnly, core.StaleRemoteRefs, core.StashMatch,
			core.OrphanDir, core.OwnerRepoMissing, core.CategoryReview, core.DockerData, core.AgentStateHint, core.CategoryMatch,
			core.RecentActivity, core.SelfCwd, core.NoUpstream, core.SymlinkedIgnored, core.AppRunning, core.ProjectInUse, reasonGitUnknown, reasonHeadUnresolved} {
			m[c] = true
		}
		return m
	}()
)

// builtinCategories are the category ids busboy ships with.
func builtinCategories() map[string]bool {
	m := map[string]bool{deps.Category: true}
	for _, c := range config.Default().Categories {
		m[c.ID] = true
	}
	return m
}

// summarizeScan keeps only busboy's own fields of a scan. With names, each
// item's path, branch, repo and category label are added as fields.
func summarizeScan(rep *scan.Report, h redact.Hasher, names bool) *scanSummary {
	home, _ := os.UserHomeDir()
	username := ""
	if names {
		if u, err := user.Current(); err == nil {
			username = u.Username
		}
	}
	paths := make(map[string]string, len(rep.Items))
	for _, it := range rep.Items {
		paths[it.ID] = it.Path
	}
	builtin := builtinCategories()
	rules := map[string]bool{worktrees.RuleLinked.ID: true, worktrees.RuleStale.ID: true, worktrees.RuleOrphan.ID: true, deps.Category: true}
	for c := range builtin {
		rules["category."+c] = true
	}
	or := func(ok bool, v, kind string) string {
		if ok || v == "" {
			return v
		}
		return h.Hash(kind, v)
	}
	s := &scanSummary{Offline: true, Incomplete: rep.Incomplete, DurationMs: rep.DurationMs, Config: "custom", Roots: len(rep.Roots),
		Items: []scanItem{}, Warnings: len(rep.Warnings),
		Totals: scanTotals{Items: rep.Totals.Items, Bytes: rep.Totals.Bytes, ByVerdict: map[string]int{}, BytesByVerdict: map[string]int64{}}}
	for _, code := range []string{warningGitNotRun, warningIgnoreUnknown} {
		for _, warning := range rep.Warnings {
			if warning == code {
				s.WarningCodes = append(s.WarningCodes, code)
				break
			}
		}
	}
	if rep.ConfigSource == "" || rep.ConfigSource == config.Default().Source {
		s.Config = "default"
	}
	for k, v := range rep.Totals.ByVerdict {
		if knownVerdicts[k] {
			s.Totals.ByVerdict[k] = v
		}
	}
	for k, v := range rep.Totals.BytesByVerdict {
		if knownVerdicts[k] {
			s.Totals.BytesByVerdict[k] = v
		}
	}
	for _, it := range rep.Items {
		si := scanItem{ID: reportItemID(h, it), Kind: or(knownKindsIt[it.Kind], it.Kind, "kind"), Rule: it.Rule,
			Category: or(builtin[it.Category], it.Category, "category"), SafetyClass: or(knownClasses[string(it.SafetyClass)], string(it.SafetyClass), "class"),
			Verdict: or(knownVerdicts[string(it.Verdict)], string(it.Verdict), "verdict"), SizeBytes: it.SizeBytes, SizeComplete: it.SizeComplete,
			RepoID: h.Hash("path", it.OwnerRepo), Reasons: []scanReason{}}
		if string(it.Verdict) != verdictUnknown {
			count := len(it.UniqueCommits)
			si.UniqueCommits = &count
		}
		if it.NestedIn != "" {
			parent := paths[it.NestedIn]
			if parent == "" {
				parent = it.NestedIn
			}
			si.NestedInID = h.Hash("path", parent)
		}
		if !rules[it.Rule] {
			if c, ok := strings.CutPrefix(it.Rule, "category."); ok {
				si.Rule = "category." + h.Hash("category", c) // the same hash as the category
			} else {
				si.Rule = h.Hash("rule", it.Rule)
			}
		}
		if it.NewestMTime > 0 && !rep.StartedAt.IsZero() {
			d := int(rep.StartedAt.Sub(time.Unix(it.NewestMTime, 0)).Hours() / 24)
			if d >= 0 {
				si.AgeDays = &d
			}
		}
		for _, rs := range it.Reasons {
			sr := scanReason{Code: or(knownCodes[rs.Code], rs.Code, "code"), Severity: or(knownSev[string(rs.Severity)], string(rs.Severity), "severity"),
				Evidence: len(rs.Evidence)}
			for _, k := range reasonArgKeys[rs.Code] {
				if n, err := strconv.ParseInt(rs.Args[k], 10, 64); err == nil {
					if sr.Args == nil {
						sr.Args = map[string]int64{}
					}
					sr.Args[k] = n
				}
			}
			si.Reasons = append(si.Reasons, sr)
		}
		if names {
			si.Path, si.Branch, si.Repo = redact.ReportPath(home, username, it.Path), it.Branch, redact.ReportPath(home, username, it.OwnerRepo)
			si.Label = it.Label
		}
		s.Items = append(s.Items, si)
	}
	return s
}

// reportItemID is an item's hashed id. A stale registration is a repo's
// record of a gone folder, so it hashes owner and path, as the scan keys it:
// it never shares an id with a live folder at that path or with another
// repo's record of the same path.
func reportItemID(h redact.Hasher, it core.Item) string {
	if it.Kind == "stale_registration" {
		return h.Hash("stale_registration", it.OwnerRepo+"\x00"+it.Path)
	}
	return h.Hash("path", it.Path)
}

// reasonArgKeys are the numeric arguments a report keeps, per reason code
// (the ones the scan sets as numbers). Any other code, or any other key of
// these codes (a branch, an app list, a category id), keeps no argument.
var reasonArgKeys = map[string][]string{
	core.UniqueCommits: {"count"}, core.DirtyTracked: {"count"}, core.UntrackedFiles: {"count"},
	core.NotableIgnoredFiles: {"count"}, core.SymlinkedIgnored: {"count"}, core.StashMatch: {"count"},
	core.LiveSession: {"count"}, core.AppRunning: {"count"}, core.ProjectInUse: {"count"},
	core.RecentActivity: {"days"}, core.StaleRemoteRefs: {"days"},
	core.OpenPR: {"pr"}, core.MergedPRContainsHead: {"pr"}, core.CommitsAfterMerge: {"pr"}, core.PRClosedUnmerged: {"pr"},
}

func installKind() string {
	if strings.Contains(upgradeHint(), "brew") {
		return "homebrew"
	}
	return "go install or source"
}

// text is the report as people read it, in the terminal and in the issue.
func (r *bugReport) text() string {
	var b strings.Builder
	p := func(k, v string) { fmt.Fprintf(&b, "%-14s %s\n", k+":", v) }
	fmt.Fprintf(&b, "busboy report (%s)\n", r.Privacy)
	p("version", r.Version)
	p("os/arch", r.OS+"/"+r.Arch)
	p("go", r.Go)
	p("installed", r.Install)
	p("error reports", strings.ReplaceAll(r.ErrorReports, "_", " "))
	if r.UpdateCheckOffBy != "" {
		p("update check", r.UpdateCheck+" ("+r.UpdateCheckOffBy+")")
	} else {
		p("update check", r.UpdateCheck)
	}
	if len(r.SettingsWarnings) > 0 {
		p("settings", strings.Join(r.SettingsWarnings, ", "))
	}
	if e := r.LastError; e != nil {
		p("last error", fmt.Sprintf("%s · exit %d · %s · %s (busboy %s)", e.Command, e.ExitCode, e.Kind, e.Time.UTC().Format(time.RFC3339), e.Version))
		if len(e.Flags) > 0 || e.UnknownFlags > 0 || e.Positional > 0 {
			var parts []string
			if len(e.Flags) > 0 {
				parts = append(parts, strings.Join(e.Flags, " "))
			}
			if e.UnknownFlags > 0 {
				parts = append(parts, fmt.Sprintf("%d other flag(s)", e.UnknownFlags))
			}
			if e.Positional > 0 {
				parts = append(parts, fmt.Sprintf("%d argument(s)", e.Positional))
			}
			p("  flags", strings.Join(parts, " · "))
		}
		if len(e.Stack) > 0 {
			b.WriteString("  stack:\n")
			for _, f := range e.Stack {
				fmt.Fprintf(&b, "    %s (%s:%d)\n", f.Func, f.File, f.Line)
			}
		} else if e.StackFrames > 0 {
			p("  stack", fmt.Sprintf("%d frame(s), saved by another busboy build (not shown)", e.StackFrames))
		}
	} else {
		p("last error", "none recorded")
	}
	if r.ScanError != "" {
		p("scan", "failed ("+r.ScanError+")")
	}
	if r.Scan != nil {
		js, _ := json.MarshalIndent(r.Scan, "", "  ")
		b.WriteString("scan:\n")
		b.Write(js)
		b.WriteString("\n")
	}
	return b.String()
}

// maxTitle keeps the title short; the link's length cap counts it too.
const maxTitle = 120

func (r *bugReport) issueTitle() string {
	t := "busboy " + r.Version + ": "
	if e := r.LastError; e != nil {
		t = fmt.Sprintf("busboy %s: %s failed (%s)", e.Version, e.Command, e.Kind)
	}
	return cutRunes(t, maxTitle)
}

func cutRunes(s string, n int) string {
	if n <= 1 {
		return ""
	}
	if rs := []rune(s); len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return s
}

// issueURL is the prefilled new-issue link, never longer than maxIssueURL
// (title included). A report too long for a link is cut, with note saying
// where the full one is.
func issueURL(title, report, note string) (string, bool) {
	title = cutRunes(title, maxTitle)
	for len(issueNewURL+"?title="+url.QueryEscape(title)) > maxIssueURL/2 && title != "" {
		title = cutRunes(title, len([]rune(title))/2) // a title of escaped characters: halve it
	}
	build := func(rep string, cut bool) string {
		var b strings.Builder
		b.WriteString("<!-- Drafted by `busboy report` from fields busboy defines; please read it before submitting. -->\n\n")
		b.WriteString("**What happened?**\n\n\n**What did you expect?**\n\n\n**Report**\n\n```text\n")
		b.WriteString(rep)
		if cut {
			b.WriteString("\n… (cut to fit a link)")
		}
		b.WriteString("\n```\n")
		if cut && note != "" {
			b.WriteString("\n" + note + "\n")
		}
		return issueNewURL + "?title=" + url.QueryEscape(title) + "&body=" + url.QueryEscape(b.String())
	}
	if u := build(report, false); len(u) <= maxIssueURL {
		return u, false
	}
	rs := []rune(report)
	lo, hi := 0, len(rs)
	for lo < hi { // longest prefix that fits
		mid := (lo + hi + 1) / 2
		if len(build(string(rs[:mid]), true)) <= maxIssueURL {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return build(string(rs[:lo]), true), true
}

type reportJSON struct {
	OK bool `json:"ok"`
	*bugReport
	IssueURL  string `json:"issue_url"`
	Truncated bool   `json:"truncated"`
	SavedTo   string `json:"saved_to,omitempty"`
}

func runReport(args []string, stdout, stderr io.Writer) int {
	// Like every command, a usage mistake names the bad flag or word
	fs := newFlags("report", io.Discard)
	printOnly := fs.Bool("print", false, "print the report; ask nothing, open nothing")
	asJSON := fs.Bool("json", false, "machine-readable output (opens nothing)")
	yes := fs.Bool("yes", false, "open the prefilled issue without asking (terminal only)")
	names := fs.Bool("include-names", false, "add each scan item's path, branch, repo and category label (home shown as ~)")
	withScan := fs.Bool("scan", false, "include a structured scan summary (codes, sizes, counts, hashes)")
	if err := parseArgs(fs, args); err != nil || fs.NArg() > 0 {
		msg := ""
		if err != nil {
			msg = err.Error()
			// A flag's value is never echoed (it may be a URL or a token);
			// the flag itself is named.
			if i := strings.LastIndex(msg, " for -"); strings.HasPrefix(msg, "invalid") && i >= 0 {
				name, _, _ := strings.Cut(msg[i+len(" for "):], ":")
				msg = "invalid value for " + name
			}
		} else {
			msg = fmt.Sprintf("unexpected argument %q", fs.Arg(0))
		}
		return usageJSONErr(stdout, stderr, "report", "busboy.report.v1", wantsJSON(args), msg, msg)
	}
	lang := i18n.Detect("")
	o := reportOpts{includeNames: *names, keepSalt: true}
	if *withScan {
		spOut := stderr
		if *asJSON {
			spOut = io.Discard
		}
		o.scan = func() (*scan.Report, error) { return reportScanner(spOut) }
	}
	rep, err := buildReport(o)
	if err != nil {
		failErr(err)
		if *asJSON {
			return failJSON(stdout, "busboy.report.v1", err.Error(), 1) // one object
		}
		printErr(stderr, err)
		return 1
	}
	text := rep.text()
	savedTo := ""
	save := func() string {
		if savedTo == "" {
			dir := busboyDir("reports")
			p, err := saveReportFile(dir, time.Now(), []byte(text))
			if err != nil {
				fmt.Fprintf(stderr, "busboy: couldn't save the full report in %s (%s)\n", shortHome(dir), reportSaveErrKind(err))
				return ""
			}
			home, _ := os.UserHomeDir()
			savedTo = redact.ReportPath(home, "", p)
		}
		return savedTo
	}
	// The note names the file only once it exists; the link is rebuilt with
	// it. The issue gets the file's name only, never its folder.
	link, cut := issueURL(rep.issueTitle(), text, "")
	if cut && !*printOnly {
		if p := save(); p != "" {
			link, _ = issueURL(rep.issueTitle(), text, "The full report is in "+filepath.Base(p)+" on the reporter's computer; it will be attached.")
		}
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if enc.Encode(reportJSON{OK: true, bugReport: rep, IssueURL: link, Truncated: cut, SavedTo: savedTo}) != nil {
			return 1
		}
		return 0
	}
	fmt.Fprint(stdout, text)
	if *printOnly {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, link) // the link is known, so it is printed
		return 0
	}
	fmt.Fprintln(stdout)
	if cut && savedTo != "" {
		fmt.Fprintln(stdout, i18n.T(lang, "ui.report.truncated", map[string]string{"path": savedTo}))
	}
	if !supportTTY() || !isTTY(stdout) {
		// Never a browser without a person at the terminal.
		fmt.Fprintln(stdout, i18n.T(lang, "ui.report.not_tty", nil))
		fmt.Fprintln(stdout, link)
		return 0
	}
	if !*yes && !askYesNo(stdout, i18n.T(lang, "ui.report.ask", nil)+" ") {
		fmt.Fprintln(stdout, i18n.T(lang, "ui.report.not_opened", map[string]string{"cmd": prog() + " report --print"}))
		fmt.Fprintln(stdout, link) // declined: the link, to open later
		return 0
	}
	if err := openURL(link); err != nil {
		fmt.Fprintln(stdout, i18n.T(lang, "ui.report.open_failed", nil))
		fmt.Fprintln(stdout, link)
		return 0
	}
	fmt.Fprintln(stdout, i18n.T(lang, "ui.report.opened", nil))
	if openPrintsLink {
		fmt.Fprintln(stdout, link) // the opener isn't waited for: the link, in case nothing opened
	}
	return 0
}

// errReportDirUnsafe: the reports folder is a symlink, not a folder, or not this user's.
var errReportDirUnsafe = errors.New("reports folder is a symlink or not yours")

func reportSaveErrKind(err error) string {
	if errors.Is(err, errReportDirUnsafe) {
		return "unsafe_folder"
	}
	return errKind(err)
}

// saveReportFile writes the full report to dir/report-<time>[-N].txt for this
// user only. The reports folder is opened once, without following a symlink
// (O_NOFOLLOW|O_DIRECTORY), and checked through that handle: a real folder
// owned by this user. The file is then created relative to the same handle
// (openat, O_EXCL|O_NOFOLLOW, 0600), so swapping or replacing the folder by
// name afterwards can't redirect the write.
func saveReportFile(dir string, now time.Time, data []byte) (string, error) {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
			return "", err
		}
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, syscall.EMLINK) {
			return "", errReportDirUnsafe
		}
		return "", err
	}
	defer unix.Close(dfd)
	var st unix.Stat_t
	if err := unix.Fstat(dfd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || int(st.Uid) != os.Getuid() {
		return "", errReportDirUnsafe
	}
	if st.Mode&0o077 != 0 { // only ever tightened, through the handle
		if err := unix.Fchmod(dfd, uint32(st.Mode&0o700)); err != nil {
			return "", err
		}
	}
	stem := "report-" + now.Format("20060102-150405")
	for i := 1; i < 100; i++ {
		name := stem + ".txt"
		if i > 1 {
			name = stem + "-" + strconv.Itoa(i) + ".txt"
		}
		fd, err := unix.Openat(dfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		f := os.NewFile(uintptr(fd), name)
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		p := filepath.Join(dir, name)
		if werr != nil {
			_ = unix.Unlinkat(dfd, name, 0)
			return "", werr
		}
		return p, nil
	}
	return "", errors.New("too many reports with the same name")
}
