package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
)

// exePath is the absolute path of the running executable (symlinks
// resolved), whatever it is called: hooks and standby run exactly this
// binary.
var exePath = func() string {
	p, err := os.Executable()
	if err != nil {
		return prog()
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	return p
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hookCommand is the shell command a Claude Code hook runs. BUSBOY_HOOK=1
// makes start and done read the hook's JSON input (the session id), so two
// Claude Code sessions in one project are two busboy sessions.
func hookCommand(sub string) string {
	return "BUSBOY_HOOK=1 " + shellQuote(exePath()) + " " + sub + " --json"
}

type hookEntry struct {
	Hooks []map[string]any `json:"hooks"`
}

// hooksSnippet returns the Claude Code hooks block: SessionStart starts a
// session, SessionEnd closes it. Stop fires after every reply, so busboy
// runs nothing on it.
func hooksSnippet() map[string]any {
	mk := func(sub string) []hookEntry {
		return []hookEntry{{Hooks: []map[string]any{{"type": "command", "command": hookCommand(sub), "timeout": 120}}}}
	}
	return map[string]any{"hooks": map[string]any{"SessionStart": mk("start"), "SessionEnd": mk("done")}}
}

// installArgs reads "<cmd> install [--apply]". It returns code -1 to go on,
// or the exit code: 0 after printing help, 2 for a usage mistake.
func installArgs(cmd string, args []string, stdout, stderr io.Writer) (apply bool, code int) {
	if wantsHelp(args) {
		printCmdHelp(stdout, cmd)
		return false, 0
	}
	if len(args) == 1 && args[0] == helpProbeArg {
		return false, 0 // "bb hooks --help": no mistake on the line
	}
	if len(args) == 0 {
		return false, usageErr(stderr, cmd, "use "+prog()+" "+cmd+" install [--apply]")
	}
	if args[0] != "install" {
		return false, usageErr(stderr, cmd, fmt.Sprintf("unknown choice %q: use install", args[0]))
	}
	fs := newFlags(cmd+" install", stderr)
	ap := fs.Bool("apply", false, "write the file instead of printing it")
	if !parseCmd(fs, args[1:], stdout, "") {
		return false, 2
	}
	if !noPositionals(fs, stdout, "", false) {
		return false, 2
	}
	return *ap, -1
}

// busboyHookCmd matches exactly the lifecycle commands busboy writes (this
// version and older ones): an optional BUSBOY_HOOK=1, a bb or busboy
// executable (bare, a path, or a single-quoted path), then "start --json"
// or "done --json" and nothing else.
var busboyHookCmd = regexp.MustCompile(`^(?:BUSBOY_HOOK=1 )?(?:'((?:[^']|'\\'')*)'|([^\s']+)) (?:start|done) --json$`)

// isBusboyHookCommand reports whether a hook command string is one busboy
// wrote, and nothing else: an unrelated command that merely
// mentions busboy, BUSBOY_HOOK=1 or its path is never matched.
func isBusboyHookCommand(cmd string) bool {
	m := busboyHookCmd.FindStringSubmatch(strings.TrimSpace(cmd))
	if m == nil {
		return false
	}
	exe := m[2]
	if m[1] != "" {
		exe = strings.ReplaceAll(m[1], `'\''`, `'`)
	}
	base := filepath.Base(exe)
	return base == "bb" || base == "busboy" || exe == exePath()
}

// isBusboyHook reports whether a hook entry list item is one of busboy's own
// lifecycle commands ({"type": "command", "command": ...}).
func isBusboyHook(entry any) bool {
	m, ok := entry.(map[string]any)
	if !ok {
		return false
	}
	cmd, ok := m["command"].(string)
	return ok && isBusboyHookCommand(cmd)
}

// withoutBusboy removes busboy's own hook commands from a Claude Code hook
// list. An entry is {"matcher": ..., "hooks": [commands]}: only busboy's
// commands are taken out of it, and the entry goes only when nothing else
// is left, so an unrelated command sharing busboy's entry is kept.
func withoutBusboy(list []any) []any {
	var keep []any
	for _, e := range list {
		m, ok := e.(map[string]any)
		cmds, isList := m["hooks"].([]any)
		if !ok || !isList {
			if !isBusboyHook(e) {
				keep = append(keep, e)
			}
			continue
		}
		var rest []any
		for _, c := range cmds {
			if !isBusboyHook(c) {
				rest = append(rest, c)
			}
		}
		if len(rest) == len(cmds) {
			keep = append(keep, e)
			continue
		}
		if len(rest) == 0 {
			continue
		}
		cp := map[string]any{}
		for k, v := range m {
			cp[k] = v
		}
		cp["hooks"] = rest
		keep = append(keep, cp)
	}
	return keep
}

// claudeSettingsPath is ~/.claude/settings.json.
func claudeSettingsPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

func runHooks(args []string, stdout, stderr io.Writer) int {
	apply, code := installArgs("hooks", args, stdout, stderr)
	if code >= 0 {
		return code
	}
	snip := hooksSnippet()
	b, _ := json.MarshalIndent(snip, "", "  ")
	path := claudeSettingsPath()
	if !apply {
		fmt.Fprintf(stdout, "Add this to %s (merge it with what's there), or run %s hooks install --apply:\n\n%s\n", shortHome(path), prog(), b)
		fmt.Fprintln(stdout, "\nSessionStart runs "+prog()+" start; SessionEnd runs "+prog()+" done. Nothing runs after each reply (Stop).")
		fmt.Fprintln(stdout, "If an older busboy added a Stop hook that runs "+prog()+" done, remove that command when you merge (--apply removes it for you).")
		return 0
	}
	fail := func(msg string) int {
		fmt.Fprintln(stderr, prog()+" hooks: "+msg)
		return 1
	}
	var result string
	err := clean.WithStateLock(func() error {
		var err error
		result, err = applyHooks(path, snip["hooks"].(map[string]any))
		return err
	})
	if err != nil {
		failErr(err)
		return fail(err.Error())
	}
	fmt.Fprintln(stdout, result)
	return 0
}

// applyHooks merges the busboy hooks into the Claude Code settings file: only a missing file counts as empty; a file that is not one JSON
// object is left untouched; a backup is written first; the new file is
// written to a temp file and renamed over the original; unrelated keys stay.
func applyHooks(path string, want map[string]any) (string, error) {
	target := path
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		r, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", fmt.Errorf("%s is a symlink busboy can't follow: %w", shortHome(path), err)
		}
		target = r
	}
	data, err := os.ReadFile(target)
	existed := true
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); errors.Is(lerr, fs.ErrNotExist) {
			existed, err = false, nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("can't read %s: %w; not changing it", shortHome(path), err)
	}
	cur := map[string]any{}
	if existed {
		var v any
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil || dec.Decode(new(any)) != io.EOF {
			return "", fmt.Errorf("%s isn't valid JSON; not changing it", shortHome(path))
		}
		m, ok := v.(map[string]any)
		if !ok || m == nil {
			return "", fmt.Errorf("%s isn't a JSON object (it is %s); not changing it", shortHome(path), jsonKind(v))
		}
		cur = m
	}
	hooks := map[string]any{}
	if h, ok := cur["hooks"]; ok && h != nil {
		hm, ok := h.(map[string]any)
		if !ok {
			return "", fmt.Errorf("%s has a \"hooks\" value that isn't an object; not changing it", shortHome(path))
		}
		hooks = hm
	}
	// Older busboy versions ran done on Stop (after every reply): removed.
	// Only busboy's own commands go; anything else in the same entry stays.
	if list, ok := hooks["Stop"].([]any); ok {
		keep := withoutBusboy(list)
		if len(keep) == 0 {
			delete(hooks, "Stop")
		} else {
			hooks["Stop"] = keep
		}
	}
	for ev, entries := range want {
		var list []any
		if v, ok := hooks[ev]; ok && v != nil {
			l, ok := v.([]any)
			if !ok {
				return "", fmt.Errorf("%s has a %q hook list that isn't a list; not changing it", shortHome(path), ev)
			}
			list = l
		}
		keep := withoutBusboy(list) // replace an older busboy hook with this one
		add, _ := json.Marshal(entries)
		var addAny []any
		_ = json.Unmarshal(add, &addAny)
		hooks[ev] = append(keep, addAny...)
	}
	cur["hooks"] = hooks
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if existed {
		if err := core.WriteFileAtomic(path+".busboy-backup", data, 0o600); err != nil {
			return "", fmt.Errorf("can't write the backup %s: %w; not changing %s", shortHome(path+".busboy-backup"), err, shortHome(path))
		}
	}
	out, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return "", err
	}
	perm := os.FileMode(0o600)
	if fi, err := os.Stat(target); err == nil {
		perm = fi.Mode().Perm()
	}
	if err := core.WriteFileAtomic(target, append(out, '\n'), perm); err != nil {
		return "", fmt.Errorf("can't write %s: %w", shortHome(path), err)
	}
	msg := "Hooks written to " + shortHome(path) + " (SessionStart: start, SessionEnd: done)."
	if existed {
		msg += " Backup: " + shortHome(path+".busboy-backup")
	}
	return msg, nil
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case []any:
		return "a list"
	case string:
		return "a string"
	case json.Number, float64:
		return "a number"
	case bool:
		return "true or false"
	}
	return "not an object"
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func standbyPlist() string {
	home, _ := os.UserHomeDir()
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.busboy.check</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEscape(exePath()) + `</string>
    <string>check</string>
    <string>--quiet</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict><key>HOME</key><string>` + xmlEscape(home) + `</string></dict>
  <key>StartInterval</key><integer>3600</integer>
  <key>RunAtLoad</key><false/>
</dict>
</plist>
`
}

func standbyPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", "com.busboy.check.plist")
}

func runStandby(args []string, stdout, stderr io.Writer) int {
	apply, code := installArgs("standby", args, stdout, stderr)
	if code >= 0 {
		return code
	}
	path := standbyPath()
	plist := standbyPlist()
	if !apply {
		fmt.Fprintf(stdout, "Hourly low-space warning (it never scans for leftovers, moves or deletes). Save this as %s, or run %s standby install --apply:\n\n%s\nLoad it with: launchctl load %s\n", shortHome(path), prog(), plist, shortHome(path))
		return 0
	}
	// Temp file, then an exclusive publish: a failed write leaves no partial
	// plist, and an existing one is never replaced.
	if err := core.PublishFile(path, []byte(plist), 0o644, false); err != nil {
		failErr(err)
		fmt.Fprintln(stderr, prog()+" standby: "+err.Error())
		return 1
	}
	fmt.Fprintln(stdout, "Wrote "+shortHome(path)+". Load it with: launchctl load "+shortHome(path))
	return 0
}
