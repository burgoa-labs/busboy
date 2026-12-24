package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/session"
)

// partialScans makes every scan in this test run out of time: the report is
// incomplete.
func partialScans(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	scanCtx = ctx
	t.Cleanup(func() { scanCtx = context.Background() })
}

// asHook runs the next commands as a Claude Code hook for session id, as the
// hook command bb hooks writes does.
func asHook(t *testing.T, id, cwd string) {
	t.Helper()
	old := hookSession
	hookSession = func() (string, string, error) { return id, cwd, nil }
	t.Cleanup(func() { hookSession = old })
}

type doneOut struct {
	OK      bool   `json:"ok"`
	Open    bool   `json:"session_open"`
	Note    string `json:"note"`
	ID      string `json:"id"`
	Partial bool   `json:"partial"`
	Review  string `json:"review"`
	Changes []struct {
		Path      string `json:"path"`
		Protected bool   `json:"protected"`
	} `json:"changes"`
	Safe []struct {
		Path string `json:"path"`
	} `json:"safe_to_clear"`
}

func parseDone(t *testing.T, out string) doneOut {
	t.Helper()
	var d doneOut
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("done json: %v\n%s", err, out)
	}
	return d
}

// SessionStart runs start, SessionEnd runs done, and
// nothing runs on Stop. The command is the running executable's absolute
// path, quoted for the shell.
func TestHooksUseSessionEndNotStop(t *testing.T) {
	optOutFixture(t)
	code, out, e := bb(t, "hooks", "install")
	if code != 0 {
		t.Fatalf("hooks install: %d %s %s", code, out, e)
	}
	exe := exePath()
	if !filepath.IsAbs(exe) {
		t.Fatalf("executable path not absolute: %q", exe)
	}
	q := shellQuote(exe)
	if !strings.Contains(out, `"SessionEnd"`) || !strings.Contains(out, `"SessionStart"`) || strings.Contains(out, `"Stop"`) {
		t.Fatalf("snippet events:\n%s", out)
	}
	for _, sub := range []string{"start --json", "done --json"} {
		want, _ := json.Marshal("BUSBOY_HOOK=1 " + q + " " + sub)
		if !strings.Contains(out, string(want)) {
			t.Fatalf("snippet lacks %s:\n%s", want, out)
		}
	}
	if shellQuote("/a b/it's/bb") != `'/a b/it'\''s/bb'` {
		t.Fatalf("shell quoting: %s", shellQuote("/a b/it's/bb"))
	}
}

// --apply reads strictly, refuses null and non-objects, writes a
// backup first, preserves other keys and replaces an older busboy Stop hook.
func TestHooksApplyRules(t *testing.T) {
	f := optOutFixture(t)
	path := filepath.Join(f.Home, ".claude", "settings.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	for _, bad := range []string{"null", "[1]", "3", `"x"`, "{", `{"hooks": []}`, `{} {}`} {
		os.WriteFile(path, []byte(bad), 0o644)
		code, out, e := bb(t, "hooks", "install", "--apply")
		got, _ := os.ReadFile(path)
		if code != 1 || string(got) != bad {
			t.Fatalf("%s: exit %d, file now %q (%s %s)", bad, code, got, out, e)
		}
		if _, err := os.Stat(path + ".busboy-backup"); err == nil {
			t.Fatalf("%s: a backup was written for a file left alone", bad)
		}
	}
	// An unreadable file is not "absent".
	if os.Geteuid() != 0 {
		os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o644)
		os.Chmod(path, 0o000)
		if code, _, _ := bb(t, "hooks", "install", "--apply"); code != 1 {
			t.Fatalf("unreadable settings: exit %d", code)
		}
		os.Chmod(path, 0o644)
		if b, _ := os.ReadFile(path); string(b) != `{"theme":"dark"}` {
			t.Fatalf("unreadable settings changed: %s", b)
		}
	}
	// The backup can't be written: stop, file untouched.
	orig := `{"theme":"dark","hooks":{"Stop":[{"hooks":[{"type":"command","command":"/usr/local/bin/bb done --json"}]},{"hooks":[{"type":"command","command":"say hi"}]}]}}`
	os.WriteFile(path, []byte(orig), 0o644)
	os.MkdirAll(path+".busboy-backup/x", 0o755)
	if code, _, _ := bb(t, "hooks", "install", "--apply"); code != 1 {
		t.Fatalf("backup failure: exit %d", code)
	}
	if b, _ := os.ReadFile(path); string(b) != orig {
		t.Fatalf("settings changed after the backup failed: %s", b)
	}
	os.RemoveAll(path + ".busboy-backup")
	for i := 0; i < 2; i++ { // twice: still one busboy entry per event
		if code, out, e := bb(t, "hooks", "install", "--apply"); code != 0 {
			t.Fatalf("apply: %d %s %s", code, out, e)
		}
	}
	if b, _ := os.ReadFile(path + ".busboy-backup"); len(b) == 0 {
		t.Fatal("no backup")
	}
	var got map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["theme"] != "dark" {
		t.Fatalf("unrelated key lost: %s", b)
	}
	hooks := got["hooks"].(map[string]any)
	stop, _ := json.Marshal(hooks["Stop"])
	if strings.Contains(string(stop), "done --json") || !strings.Contains(string(stop), "say hi") {
		t.Fatalf("Stop hooks: %s", stop)
	}
	for _, ev := range []string{"SessionStart", "SessionEnd"} {
		list := hooks[ev].([]any)
		if len(list) != 1 {
			t.Fatalf("%s has %d entries: %s", ev, len(list), b)
		}
	}
	// A busboy command sharing an entry with an unrelated command: only
	// busboy's command goes, in Stop and in SessionStart/SessionEnd.
	os.Remove(path + ".busboy-backup")
	mixed := `{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"command","command":"/usr/local/bin/bb done --json"},{"type":"command","command":"say stop"}]}],` +
		`"SessionEnd":[{"hooks":[{"type":"command","command":"BUSBOY_HOOK=1 /usr/local/bin/bb done --json"},{"type":"command","command":"say end"}]}]}}`
	os.WriteFile(path, []byte(mixed), 0o644)
	if code, out, e := bb(t, "hooks", "install", "--apply"); code != 0 {
		t.Fatalf("mixed apply: %d %s %s", code, out, e)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "say stop") || !strings.Contains(string(b), "say end") || strings.Contains(string(b), "/usr/local/bin/bb done") {
		t.Fatalf("mixed entries: %s", b)
	}
	if !strings.Contains(string(b), `"matcher": "*"`) {
		t.Fatalf("the kept entry lost its matcher: %s", b)
	}
	// Missing file: created.
	os.Remove(path)
	if code, _, _ := bb(t, "hooks", "install", "--apply"); code != 0 {
		t.Fatalf("missing settings: exit %d", code)
	}
}

// Two Claude Code sessions in one project are two busboy
// sessions. Ending one leaves the project protected by the other; done
// leaves out only its own session's protection.
func TestTwoHookSessionsOneProject(t *testing.T) {
	v := sessionFixture(t)
	ageProject(t, v.project)
	asHook(t, "aaa-111", v.project)
	if code, out, e := bb(t, "start", "--json"); code != 0 {
		t.Fatalf("start A: %d %s %s", code, out, e)
	}
	asHook(t, "bbb-222", v.project)
	if code, out, e := bb(t, "start", "--json"); code != 0 {
		t.Fatalf("start B: %d %s %s", code, out, e)
	}
	if n := len(session.List()); n != 2 {
		t.Fatalf("%d sessions, want 2", n)
	}
	projectArtifact(t, v.project, 150000)
	ageProject(t, v.project)
	asHook(t, "aaa-111", v.project)
	code, out, e := bb(t, "done", "--json")
	if code != 0 {
		t.Fatalf("done A: %d %s %s", code, out, e)
	}
	d := parseDone(t, out)
	if d.Open || d.ID != session.IDFor("aaa-111") || len(d.Safe) != 0 || len(d.Changes) != 1 || !d.Changes[0].Protected {
		t.Fatalf("done A should show the build output protected by session B:\n%s", out)
	}
	if tier, _ := reviewTier(t, "app/node_modules/.cache"); tier != "protected" {
		t.Fatalf("project unprotected while session B is open: %s", tier)
	}
	// A second SessionEnd for A is harmless.
	if code, out, _ := bb(t, "done", "--json"); code != 0 || parseDone(t, out).Open {
		t.Fatalf("repeated done A: %d %s", code, out)
	}
	asHook(t, "bbb-222", v.project)
	code, out, e = bb(t, "done", "--json")
	d = parseDone(t, out)
	if code != 0 || d.Open || len(d.Safe) != 1 {
		t.Fatalf("done B should suggest the build output (no other session open): %d %s %s", code, out, e)
	}
	if tier, _ := reviewTier(t, "app/node_modules/.cache"); tier == "protected" {
		t.Fatal("project still protected after both sessions ended")
	}
}

// done closes only the record it read. A newer start that replaced it
// stays open, and done says so.
func TestDoneLeavesReplacingSession(t *testing.T) {
	v := sessionFixture(t)
	asHook(t, "same-id", v.project)
	if code, out, e := bb(t, "start", "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, e)
	}
	id := session.IDFor("same-id")
	withAfterPlan(t, func() {
		s, _ := session.Get(id)
		s.Started = s.Started.Add(time.Minute)
		if err := session.Save(s); err != nil {
			t.Error(err)
		}
	})
	code, out, e := bb(t, "done", "--json")
	d := parseDone(t, out)
	if code != 0 || !d.Open || !strings.Contains(d.Note, "replaced") {
		t.Fatalf("done: %d %s %s", code, out, e)
	}
	if _, ok := session.Get(id); !ok {
		t.Fatal("the replacing session was closed")
	}
	// --keep-open leaves it open.
	afterPlanHook = nil
	if code, out, _ := bb(t, "done", "--keep-open", "--json"); code != 0 || !parseDone(t, out).Open {
		t.Fatalf("--keep-open: %d %s", code, out)
	}
	if _, ok := session.Get(id); !ok {
		t.Fatal("--keep-open closed the session")
	}
}

// No open session is exit 0 in text and JSON; a --project
// with no session while another is open is exit 1 in both.
func TestDoneWithoutSession(t *testing.T) {
	v := sessionFixture(t)
	code, out, e := bb(t, "done")
	if code != 0 || !strings.Contains(out, "No open session") {
		t.Fatalf("done text: %d %s %s", code, out, e)
	}
	code, out, _ = bb(t, "done", "--json")
	if d := parseDone(t, out); code != 0 || d.Open || !d.OK || d.Note != "no open session" {
		t.Fatalf("done json: %d %s", code, out)
	}
	code, out, _ = bb(t, "check", "--json")
	if code != 0 || !strings.Contains(out, `"session_open": false`) {
		t.Fatalf("check without session: %d %s", code, out)
	}
	if code, out, e := bb(t, "start", "--project", v.project, "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, e)
	}
	other := filepath.Join(v.f.Home, "code")
	if code, _, e := bb(t, "done", "--project", other); code != 1 || !strings.Contains(e, "no open session for") {
		t.Fatalf("done other project text: %d %s", code, e)
	}
	code, out, _ = bb(t, "done", "--project", other, "--json")
	if code != 1 || !strings.Contains(out, `"ok": false`) {
		t.Fatalf("done other project json: %d %s", code, out)
	}
	if code, _, _ := bb(t, "check", "--project", other, "--json"); code != 1 {
		t.Fatalf("check other project: %d", code)
	}
	if len(session.List()) != 1 {
		t.Fatal("a refused done closed a session")
	}
}

// A partial scan saves no baseline at start, never
// says "Nothing new" in check, and keeps the session open in done; all exit 1.
func TestPartialScanSessions(t *testing.T) {
	v := sessionFixture(t)
	if code, out, e := bb(t, "start", "--project", v.project, "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, e)
	}
	partialScans(t)
	code, out, _ := bb(t, "check", "--project", v.project)
	if code != 1 || strings.Contains(out, "Nothing new") {
		t.Fatalf("partial check: %d %s", code, out)
	}
	code, out, _ = bb(t, "done", "--project", v.project, "--json")
	d := parseDone(t, out)
	if code != 1 || !d.Partial || !d.Open || d.OK || d.Review != "" {
		t.Fatalf("partial done: %d %s", code, out)
	}
	if len(session.List()) != 1 {
		t.Fatal("a partial done closed the session")
	}
	code, out, _ = bb(t, "done", "--project", v.project)
	if code != 1 || len(session.List()) != 1 {
		t.Fatalf("partial done text: %d %s", code, out)
	}
	ss := session.List()
	session.Close(ss[0])
	code, out, _ = bb(t, "start", "--project", v.project, "--json")
	if code != 1 || len(session.List()) != 0 {
		t.Fatalf("partial start saved a session: %d %s", code, out)
	}
}

// start saves the --config path it used; check and done compare
// with that config, not the default.
func TestStartSavesConfigPath(t *testing.T) {
	v := sessionFixture(t)
	cfg := filepath.Join(v.f.Home, "my.yaml")
	os.WriteFile(cfg, []byte("version: 1\nworktree_roots: ['~/none']\ncategories: []\n"), 0o644)
	if code, out, e := bb(t, "start", "--project", v.project, "--config", cfg, "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, e)
	}
	ss := session.List()
	if len(ss) != 1 || ss[0].Config != cfg || ss[0].ID == "" {
		t.Fatalf("saved session: %+v", ss)
	}
	projectArtifact(t, v.project, 150000)
	ageProject(t, v.project)
	code, out, _ := bb(t, "done", "--project", v.project, "--json")
	if d := parseDone(t, out); code != 0 || len(d.Changes) != 0 {
		t.Fatalf("done used another config than start's (no categories): %d %s", code, out)
	}
}

// check --quiet --json prints one JSON object and never notifies.
func TestCheckQuietJSONNeverNotifies(t *testing.T) {
	f := optOutFixture(t)
	f.Write(f.Home, ".busboy/settings.json", `{"low_space_gb": 1000000}`)
	posted := 0
	old := notify
	notify = func(string) { posted++ }
	t.Cleanup(func() { notify = old })
	code, out, _ := bb(t, "check", "--quiet", "--json")
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(out))
	if code != 0 || dec.Decode(&m) != nil || dec.More() || m["low_space"] != true {
		t.Fatalf("check --quiet --json: %d %q", code, out)
	}
	if posted != 0 {
		t.Fatal("--quiet --json posted a notification")
	}
	if code, out, _ := bb(t, "check", "--quiet"); code != 0 || posted != 1 || !strings.Contains(out, "free") {
		t.Fatalf("check --quiet: %d %q, %d notifications", code, out, posted)
	}
}

// The hook input on stdin names the session; without BUSBOY_HOOK the
// input is not read.
func TestHookInputNamesSession(t *testing.T) {
	optOutFixture(t)
	stdin = strings.NewReader(`{"session_id":"abc-123","cwd":"/tmp/x","hook_event_name":"SessionEnd"}`)
	t.Cleanup(func() { stdin = os.Stdin })
	if id, cwd, err := hookSession(); id != "" || cwd != "" || err != nil {
		t.Fatalf("read the hook input without BUSBOY_HOOK: %q %q %v", id, cwd, err)
	}
	t.Setenv("BUSBOY_HOOK", "1")
	if id, cwd, err := hookSession(); id != "abc-123" || cwd != "/tmp/x" || err != nil {
		t.Fatalf("hook input: %q %q %v", id, cwd, err)
	}
}

// Hook input that is not JSON, has no session_id, or is
// empty is an error: done closes nothing (not even the only open session)
// and start opens nothing; exit 1, and JSON says ok false.
func TestBadHookInputSelectsNoSession(t *testing.T) {
	f := optOutFixture(t)
	proj := filepath.Join(f.Home, "code")
	if code, out, errb := bb(t, "start", "--project", proj); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	t.Setenv("BUSBOY_HOOK", "1")
	t.Cleanup(func() { stdin = os.Stdin })
	for _, in := range []string{"not json", `{"cwd":"` + proj + `"}`, `{"session_id":"  "}`, ""} {
		for _, cmd := range []string{"done", "start"} {
			stdin = strings.NewReader(in)
			code, out, _ := bb(t, cmd, "--json", "--project", proj)
			var m map[string]any
			if json.Unmarshal([]byte(out), &m) != nil || code != 1 || m["ok"] != false {
				t.Fatalf("%s with hook input %q: %d %s", cmd, in, code, out)
			}
		}
		if n := len(session.List()); n != 1 {
			t.Fatalf("hook input %q changed the sessions: %d open", in, n)
		}
	}
}
