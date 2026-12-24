package main

// Anonymous error reports (0.8.0). Off by default; asked once on the first
// interactive run; bb telemetry on|off|status changes or shows it.
//
// A report is exactly errorReport below: version, OS/arch, the command name
// (never its arguments), an error kind (failkind.go), the exit code and a random
// install id. Never paths, folder or repo names, user or host names, sizes, flags, stack frames or
// the error text. The endpoint is set at build time
// (-ldflags "-X main.telemetryEndpoint=https://..."); a build without one
// never sends anything, and then busboy doesn't ask either. busboy itself
// never posts or waits: a detached copy of busboy sends the report (see
// sendErrorReport).

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/i18n"
)

// telemetryEndpoint is set at release time with -ldflags. Empty: a no-op.
var telemetryEndpoint string

// telemetryHTTP sends a report once, even if the server redirects the POST.
var telemetryHTTP = &http.Client{
	Timeout:       2 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// telemetryURL is the endpoint when it is usable: https, or http only to
// this machine (tests' httptest servers). "" otherwise.
func telemetryURL() string {
	u, err := url.Parse(telemetryEndpoint)
	if telemetryEndpoint == "" || err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	switch u.Scheme {
	case "https":
		return telemetryEndpoint
	case "http":
		h := u.Hostname()
		if ip := net.ParseIP(h); h == "localhost" || ip != nil && ip.IsLoopback() {
			return telemetryEndpoint
		}
	}
	return ""
}

const errorReportSchema = "busboy.error.v1"

// errorReport is everything an error report contains (schema/error-report.v1.json).
type errorReport struct {
	Schema    string `json:"schema"`
	InstallID string `json:"install_id"`
	Version   string `json:"version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Command   string `json:"command"`
	Kind      string `json:"kind"`
	ExitCode  int    `json:"exit_code"`
}

// telemetryBlockedBy names the env var that turns reports off, or "". CI
// counts too: nothing is sent from a CI run, whatever the setting.
func telemetryBlockedBy() string {
	for _, v := range []string{"DO_NOT_TRACK", "BUSBOY_NO_TELEMETRY"} {
		if envOn(v) {
			return v
		}
	}
	if inCI() {
		return "CI"
	}
	return ""
}

// telemetryActive reports whether a report would be sent now.
func telemetryActive(p supportPrefs) bool {
	return telemetryURL() != "" && telemetryBlockedBy() == "" && p.ErrorReports != nil && *p.ErrorReports && p.InstallID != ""
}

// Kinds that are the user's input, not busboy's bug: recorded locally, not sent.
var unsentKinds = map[string]bool{"usage": true, "refused": true, "usage_or_refused": true}

func reportableCommand(c string) bool {
	return isCommand(c) || c == "report" || c == "telemetry" || c == "app" || c == "background"
}

// sendErrorReport hands the report to the detached sender when the user opted in.
func sendErrorReport(command, kind string, code int) {
	p := supportSettings()
	if !telemetryActive(p) || unsentKinds[kind] || !reportableCommand(command) {
		return
	}
	rep := errorReport{Schema: errorReportSchema, InstallID: p.InstallID, Version: canonicalVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Command: command, Kind: kind, ExitCode: code}
	body, _ := json.Marshal(rep)
	// Claim-once by design: this process never posts. The report goes to a
	// detached copy of busboy, which checks the opt-out again and posts it
	// with a 2 s timeout, so exactly one sender owns it and the command never
	// waits for the network. If that copy can not start, nothing is sent.
	_ = spawnErrorSender(body)
}

func postReport(ctx context.Context, endpoint string, client *http.Client, body []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "busboy/"+canonicalVersion())
	if resp, err := client.Do(req); err == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
	}
}

// sendReportArg starts the hidden detached sender; the payload comes on stdin.
const sendReportArg = "--send-error-report"

// spawnErrorSender starts the detached sender in its own session and writes
// the payload to its stdin. Nothing waits for it. Tests send in-process.
var spawnErrorSender = func(body []byte) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, sendReportArg)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return startWithInput(cmd, body)
}

// startWithInput starts cmd, writes body to its stdin and doesn't wait for
// it. It is reaped if busboy is still running when it exits (the live map
// runs many commands in one process), so it never lingers as a zombie.
func startWithInput(cmd *exec.Cmd, body []byte) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, werr := in.Write(body) // a few hundred bytes: fits the pipe, never blocks
	in.Close()
	go cmd.Wait()
	return werr
}

// sendReportMain handles "busboy --send-error-report". It reports whether
// args were that.
func sendReportMain(args []string) bool {
	if len(args) != 1 || args[0] != sendReportArg {
		return false
	}
	runSendReport(os.Stdin)
	return true
}

// runSendReport is the detached sender. It sends only a payload that is
// exactly an errorReport this build would send now: the user still opted in
// (settings and environment checked again, same install id), this version,
// OS and arch, a known command and a sent kind. Anything else is dropped.
func runSendReport(r io.Reader) {
	var rep errorReport
	dec := json.NewDecoder(io.LimitReader(r, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&rep) != nil {
		return
	}
	p := supportSettings()
	if !telemetryActive(p) || rep.Schema != errorReportSchema || rep.InstallID != p.InstallID || rep.Version != canonicalVersion() ||
		rep.OS != runtime.GOOS || rep.Arch != runtime.GOARCH || !reportableCommand(rep.Command) || !knownKinds[rep.Kind] ||
		unsentKinds[rep.Kind] || rep.ExitCode < 1 || rep.ExitCode > 255 {
		return
	}
	body, _ := json.Marshal(rep)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	postReport(ctx, telemetryURL(), telemetryHTTP, body)
}

// askYesNo is ask for the 0.8.0 support questions, which are also asked in
// Spanish: y, yes, s, si and sí are yes; anything else (Enter, EOF) is no.
// The prompts that move files keep using ask.
func askYesNo(w io.Writer, q string) bool {
	fmt.Fprint(w, q)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "s", "si", "sí":
		return true
	}
	return false
}

func newInstallID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// setErrorReports saves the choice. On makes an install id if there is none;
// off removes it, so turning reports on again starts a new id.
// It writes unconditionally: an explicit bb telemetry on|off always wins.
func setErrorReports(on bool) error {
	return clean.UpdateSettings(func(m map[string]any) { applyErrorReports(m, on) })
}

func applyErrorReports(m map[string]any, on bool) {
	m["error_reports"] = on
	if on {
		if s, _ := m["install_id"].(string); !validInstallID(s) {
			m["install_id"] = newInstallID()
		}
	} else {
		delete(m, "install_id")
	}
}

// saveConsentAnswer saves the question's answer only if error_reports is
// still unset, checked in the same locked settings transaction that writes
// it. An explicit choice saved at any time before it (bb telemetry off while
// the question was open) wins; one saved after it overwrites it.
func saveConsentAnswer(on bool) (saved bool, err error) {
	err = clean.UpdateSettings(func(m map[string]any) {
		if looseBool(m["error_reports"]) != nil {
			return
		}
		applyErrorReports(m, on)
		saved = true
	})
	return saved && err == nil, err
}

// afterConsentAsk runs between the answer and saving it. Tests use it to
// land an explicit choice while the question is open.
var afterConsentAsk = func() {}

// maybeAskErrorReports asks once, on an interactive run, when the build can
// send reports and nothing turned them off. No answer (Enter, EOF) is no.
func maybeAskErrorReports(w io.Writer) {
	if telemetryURL() == "" || telemetryBlockedBy() != "" {
		return
	}
	if supportSettings().ErrorReports != nil {
		return
	}
	if clean.CheckSettings() != nil {
		return // the answer couldn't be saved: asking would repeat on every run
	}
	if !claimAsk() {
		return
	}
	if supportSettings().ErrorReports != nil { // chosen while this run waited for the prompt lock
		releaseAsk()
		return
	}
	lang := i18n.Detect("")
	fmt.Fprintln(w, i18n.T(lang, "ui.telemetry.explain", nil))
	yes := askYesNo(w, i18n.T(lang, "ui.telemetry.ask", nil)+" ")
	afterConsentAsk()
	saved, err := saveConsentAnswer(yes)
	if err != nil {
		releaseAskUnasked() // a failed save doesn't count as asked: the next run asks again
	} else {
		releaseAsk()
	}
	if err != nil {
		fmt.Fprintln(w, "busboy: "+err.Error())
		return
	}
	if !saved {
		return // the user set it explicitly (bb telemetry on|off) while the question was open
	}
	key := "ui.telemetry.answer_off"
	if yes {
		key = "ui.telemetry.answer_on"
	}
	fmt.Fprintln(w, i18n.T(lang, key, map[string]string{"cmd": prog() + " telemetry"}))
	fmt.Fprintln(w)
}

type telemetryStatus struct {
	Schema        string   `json:"schema"`
	OK            bool     `json:"ok"`
	Choice        string   `json:"choice"` // on, off, not_asked
	Sending       bool     `json:"sending"`
	EndpointBuilt bool     `json:"endpoint_configured"`
	BlockedBy     string   `json:"blocked_by,omitempty"`
	InstallID     string   `json:"install_id,omitempty"`
	Sends         []string `json:"sends"`
	LastError     string   `json:"last_error_file"`
}

func readTelemetryStatus() telemetryStatus {
	p := supportSettings()
	st := telemetryStatus{Schema: "busboy.telemetry.v1", Choice: "not_asked", EndpointBuilt: telemetryURL() != "", BlockedBy: telemetryBlockedBy(),
		Sends: []string{"version", "os", "arch", "command", "kind", "exit_code", "install_id"}, LastError: "~/.busboy/last-error.json"}
	if p.ErrorReports != nil {
		st.Choice = map[bool]string{true: "on", false: "off"}[*p.ErrorReports]
	}
	if st.Choice == "on" {
		st.InstallID = p.InstallID
	}
	st.Sending = telemetryActive(p)
	return st
}

func runTelemetry(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("telemetry", stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.telemetry.v1") {
		return 2
	}
	if !maxPositionals(fs, 1, stdout, "busboy.telemetry.v1", *asJSON) {
		return 2
	}
	sub := "status"
	if fs.NArg() > 0 {
		sub = fs.Arg(0)
	}
	fail := func(err error) int {
		failErr(err)
		if *asJSON {
			return failJSON(stdout, "busboy.telemetry.v1", err.Error(), 1) // one object
		}
		fmt.Fprintln(stderr, prog()+" telemetry: "+err.Error())
		return 1
	}
	switch sub {
	case "on", "off":
		if err := setErrorReports(sub == "on"); err != nil {
			return fail(err)
		}
	case "status":
	default:
		msg := fmt.Sprintf("unknown choice %q: use on, off or status", sub)
		return usageJSONErr(stdout, stderr, "telemetry", "busboy.telemetry.v1", *asJSON, msg, msg)
	}
	// An unreadable settings file is an error, never "not asked".
	if err := clean.CheckSettings(); err != nil {
		return fail(err)
	}
	st := readTelemetryStatus()
	st.OK = true
	if *asJSON {
		return writeJSON(stdout, st)
	}
	printTelemetryStatus(stdout, st)
	return 0
}

func printTelemetryStatus(w io.Writer, st telemetryStatus) {
	p := func(s string) { fmt.Fprintln(w, s) }
	switch st.Choice {
	case "on":
		p("Anonymous error reports: on")
	case "off":
		p("Anonymous error reports: off")
	default:
		p("Anonymous error reports: off (the default; busboy never asks)")
	}
	switch {
	case !st.EndpointBuilt:
		p("  This build has no report endpoint, so nothing is ever sent.")
	case st.BlockedBy != "":
		p("  " + st.BlockedBy + " is set, so nothing is sent while it is.")
	case st.Sending:
		p("  Sent on an error: busboy version, OS and chip, the command name (no arguments), an error kind,")
		p("  the exit code and a random install id (" + st.InstallID + "). Never paths, names, flags, sizes or error text.")
	}
	p("  The last error is always kept on this Mac only, in " + st.LastError + " (" + prog() + " report shows it).")
	if st.Choice == "on" {
		p("  Turn off: " + prog() + " telemetry off (or DO_NOT_TRACK=1)")
	} else {
		// What on would send, said before anyone turns it on.
		p("  On would send, on an error: busboy version, OS and chip, the command name (no arguments), an error kind,")
		p("  the exit code and a random install id. Never paths, names, flags, sizes or error text.")
		p("  Turn on: " + prog() + " telemetry on")
	}
}
