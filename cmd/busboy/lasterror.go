package main

// The local last-error record (~/.busboy/last-error.json) and what bb report,
// MCP report_issue and the anonymous error reports may take from it.
//
// Allowlist, not redaction: the record holds only fields busboy defines (the
// command name, busboy's own flag names, an error kind from failkind.go, the
// exit code, counts, and for a panic the stack's function names and file
// base names). No argument value, path, name or error text is ever stored,
// so none can flow into a report. Reading it back checks every field again,
// so an older or edited file can't add free text either: stack frames are
// rebuilt by this binary from saved program counters (see panicStack), never
// read from the file.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

const lastErrorSchema = "busboy.last-error.v2"

// lastError is ~/.busboy/last-error.json. It stays on this Mac; bb report
// shows it, field by field, only when the user runs bb report.
type lastError struct {
	Schema       string       `json:"schema,omitempty"`
	Time         time.Time    `json:"time"`
	Version      string       `json:"version"`
	OS           string       `json:"os,omitempty"`
	Arch         string       `json:"arch,omitempty"`
	Command      string       `json:"command"`
	Flags        []string     `json:"flags,omitempty"`           // busboy's own flag names, never values
	UnknownFlags int          `json:"unknown_flags,omitempty"`   // flags busboy doesn't define: counted, not named
	Positional   int          `json:"positional_args,omitempty"` // how many other arguments: counted, never shown
	ExitCode     int          `json:"exit_code"`
	Kind         string       `json:"kind"`
	Stack        []stackFrame `json:"stack,omitempty"`        // a panic's frames (rebuilt by this binary when read back)
	StackFrames  int          `json:"stack_frames,omitempty"` // how many frames were recorded
	// Saved in the file only, never shown: the frames' program counters
	// (relative to pcAnchor) and the hash of the binary that saved them.
	StackPCs    []int64 `json:"stack_pcs,omitempty"`
	StackBinary string  `json:"stack_binary,omitempty"`
}

// stackFrame is one frame of a panic: the function name and the file's base
// name. No directories, arguments, pointers or offsets.
type stackFrame struct {
	Func string `json:"func"`
	File string `json:"file"`
	Line int    `json:"line"`
}

func lastErrorPath() string { return filepath.Join(clean.Dir(), "last-error.json") }

// failureRecords counts recorded failures (tests check a panic is recorded once).
var failureRecords atomic.Int32

// recordFailure writes the local record (always, when recording is on) and
// hands the anonymous report to telemetry (only when the user opted in).
func recordFailure(name string, args []string, code int, kind string) {
	recordFailureStack(name, args, code, kind, nil, nil)
}

func recordFailureStack(name string, args []string, code int, kind string, stack []stackFrame, pcs []int64) {
	if !recordErrors || name == "unknown" {
		return
	}
	failureRecords.Add(1)
	flags, unknown, positional := flagNames(args)
	le := lastError{Schema: lastErrorSchema, Time: time.Now().UTC().Truncate(time.Second), Version: canonicalVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Command: name, Flags: flags, UnknownFlags: unknown, Positional: positional, ExitCode: code, Kind: kind, Stack: stack, StackFrames: len(stack)}
	if len(pcs) > 0 {
		le.StackPCs, le.StackBinary = pcs, binaryID()
	}
	b, _ := json.MarshalIndent(le, "", "  ")
	if os.MkdirAll(clean.Dir(), 0o700) == nil {
		_ = core.WriteFileAtomic(lastErrorPath(), append(b, '\n'), 0o600) // 0600, whatever the umask
	}
	sendErrorReport(name, kind, code)
}

// readLastError reads the record back through the allowlist: every field is
// checked, anything busboy didn't define is dropped. nil when there is none.
func readLastError() *lastError {
	b, err := os.ReadFile(lastErrorPath())
	if err != nil {
		return nil
	}
	var raw lastError
	if json.Unmarshal(b, &raw) != nil || raw.Command == "" {
		return nil
	}
	le := &lastError{Schema: lastErrorSchema, Time: raw.Time.UTC().Truncate(time.Second), Version: safeVersion(raw.Version),
		Command: knownCommandName(raw.Command), ExitCode: raw.ExitCode, Kind: raw.Kind,
		UnknownFlags: max(raw.UnknownFlags, 0), Positional: max(raw.Positional, 0)}
	if !knownKinds[le.Kind] {
		le.Kind = kindOther
	}
	if raw.OS == runtime.GOOS && raw.Arch == runtime.GOARCH {
		le.OS, le.Arch = raw.OS, raw.Arch
	}
	seen := map[string]bool{}
	for _, f := range raw.Flags {
		n := strings.TrimLeft(f, "-")
		if knownFlagNames()[n] && !seen[n] {
			seen[n] = true
			le.Flags = append(le.Flags, "--"+n)
		} else if !knownFlagNames()[n] {
			le.UnknownFlags++
		}
	}
	// The saved names are never used: frames are rebuilt from the saved
	// counters by this binary, only when it is the one that saved them.
	// Otherwise only how many there were is kept.
	le.Stack = rebuildFrames(raw.StackPCs, raw.StackBinary)
	le.StackFrames = min(max(raw.StackFrames, len(raw.Stack), len(le.Stack), 0), maxFrames)
	return le
}

// knownCommandName is name if it is one of busboy's commands (or a place a
// failure is recorded from: the app, a background goroutine); else unknown.
func knownCommandName(name string) string {
	if isCommand(name) || name == "report" || name == "telemetry" || name == "app" || name == "background" {
		return name
	}
	return "unknown"
}

// safeVersion is v when it is strictly shaped like a busboy version (help.go); else unknown.
func safeVersion(v string) string { return sharedVersion(v) }

// knownFlagNames is every flag name busboy defines (without dashes).
var knownFlagNames = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields("all batch budget by-type category check config default depth dry-run expired fetch frame html " +
		"include-names include-review json keep-open keys lang limit list markdown no-open no-redact no-scan older open out " +
		"override-protection png price-per-gb print project quick quiet reinstall-ok roots rows scan tier time timeout yes no-ui " +
		"version help h v app-frame") {
		m[f] = true
	}
	for _, d := range cmdHelp {
		for _, f := range d.flags {
			for _, tok := range strings.Fields(strings.NewReplacer(",", " ", "|", " ", "[", " ", "]", " ").Replace(f[0])) {
				if n, _, _ := strings.Cut(strings.TrimLeft(tok, "-"), "="); strings.HasPrefix(tok, "-") && n != "" {
					m[n] = true
				}
			}
		}
	}
	return m
})

// takesValue are the flags whose value is the next argument.
var takesValue = map[string]bool{"category": true, "tier": true, "by-type": true, "limit": true, "out": true, "depth": true, "rows": true,
	"frame": true, "time": true, "timeout": true, "keep": true, "price-per-gb": true, "keys": true, "png": true, "html": true, "batch": true,
	"project": true, "roots": true, "config": true, "lang": true, "budget": true, "older": true}

// flagNames takes from a command line only busboy's own flag names; other
// flags and every other argument are counted. Values are never kept. A "--"
// ends the flags: it and everything after it count as arguments.
func flagNames(args []string) (flags []string, unknown, positional int) {
	a := cmdArgs(args)
	if len(a) > 0 && !strings.HasPrefix(a[0], "-") {
		a = a[1:] // the command
	}
	seen := map[string]bool{}
	for i := 0; i < len(a); i++ {
		s := a[i]
		if s == "--" {
			positional += len(a) - i - 1
			break
		}
		if !strings.HasPrefix(s, "-") || len(s) < 2 {
			positional++
			continue
		}
		n, _, eq := strings.Cut(strings.TrimLeft(s, "-"), "=")
		if !knownFlagNames()[n] {
			unknown++
			continue
		}
		if !seen[n] {
			seen[n] = true
			flags = append(flags, "--"+n)
		}
		if !eq && takesValue[n] && i+1 < len(a) {
			i++ // its value: never kept
		}
	}
	return flags, unknown, positional
}

// ---------- panics ----------

// maxFrames bounds a recorded stack; maxPCs bounds the program counters kept.
const (
	maxFrames = 24
	maxPCs    = 64
)

// A panic's stack is saved twice in last-error.json: as names (func, file,
// line) for the person reading the file, and as program counters relative
// to a fixed function of this binary, with a hash of the binary. Reading the
// record back (bb report, MCP) never uses the saved names: the frames are
// rebuilt from the counters by the running binary itself, and only when it
// is the very binary that saved them. So every name in a report is a symbol
// this binary contains; a hand-written or older record contributes only a
// frame count.

// pcAnchor is the fixed function program counters are saved relative to
// (address space randomization moves the whole binary, not its layout).
func pcAnchor() {}

func anchorPC() uintptr { return reflect.ValueOf(pcAnchor).Pointer() }

// binaryID identifies this exact executable: a hash of its bytes ("" if it
// can't be read, and then no frame is ever rebuilt).
var binaryID = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
})

// panicPCs is the panicking goroutine's stack below runtime.gopanic, called
// from a deferred recover.
func panicPCs() []uintptr {
	pcs := make([]uintptr, 128)
	pcs = pcs[:runtime.Callers(1, pcs)]
	start := 0
	for i, pc := range pcs {
		if f, _ := runtime.CallersFrames([]uintptr{pc}).Next(); f.Function == "runtime.gopanic" {
			start = i + 1
		}
	}
	pcs = pcs[start:]
	return pcs[:min(len(pcs), maxPCs)]
}

// framesOf turns program counters of this binary into frames: function
// names and file base names, busboy's, the standard library's or its
// dependencies' only.
func framesOf(pcs []uintptr) []stackFrame {
	var out []stackFrame
	if len(pcs) == 0 {
		return nil
	}
	frames := runtime.CallersFrames(pcs)
	for {
		f, more := frames.Next()
		if f.Function != "" && !(len(out) == 0 && strings.HasPrefix(f.Function, "runtime.")) { // skip sigpanic, panicmem…
			if fr, ok := safeFrame(stackFrame{Func: f.Function, File: filepath.Base(f.File), Line: f.Line}); ok {
				out = append(out, fr)
			}
		}
		if !more || len(out) == maxFrames {
			return out
		}
	}
}

// panicStack is the panic's frames and their saved form (offsets from the
// anchor).
func panicStack() ([]stackFrame, []int64) {
	pcs := panicPCs()
	base := int64(anchorPC())
	offs := make([]int64, len(pcs))
	for i, pc := range pcs {
		offs[i] = int64(pc) - base
	}
	return framesOf(pcs), offs
}

// rebuildFrames is the saved stack as this binary reads it: nil unless the
// record was written by this exact binary; a counter that isn't inside one
// of its functions is dropped.
func rebuildFrames(offs []int64, bin string) []stackFrame {
	if bin == "" || bin != binaryID() || len(offs) == 0 {
		return nil
	}
	base := int64(anchorPC())
	var pcs []uintptr
	for _, o := range offs[:min(len(offs), maxPCs)] {
		pc := base + o
		if pc <= 0 || runtime.FuncForPC(uintptr(pc)) == nil {
			continue
		}
		pcs = append(pcs, uintptr(pc))
	}
	return framesOf(pcs)
}

var (
	frameFunc = regexp.MustCompile(`^[A-Za-z0-9_./*()\[\]-]{1,200}$`)
	frameFile = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}\.go$`)
)

// stdTop are the Go standard library's top-level packages.
var stdTop = map[string]bool{}

func init() {
	for _, p := range strings.Fields("archive bufio bytes cmp compress container context crypto database debug embed encoding errors expvar " +
		"flag fmt go hash html image index internal io iter log maps math mime net os path plugin reflect regexp runtime slices sort " +
		"strconv strings sync syscall testing text time unicode unique unsafe weak vendor") {
		stdTop[p] = true
	}
}

// modulePaths are busboy's module and its dependencies, from the build.
var modulePaths = sync.OnceValue(func() []string {
	out := []string{"github.com/burgoa-labs/busboy"}
	if bi, ok := debug.ReadBuildInfo(); ok {
		out = append(out, bi.Main.Path)
		for _, d := range bi.Deps {
			out = append(out, d.Path)
		}
	}
	return out
})

// safeFrame keeps a frame only when its function belongs to busboy, the Go
// standard library or one of busboy's dependencies, and its file is a bare
// .go base name.
func safeFrame(f stackFrame) (stackFrame, bool) {
	if !frameFunc.MatchString(f.Func) {
		return stackFrame{}, false
	}
	if f.File != "" && f.File != "?" && !frameFile.MatchString(f.File) {
		return stackFrame{}, false
	}
	if f.File == "" {
		f.File = "?"
	}
	if f.Line < 0 || f.Line > 1_000_000 {
		f.Line = 0
	}
	slash := strings.LastIndex(f.Func, "/")
	dot := strings.Index(f.Func[slash+1:], ".")
	if dot < 0 {
		return stackFrame{}, false
	}
	pkg := f.Func[:slash+1+dot]
	top, _, _ := strings.Cut(pkg, "/")
	switch {
	case pkg == "main", stdTop[top] && !strings.Contains(top, "."):
		return f, true
	}
	for _, m := range modulePaths() {
		if m != "" && (pkg == m || strings.HasPrefix(pkg, m+"/")) {
			return f, true
		}
	}
	return stackFrame{}, false
}

// recordedPanic is a panic value that has been recorded. Each panic has one
// recording boundary: the first recover that sees it records it and raises
// it again wrapped in this, so the next boundary (a command the app runs
// passes run's recover, then its goroutine's) knows and only raises it
// again. Nothing is compared, so a NaN panic is recorded once and two
// separate panics with equal values are both recorded. The outermost
// boundary of a goroutine (recordGoroutinePanic, and main's) unwraps it, so
// the crash shows the original value; its message (Error) is the original's
// too, should anything print it on the way.
type recordedPanic struct{ v any }

func (r *recordedPanic) Error() string { return fmt.Sprint(r.v) }
func (r *recordedPanic) Unwrap() error { e, _ := r.v.(error); return e }

// unwrapPanic is the original value of a recorded panic.
func unwrapPanic(p any) any {
	if r, ok := p.(*recordedPanic); ok {
		return r.v
	}
	return p
}

// recordPanic records p unless a boundary already did, and returns the value
// to raise again (always marked recorded). It never replaces the panic: a
// failure while recording is dropped, and nothing waits for an error report
// (a detached copy of busboy sends it).
func recordPanic(name string, args []string, p any) (raise any) {
	if r, ok := p.(*recordedPanic); ok {
		return r
	}
	raise = &recordedPanic{v: p}
	defer func() { _ = recover() }()
	if name == "" {
		name = "app"
	}
	frames, pcs := panicStack()
	recordFailureStack(name, args, 2, kindPanic, frames, pcs)
	return raise
}

// recordGoroutinePanic records a panic at the top of a goroutine, then
// raises the original value again so the crash is exactly what it was.
func recordGoroutinePanic() {
	if p := recover(); p != nil {
		panic(unwrapPanic(recordPanic("background", nil, p)))
	}
}
