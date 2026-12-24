package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// Close removes only the record that was read. A record that
// can't be parsed is never removed on a guess, and one a newer start put in
// its place stays.
func TestCloseOnlyTheRecordThatWasRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := Session{ID: "abc", Project: "/p", Started: time.Now().UTC().Truncate(time.Second)}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(Dir(), "abc.json")
	os.WriteFile(p, []byte("{not json"), 0o600)
	if err := Close(s); err == nil {
		t.Fatal("a malformed record was closed")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("malformed record removed: %v", err)
	}
	newer := s
	newer.Started = s.Started.Add(time.Minute)
	if err := Save(newer); err != nil {
		t.Fatal(err)
	}
	if err := Close(s); !errors.Is(err, ErrReplaced) {
		t.Fatalf("replaced record: %v", err)
	}
	if err := Close(newer); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("record still there: %v", err)
	}
	if err := Close(newer); err != nil {
		t.Fatalf("closing twice: %v", err)
	}
}

// The report is limited to the project folder; a linked worktree
// of the project's repository outside that folder is not the session's.
func TestInProjectIsTheFolderOnly(t *testing.T) {
	proj := "/Users/x/code/app"
	for _, c := range []struct {
		it   core.Item
		want bool
	}{
		{core.Item{Path: proj + "/node_modules"}, true},
		{core.Item{Path: proj}, true},
		{core.Item{Path: "/Users/x/.claude/worktrees/app-1", OwnerRepo: proj}, false},
		{core.Item{Path: "/Users/x/code/app-other"}, false},
	} {
		if got := InProject(c.it, proj); got != c.want {
			t.Errorf("InProject(%s) = %v, want %v", c.it.Path, got, c.want)
		}
	}
	if !InProject(core.Item{Path: "/anywhere"}, "") {
		t.Error("a session with no project covers everything")
	}
}

// Distinct outside session ids never map to the same record, even
// when they differ only in replaced characters or past the length cut.
func TestIDForKeepsDistinctIDsApart(t *testing.T) {
	pairs := [][2]string{
		{"a/b", "a:b"},
		{"a/b", "a-b"},
		{strings.Repeat("x", 80) + "1", strings.Repeat("x", 80) + "2"},
		{"sess ion", "sess-ion"},
	}
	for _, p := range pairs {
		if IDFor(p[0]) == IDFor(p[1]) {
			t.Errorf("%q and %q share %s", p[0], p[1], IDFor(p[0]))
		}
	}
	if got := IDFor("0b8e1c2a-1111-2222-3333-444455556666"); got != "cc-0b8e1c2a-1111-2222-3333-444455556666" {
		t.Errorf("a normal id changed form: %s", got)
	}
	if IDFor("a/b") != IDFor("a/b") {
		t.Error("the same id must map to the same record")
	}
}

// Session ids that differ only in case never share a record, even on a
// volume that ignores case, and Save never replaces another id's record.
func TestIDForCaseNeverCollides(t *testing.T) {
	a, b := IDFor("Session-ABC"), IDFor("session-abc")
	if strings.EqualFold(a, b) {
		t.Fatalf("%q and %q differ only in case", a, b)
	}
	t.Setenv("HOME", t.TempDir())
	if err := Save(Session{ID: "cc-abc", Project: "/p/one", Started: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// Simulate the case-insensitive collision: a record for another id in
	// the file this id names.
	if err := os.Rename(file("cc-abc"), file("cc-ABC")); err != nil {
		t.Fatal(err)
	}
	b2, _ := os.ReadFile(file("cc-ABC"))
	os.WriteFile(file("cc-ABC"), []byte(strings.Replace(string(b2), `"cc-abc"`, `"cc-abX"`, 1)), 0o600)
	if err := Save(Session{ID: "cc-ABC", Project: "/p/two", Started: time.Now()}); err == nil {
		t.Fatal("Save replaced a record that belongs to another id")
	}
}
