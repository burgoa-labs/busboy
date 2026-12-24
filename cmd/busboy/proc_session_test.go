package main

// Real-process tests for sessions started and closed by two processes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (w *procWorld) hook(id string) string {
	return `{"session_id":"` + id + `","cwd":"` + filepath.Join(w.Home, "code") + `","hook_event_name":"SessionStart"}`
}

func (w *procWorld) sessionFiles() []string {
	ents, _ := os.ReadDir(filepath.Join(w.Home, ".busboy", "sessions"))
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

// A start for the same agent session that replaces the record
// while done is about to close it wins: done leaves the newer record open,
// says so, and the newer session still protects the project.
func TestProcStartReplacesSessionWhileDoneCloses(t *testing.T) {
	w := newProcWorld(t)
	w.extra = append(w.extra, "BUSBOY_HOOK=1")
	if code, out, errb := w.bbIn(w.hook("agent-1"), "start", "--json"); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	r := w.startIn(w.hook("agent-1"), "done.before-close", "done", "--json")
	r.waitPoint("done.before-close")
	if code, out, errb := w.bbIn(w.hook("agent-1"), "start", "--json"); code != 0 {
		t.Fatalf("second start: %d %s %s", code, out, errb)
	}
	r.release("done.before-close")
	code, out, errb := r.wait()
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil || code != 0 || m["session_open"] != true || !strings.Contains(m["note"].(string), "newer") {
		t.Fatalf("done: %d %s %s", code, out, errb)
	}
	if f := w.sessionFiles(); len(f) != 1 {
		t.Fatalf("sessions after done: %v", f)
	}
}

// done with hook input that names no session closes nothing, even
// when only one session is open; start with it opens nothing.
func TestProcBadHookInputClosesNothing(t *testing.T) {
	w := newProcWorld(t)
	if code, out, errb := w.bb("start", "--json", "--project", filepath.Join(w.Home, "code")); code != 0 {
		t.Fatalf("start: %d %s %s", code, out, errb)
	}
	w.extra = append(w.extra, "BUSBOY_HOOK=1")
	for _, in := range []string{"", "garbage", `{"cwd":"/x"}`} {
		for _, cmd := range []string{"done", "start"} {
			code, out, _ := w.bbIn(in, cmd, "--json")
			var m map[string]any
			if json.Unmarshal([]byte(out), &m) != nil || code != 1 || m["ok"] != false {
				t.Fatalf("%s with %q: %d %s", cmd, in, code, out)
			}
		}
	}
	if f := w.sessionFiles(); len(f) != 1 {
		t.Fatalf("sessions: %v", f)
	}
}
