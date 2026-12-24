package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// The terminal map's typed confirmation shows the full
// path, wrapped over as many rows as it needs, and refuses Enter when the
// whole prompt did not fit on the screen.
func TestMapPromptShowsFullPathOrRefuses(t *testing.T) {
	f, m := mapFixture(t)
	v := newTreeView(m)
	v.act = newMapShare(m, true)
	v.act.items = []core.Item{}
	v.frame(60, 30)
	v.sel = tileIndex(t, v, "code")
	long := f.Home + "/code/" + strings.Repeat("deeply-nested-folder-", 6) + "x/the-part-that-identifies-it"
	v.tiles[v.sel].Path = long
	v.tiles[v.sel].Verdict = "removable"
	v.key("d")
	if v.act.confirm == nil {
		t.Fatalf("d should open the prompt: %q", v.act.msg)
	}
	for _, r := range typedPhrase(1) {
		v.key(string(r))
	}

	// Large enough: every part of the path is on screen.
	out := ansiRe.ReplaceAllString(v.frame(60, 30), "")
	var joined strings.Builder
	for _, l := range strings.Split(out, "\n") {
		joined.WriteString(strings.TrimPrefix(l, " "))
	}
	if !strings.Contains(strings.ReplaceAll(joined.String(), " ", ""), shortHome(long)) {
		t.Fatalf("the prompt does not show the full path %s:\n%s", shortHome(long), out)
	}
	if !v.act.confirm.fits {
		t.Fatal("the prompt fit but is not marked as shown in full")
	}

	// Too small to show it all: Enter moves nothing.
	v.frame(60, 6)
	if v.act.confirm.fits {
		t.Fatal("a prompt cut off by a small screen is marked as shown in full")
	}
	v.key("\r")
	if v.act.confirm != nil || v.act.mover != nil || !strings.Contains(v.act.msg, "did not fit") {
		t.Fatalf("Enter on a prompt that did not fit: mover %v, msg %q", v.act.mover, v.act.msg)
	}
	if !tryLock(t) {
		t.Fatal("the lock is still held after the prompt closed")
	}
}
