package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// worktree_recent_days in ~/.busboy/settings.json sets the RECENT_ACTIVITY
// window: a worktree (or worktree-like folder) created or changed within this
// many days is Keep. It is separate from protect_days (the guard's 14-day
// project window) on purpose: this one is a scan verdict, that one is a
// protection layered on top.
//
// The only way to turn it off is the explicit string "off". Every other
// value that isn't a whole number of days >= 1 falls back to something safe
// and says so:
//
//	missing           -> default (7 days), no warning
//	0, negative       -> 1 day, warning
//	null, "", "abc",
//	  2.5, true, {}   -> default (7 days), warning
//	above 3650        -> 3650 days, warning
//	"off" / "OFF"     -> check off
//
// warnRecentDaysInvalid is the fixed code bb report shows (settings_warnings)
// when worktree_recent_days was ignored or clamped; the warning's text, which
// quotes the value, is never in a report.
const warnRecentDaysInvalid = "worktree_recent_days_invalid"

const (
	recentDaysKey     = "worktree_recent_days"
	recentDaysDefault = 7 // worktrees.DefaultRecentDays in a real run
	recentDaysMax     = 3650
	recentDaysOff     = -1
)

// parseRecentDays turns the raw settings value into worktrees.Options
// RecentDays (0 = default, -1 = off, else days) plus a warning ("" if none).
func parseRecentDays(raw json.RawMessage, present bool) (int, string) {
	if !present {
		return 0, ""
	}
	fallback := func(why string) (int, string) {
		return 0, fmt.Sprintf("%s %s; using the default (%d days). Set a whole number of days (1 or more), or \"off\" to turn the check off.", recentDaysKey, why, recentDaysDefault)
	}
	t := bytes.TrimSpace(raw)
	switch {
	case len(t) == 0 || string(t) == "null":
		return fallback("is empty")
	case t[0] == '"':
		var s string
		if json.Unmarshal(t, &s) != nil {
			return fallback("can't be read")
		}
		if strings.EqualFold(strings.TrimSpace(s), "off") {
			return recentDaysOff, ""
		}
		if strings.TrimSpace(s) == "" {
			return fallback("is empty")
		}
		return fallback(fmt.Sprintf("is %q, not a number of days or \"off\"", s))
	case t[0] == '-' || (t[0] >= '0' && t[0] <= '9'):
		dec := json.NewDecoder(bytes.NewReader(t))
		dec.UseNumber()
		var n json.Number
		if dec.Decode(&n) != nil {
			return fallback("can't be read")
		}
		v, err := n.Int64()
		if err != nil {
			return fallback(fmt.Sprintf("is %s, not a whole number of days", n))
		}
		if v < 1 {
			return 1, fmt.Sprintf("%s is %d; using 1 day (values below 1 never turn the check off; set \"off\" for that).", recentDaysKey, v)
		}
		if v > recentDaysMax {
			return recentDaysMax, fmt.Sprintf("%s is %d; using %d days.", recentDaysKey, v, recentDaysMax)
		}
		return int(v), ""
	}
	return fallback(fmt.Sprintf("is %s, not a number of days or \"off\"", string(t)))
}

// recentDaysSetting reads worktree_recent_days from settings.json. It is
// parsed on its own (not through the settings struct) so a bad value here
// can't reset the other settings, and a bad value elsewhere can't reset this.
func recentDaysSetting() (int, string) {
	b, err := os.ReadFile(filepath.Join(clean.Dir(), "settings.json"))
	if err != nil {
		return 0, ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		if bytes.Contains(b, []byte(recentDaysKey)) {
			return 0, fmt.Sprintf("~/.busboy/settings.json isn't valid JSON, so %s was ignored; using the default (%d days).", recentDaysKey, recentDaysDefault)
		}
		return 0, ""
	}
	raw, ok := m[recentDaysKey]
	return parseRecentDays(raw, ok)
}

// wtRecentDays is the RecentDays every scan and re-check passes to the
// worktree engine (scan, now, quick, clean, done, app, MCP, map).
func wtRecentDays() int {
	d, _ := recentDaysSetting()
	return d
}

// recentDaysWarning is the warning for a bad worktree_recent_days ("" if none).
func recentDaysWarning() string {
	_, w := recentDaysSetting()
	return w
}

// recentDaysShown is the effective window for status output: days, or "off".
func recentDaysShown() any {
	d := wtRecentDays()
	if d == 0 {
		d = worktrees.DefaultRecentDays
	}
	if d < 0 {
		return "off"
	}
	return d
}
