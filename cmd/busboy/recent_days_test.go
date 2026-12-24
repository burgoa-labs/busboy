package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// worktree_recent_days: default 7, clamp below 1, only "off" disables.

func TestRecentDaysParse(t *testing.T) {
	cases := []struct {
		raw     string // "" = key missing
		days    int
		warning bool
	}{
		{"", 0, false}, // missing: worktrees.DefaultRecentDays (7)
		{"7", 7, false},
		{"1", 1, false},
		{"30", 30, false},
		{"0", 1, true},
		{"-1", 1, true},
		{"-365", 1, true},
		{"99999", 3650, true},
		{"null", 0, true},
		{`""`, 0, true},
		{`"  "`, 0, true},
		{`"abc"`, 0, true},
		{`"7"`, 0, true},
		{`"-1"`, 0, true},
		{`"disabled"`, 0, true},
		{`"of"`, 0, true},
		{"2.5", 0, true},
		{"1e3", 0, true},
		{"-0.5", 0, true},
		{"99999999999999999999999", 0, true},
		{"-99999999999999999999999", 0, true},
		{"true", 0, true},
		{"false", 0, true},
		{"{}", 0, true},
		{"[]", 0, true},
		{`"off"`, -1, false},
		{`"OFF"`, -1, false},
		{`" Off "`, -1, false},
	}
	for _, c := range cases {
		days, warn := parseRecentDays(json.RawMessage(c.raw), c.raw != "")
		if days != c.days || (warn != "") != c.warning {
			t.Errorf("%s: got %d %q, want %d warning=%v", c.raw, days, warn, c.days, c.warning)
		}
		if days < 0 && !strings.EqualFold(strings.Trim(strings.TrimSpace(c.raw), `" `), "off") {
			t.Errorf("%s turned the check off; only \"off\" may", c.raw)
		}
		if warn != "" && !strings.Contains(warn, "worktree_recent_days") {
			t.Errorf("%s: warning doesn't name the setting: %q", c.raw, warn)
		}
	}
}

// Whatever bytes are in the file, the result is never "off" unless the
// value is the string "off", and never 0 days of protection.
func FuzzRecentDaysNeverDisablesByAccident(f *testing.F) {
	for _, s := range []string{"0", "-1", `"off"`, `"x"`, "null", "2.5", "{}", `"OFF "`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		days, _ := parseRecentDays(json.RawMessage(raw), true)
		if days < 0 {
			var s string
			if json.Unmarshal([]byte(strings.TrimSpace(raw)), &s) != nil || !strings.EqualFold(strings.TrimSpace(s), "off") {
				t.Fatalf("%q disabled the recent check", raw)
			}
		}
		if days > recentDaysMax {
			t.Fatalf("%q: %d days", raw, days)
		}
	})
}

func setRecentSetting(t *testing.T, f *testfix.Fix, raw string) {
	t.Helper()
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	body := `{"protect_days": -1}`
	if raw != "" {
		body = `{"protect_days": -1, "worktree_recent_days": ` + raw + `}`
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func realRecentDefault(t *testing.T) {
	old := worktrees.DefaultRecentDays
	worktrees.DefaultRecentDays = 7 // the shipped default (other tests here turn it off)
	t.Cleanup(func() { worktrees.DefaultRecentDays = old })
}

// pushedWorktree is clean and fully pushed: removable unless it's recent.
func pushedWorktree(t *testing.T, f *testfix.Fix, name string) string {
	repo := filepath.Join(f.Home, "code", "app")
	if _, err := os.Stat(repo); err != nil {
		repo = f.Repo("app")
	}
	wt := f.Worktree(repo, name, "feat/"+name)
	f.Commit(wt, name+".txt", name)
	f.Git(wt, "push", "-q", "origin", "feat/"+name)
	return wt
}

func TestRecentDaysSettingInScan(t *testing.T) {
	realRecentDefault(t)
	f := testfix.New(t)
	useFakeGH(t, f)
	fresh := pushedWorktree(t, f, "fresh")
	three := pushedWorktree(t, f, "three")
	f.Age(3, three)
	eight := pushedWorktree(t, f, "eight")
	f.Age(8, eight)
	old := pushedWorktree(t, f, "old")
	f.Age(40, old)
	f.Age(40, filepath.Join(f.Home, "code", "app"))

	type want struct{ fresh, three, eight, old core.Verdict }
	K, R := core.Keep, core.Removable
	cases := []struct {
		raw  string
		w    want
		warn bool
	}{
		{"", want{K, K, R, R}, false},         // unset: 7 days
		{"7", want{K, K, R, R}, false},        // explicit default
		{"0", want{K, R, R, R}, true},         // clamp to 1
		{"-3", want{K, R, R, R}, true},        // clamp to 1
		{`"garbage"`, want{K, K, R, R}, true}, // default 7
		{"null", want{K, K, R, R}, true},
		{`""`, want{K, K, R, R}, true},
		{"2.5", want{K, K, R, R}, true},
		{"false", want{K, K, R, R}, true},
		{"1", want{K, R, R, R}, false},
		{"10", want{K, K, K, R}, false},
		{`"off"`, want{R, R, R, R}, false}, // the only way to turn it off
	}
	for _, c := range cases {
		setRecentSetting(t, f, c.raw)
		code, out, e := bb(t, "scan", "--json", "--all")
		if code != 0 {
			t.Fatalf("%s: scan exit %d: %s", c.raw, code, e)
		}
		var rep struct {
			Items    []core.Item `json:"items"`
			Warnings []string    `json:"warnings"`
		}
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatal(err)
		}
		got := map[string]core.Verdict{}
		for _, it := range rep.Items {
			got[it.Path] = it.Verdict
		}
		g := want{got[fresh], got[three], got[eight], got[old]}
		if g != c.w {
			t.Errorf("worktree_recent_days=%s: got %+v want %+v", c.raw, g, c.w)
		}
		hasWarn := false
		for _, w := range rep.Warnings {
			if strings.Contains(w, "worktree_recent_days") {
				hasWarn = true
			}
		}
		if hasWarn != c.warn {
			t.Errorf("worktree_recent_days=%s: warning=%v %v", c.raw, hasWarn, rep.Warnings)
		}
		// Pretty scan prints the warning on stderr.
		if c.warn {
			_, _, e := bb(t, "scan")
			if !strings.Contains(e, "worktree_recent_days") {
				t.Errorf("worktree_recent_days=%s: no warning on stderr: %q", c.raw, e)
			}
		}
	}
}

// A bad value in another setting must not reset this one, and vice versa.
func TestRecentDaysParsedIndependently(t *testing.T) {
	f := testfix.New(t)
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"protect_days": "nope", "worktree_recent_days": 3}`), 0o600)
	if d := wtRecentDays(); d != 3 {
		t.Fatalf("got %d", d)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"protect_days": 20, "worktree_recent_days": "x"}`), 0o600)
	if s := loadSettings(); s.ProtectDays != 20 {
		t.Fatalf("protect_days reset by a bad worktree_recent_days: %d", s.ProtectDays)
	}
	// Not valid JSON at all (e.g. an unquoted off): default, with a warning.
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"worktree_recent_days": off}`), 0o600)
	if d, w := recentDaysSetting(); d != 0 || w == "" {
		t.Fatalf("invalid JSON: %d %q", d, w)
	}
	// Shown values.
	realRecentDefault(t)
	os.Remove(filepath.Join(dir, "settings.json"))
	if v := recentDaysShown(); v != 7 {
		t.Fatalf("shown default %v", v)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"worktree_recent_days": "off"}`), 0o600)
	if v := recentDaysShown(); v != "off" {
		t.Fatalf("shown off %v", v)
	}
}

// The re-check right before a move uses the setting too: an item scanned
// while the check was off is refused once the setting says it's recent,
// and 0 or garbage never let it through.
func TestRecentDaysRecheckBeforeMove(t *testing.T) {
	realRecentDefault(t)
	f := testfix.New(t)
	useFakeGH(t, f)
	wt := pushedWorktree(t, f, "fresh")
	f.Age(40, filepath.Join(f.Home, "code", "app"))
	setRecentSetting(t, f, `"off"`)
	rep := dfScan(t, f)
	it := itemAt(rep, wt)
	if it == nil || it.Verdict != core.Removable {
		t.Fatalf("setup: with the check off the worktree is removable: %+v", it)
	}
	for _, raw := range []string{"", "0", "-1", `"junk"`, "3"} {
		setRecentSetting(t, f, raw)
		res, _ := movePicked([]core.Item{*it}, config.Default(), "en", &strings.Builder{}, true, nil, false)
		if len(res.Moved) != 0 {
			t.Fatalf("worktree_recent_days=%s: a worktree touched today was moved", raw)
		}
		if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "verdict is now keep") {
			t.Fatalf("worktree_recent_days=%s: want a recent-activity refusal, got %+v", raw, res.Skipped)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("worktree_recent_days=%s: worktree gone: %v", raw, err)
		}
	}
}
