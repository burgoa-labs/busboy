package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A config with a second YAML document, an unknown key, or a dangling
// symlink at the user config path is an error, exit 2, naming the file. A
// missing user config falls back to the built-in rules.
func TestConfigErrorsAreReported(t *testing.T) {
	f := optOutFixture(t)
	user := filepath.Join(f.Home, ".busboy", "config.yaml")
	os.MkdirAll(filepath.Dir(user), 0o700)
	if code, out, e := bb(t, "scan", "--json"); code != 0 {
		t.Fatalf("no user config: %d %.200s %s", code, out, e)
	}
	def, err := os.ReadFile(filepath.Join("..", "..", "internal", "config", "default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(){
		"second document": func() { os.WriteFile(user, append(append([]byte{}, def...), []byte("\n---\nversion: 1\n")...), 0o600) },
		"unknown key":     func() { os.WriteFile(user, append([]byte("surprise: true\n"), def...), 0o600) },
		"dangling symlink": func() {
			os.Remove(user)
			os.Symlink(filepath.Join(f.Home, "gone.yaml"), user)
		},
	}
	for name, setup := range cases {
		os.Remove(user)
		setup()
		code, _, errOut := bb(t, "scan")
		if code != 2 || !strings.Contains(errOut, "config.yaml") {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut)
		}
		code, out, _ := bb(t, "clean", "--dry-run", "--json")
		if m, one := oneJSONObject(out); code != 2 || !one || m["ok"] != false || !strings.Contains(m["error"].(string), "config.yaml") {
			t.Errorf("%s (clean --json): exit %d %.300s", name, code, out)
		}
		// --config names its own file too.
		os.Remove(user)
		setup()
		code, _, errOut = bb(t, "scan", "--config", user)
		if code != 2 || !strings.Contains(errOut, "config.yaml") {
			t.Errorf("%s (--config): exit %d, stderr %q", name, code, errOut)
		}
	}
	os.Remove(user)
	if code, _, e := bb(t, "scan"); code != 0 {
		t.Fatalf("config removed again: %d %s", code, e)
	}
}

// An unreadable, malformed or null settings file stops commands that
// rely on it (exit 1) and is left as it was; a mistyped key is named and the
// other keys keep their values; writes keep unknown keys.
func TestSettingsErrorsAreReported(t *testing.T) {
	f := optOutFixture(t)
	stubLaunchd(t)
	path := filepath.Join(f.Home, ".busboy", "settings.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	for name, body := range map[string]string{"malformed": "{broken", "null": "null", "two objects": "{} {}", "array": "[]"} {
		os.WriteFile(path, []byte(body), 0o600)
		for _, args := range [][]string{
			{"clean", "--dry-run"}, {"quick", "--dry-run"}, {"rm", "~/.cache/yarn", "--dry-run"}, {"empty", "--dry-run"},
			{"status"}, {"done"}, {"now"}, {"stats"}, {"auto", "status"}, {"auto", "run", "--dry-run"}, {"auto", "on"},
			// Commands that use protections or allowed volumes.
			{"check"}, {"start"}, {"scan"}, {"review"}, {"map", "--no-open", "~/code"}, {"tree", "~/code"},
			{"storage", "--quick"}, {"volumes"}, {"protect", "--list"},
		} {
			code, _, errOut := bb(t, args...)
			if code != 1 || !strings.Contains(errOut, "settings.json") {
				t.Errorf("%s %v: exit %d %q", name, args, code, errOut)
			}
		}
		code, out, _ := bb(t, "status", "--json")
		if m, one := oneJSONObject(out); code != 1 || !one || m["ok"] != false || !strings.Contains(m["error"].(string), "settings.json") {
			t.Errorf("%s status --json: %d %.200s", name, code, out)
		}
		if b, _ := os.ReadFile(path); string(b) != body {
			t.Errorf("%s: busboy changed the file to %q", name, b)
		}
		if exists(autoPlistPath()) {
			t.Fatalf("%s: auto on ran with a broken settings file", name)
		}
	}
	// Unreadable.
	os.WriteFile(path, []byte(`{"holding_days": 3}`), 0o600)
	os.Chmod(path, 0o000)
	if os.Getuid() != 0 {
		if code, _, errOut := bb(t, "status"); code != 1 || !strings.Contains(errOut, "settings.json") {
			t.Errorf("unreadable: exit %d %q", code, errOut)
		}
	}
	os.Chmod(path, 0o600)
	// One mistyped key: named; the others are kept.
	os.WriteFile(path, []byte(`{"protect_days": "soon", "holding_days": 3, "my_note": {"keep": [1, 2]}}`), 0o600)
	code, out, errOut := bb(t, "status", "--json")
	var st map[string]any
	if json.Unmarshal([]byte(out), &st) != nil || code != 0 || st["holding_days"] != float64(3) || !strings.Contains(errOut, "protect_days") {
		t.Fatalf("mistyped key: %d %.300s %q", code, out, errOut)
	}
	if s, bad, err := readSettingsFile(); err != nil || s.HoldingDays != 3 || len(bad) != 1 || bad[0] != "protect_days" {
		t.Fatalf("readSettingsFile: %+v %v %v", s, bad, err)
	}
	// A list with entries of the wrong type keeps its good entries and is
	// named, never silently trimmed.
	os.WriteFile(path, []byte(`{"volumes": ["/Volumes/A", 7, "relative"], "holding_days": 3}`), 0o600)
	if s, bad, err := readSettingsFile(); err != nil || len(s.Volumes) != 1 || s.Volumes[0] != "/Volumes/A" || len(bad) != 1 || bad[0] != "volumes" || s.HoldingDays != 3 {
		t.Fatalf("mixed volumes: %+v %v %v", s, bad, err)
	}
	if code, _, errOut := bb(t, "volumes"); code != 0 || !strings.Contains(errOut, "volumes") {
		t.Fatalf("volumes with a mistyped entry: %d %q", code, errOut)
	}
	os.WriteFile(path, []byte(`{"holding_days": 3, "my_note": {"keep": [1, 2]}}`), 0o600)
	// A write keeps keys busboy doesn't know.
	if code, _, e := bb(t, "auto", "on", "--time", "04:00"); code != 0 {
		t.Fatalf("auto on: %d %s", code, e)
	}
	b, _ := os.ReadFile(path)
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m["my_note"] == nil || m["auto_time"] != "04:00" || m["holding_days"] != float64(3) {
		t.Fatalf("write lost keys: %s", b)
	}
}
