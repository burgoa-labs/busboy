package categories

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func scopeAge(t *testing.T, p string, days int) {
	t.Helper()
	old := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	_ = filepath.Walk(p, func(q string, _ os.FileInfo, _ error) error { return os.Chtimes(q, old, old) })
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
}

func scopeScan(t *testing.T, f *testfix.Fix, cfg *config.Config) (map[string]core.Item, []string) {
	t.Helper()
	if cfg == nil {
		cfg = config.Default()
	}
	o := f.Options()
	o.Now = time.Now()
	items, notes := ScanNotes(context.Background(), Options{Config: cfg, Lang: "en", WT: o, Now: time.Now()})
	out := map[string]core.Item{}
	for _, it := range items {
		out[it.Path] = it
	}
	return out, notes
}

func hasCode(it core.Item, code string) bool {
	for _, r := range it.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}

// Every entry the user owns directly under /private/tmp
// (also /tmp) is considered: folders, regular files and sockets. Entries
// untouched for 7 days or more are temp.old review items with the macOS
// note; newer ones are not listed; entries other users own are skipped and
// counted in a note.
func TestPrivateTmpScope(t *testing.T) {
	f := testfix.New(t)
	tmp := f.SysPath("/private/tmp")
	f.Write(filepath.Join(tmp, "bb-old-test"), "a/b.txt", "old test folder")
	f.Write(tmp, "old-file.log", "a regular file")
	f.Write(filepath.Join(tmp, "bb-new"), "x", "new")
	f.Write(filepath.Join(tmp, "someone-elses"), "x", "theirs")
	// A socket, made through a short relative path (socket paths are short).
	t.Chdir(tmp)
	l, err := net.Listen("unix", "old.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, p := range []string{"bb-old-test", "old-file.log", "old.sock", "someone-elses"} {
		scopeAge(t, filepath.Join(tmp, p), 10)
	}
	scopeAge(t, filepath.Join(tmp, "bb-new"), 1)
	other := filepath.Join(tmp, "someone-elses")
	old := fileOwner
	fileOwner = func(fi os.FileInfo) (uint32, bool) {
		if fi.Name() == filepath.Base(other) {
			return uint32(os.Getuid() + 1), true
		}
		return old(fi)
	}
	t.Cleanup(func() { fileOwner = old })

	got, notes := scopeScan(t, f, nil)
	for _, name := range []string{"bb-old-test", "old-file.log", "old.sock"} {
		p := core.Canonical(filepath.Join(tmp, name))
		it, ok := got[p]
		if !ok {
			t.Fatalf("%s not listed; got %v", name, keys(got))
		}
		if it.Category != "temp.old" || it.Verdict != core.Review || it.Group != core.GroupTemp || !hasCode(it, core.TempFile) {
			t.Errorf("%s: %s %s %q %v", name, it.Category, it.Verdict, it.Group, it.Codes())
		}
	}
	if _, ok := got[core.Canonical(filepath.Join(tmp, "bb-new"))]; ok {
		t.Error("an entry touched yesterday is not old")
	}
	if _, ok := got[core.Canonical(other)]; ok {
		t.Error("another user's entry was listed")
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "1 temp entry owned by other users skipped") {
		t.Errorf("notes: %q", notes)
	}
}

// The per-user temp folders /private/var/folders/*/*/T are scanned
// with the same temp.old rule (old go-build folders appear for review), and
// /private/var/folders/*/*/C holds app caches (review).
func TestUserTempFolder(t *testing.T) {
	f := testfix.New(t)
	tdir := f.SysPath("/private/var/folders/ab/cdef0000gn/T")
	cdir := f.SysPath("/private/var/folders/ab/cdef0000gn/C")
	f.Write(filepath.Join(tdir, "go-build123456"), "ab/cd-d", "test cache")
	f.Write(filepath.Join(cdir, "com.example.app"), "Cache.db", "cache")
	scopeAge(t, filepath.Join(tdir, "go-build123456"), 9)
	got, _ := scopeScan(t, f, nil)
	gb, ok := got[core.Canonical(filepath.Join(tdir, "go-build123456"))]
	if !ok || gb.Category != "temp.old" || gb.Verdict != core.Review || gb.Group != core.GroupTemp {
		t.Fatalf("go-build in the user temp folder: %v %+v", ok, gb)
	}
	c, ok := got[core.Canonical(filepath.Join(cdir, "com.example.app"))]
	if !ok || c.Category != "caches.system_user" || c.Verdict != core.Review {
		t.Fatalf("user cache folder: %v %+v", ok, c)
	}
}

// The temp rule and every temp item carry the macOS 3-day note.
func TestTempNote(t *testing.T) {
	var temp *config.Category
	for _, c := range config.Default().Categories {
		if c.ID == "temp.old" {
			c := c
			temp = &c
		}
	}
	if temp == nil || !strings.Contains(temp.Reason, "macOS clears unused temp files after 3 days") || temp.Group != config.GroupTemp {
		t.Fatalf("temp.old: %+v", temp)
	}
}

// Chrome's on-device model (every profile), Notion's offline
// data and any folder of 1 GB or more under ~/Library/Application Support
// or ~/Library/Caches that no other rule covers are app data: review only,
// with the app-data reason. A folder another rule covers (or holds) is not
// listed twice. A running app keeps its data.
func TestAppData(t *testing.T) {
	f := testfix.New(t)
	as := filepath.Join(f.Home, "Library", "Application Support")
	f.Write(filepath.Join(as, "Google/Chrome/OptGuideOnDeviceModel"), "weights.bin", "model")
	f.Write(filepath.Join(as, "Google/Chrome/Profile 1/OptGuideOnDeviceModel"), "weights.bin", "model")
	f.Write(filepath.Join(as, "Notion/Partitions"), "notion/IndexedDB/x", "offline")
	got, _ := scopeScan(t, f, nil)
	for _, p := range []string{"Google/Chrome/OptGuideOnDeviceModel", "Google/Chrome/Profile 1/OptGuideOnDeviceModel", "Notion/Partitions"} {
		it, ok := got[core.Canonical(filepath.Join(as, p))]
		if !ok || it.Group != core.GroupAppData || it.Verdict != core.Review || !hasCode(it, core.AppData) {
			t.Errorf("%s: %v %+v", p, ok, it)
		}
	}
	// The default fallback rule: 1 GB, only what no other rule covers.
	var large *config.Category
	for _, c := range config.Default().Categories {
		if c.ID == "app_data.large" {
			c := c
			large = &c
		}
	}
	if large == nil || !large.Match.Fallback || large.Match.MinSizeBytes != 1e9 || large.Group != config.GroupAppData {
		t.Fatalf("app_data.large: %+v", large)
	}

	// The same rule with a small threshold, to prove the fallback logic.
	f.Write(filepath.Join(as, "BigApp"), "data.bin", strings.Repeat("x", 64<<10))
	f.Write(filepath.Join(as, "Claude/Cache"), "c", strings.Repeat("x", 64<<10))
	f.Write(filepath.Join(as, "Tiny"), "t", "x")
	cfg, err := config.Parse([]byte(`version: 1
categories:
- {id: claude.cache, safety_class: S1, verdict: removable, match: {paths: ["~/Library/Application Support/Claude/Cache"], type: dir}}
- {id: app_data.large, safety_class: S1, verdict: review, group: app_data, match: {paths: ["~/Library/Application Support/*"], min_size: 32KB, fallback: true, type: dir}}
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	f.Procs.Procs = []core.Proc{{PID: 7, Cmd: "/Applications/BigApp.app/Contents/MacOS/BigApp", Cwd: "/"}}
	got, _ = scopeScan(t, f, cfg)
	big, ok := got[core.Canonical(filepath.Join(as, "BigApp"))]
	if !ok || big.Group != core.GroupAppData {
		t.Fatalf("BigApp: %v %+v (%v)", ok, big, keys(got))
	}
	if big.Verdict != core.Keep || !hasCode(big, core.AppRunning) {
		t.Errorf("BigApp runs, so its data stays: %s %v", big.Verdict, big.Codes())
	}
	if _, ok := got[core.Canonical(filepath.Join(as, "Claude"))]; ok {
		t.Error("a folder holding another rule's match was listed by the fallback")
	}
	if _, ok := got[core.Canonical(filepath.Join(as, "Tiny"))]; ok {
		t.Error("a folder under min_size was listed")
	}
	if _, ok := got[core.Canonical(filepath.Join(as, "Claude/Cache"))]; !ok {
		t.Error("the covering rule's own match is missing")
	}
}

// A same-size edit inside an item moves its content time, and a
// replaced folder gets a new identity.
func TestFingerprintCatchesSameSizeEdit(t *testing.T) {
	f := testfix.New(t)
	cache := filepath.Join(f.Home, "Library", "Caches", "foo")
	f.Write(cache, "a/b.txt", "aaaa")
	cfg := config.Default()
	var c config.Category
	for _, x := range cfg.Categories {
		if x.ID == "caches.user" {
			c = x
		}
	}
	o := Options{Config: cfg, WT: f.Options(), Now: time.Now()}
	before, ok := Evaluate(context.Background(), o, c, cache)
	if !ok || before.Fingerprint.Ino == 0 || before.Fingerprint.ContentNs == 0 {
		t.Fatalf("fingerprint: %+v", before.Fingerprint)
	}
	time.Sleep(10 * time.Millisecond)
	f.Write(cache, "a/b.txt", "bbbb") // same size
	after, _ := Evaluate(context.Background(), o, c, cache)
	if after.Fingerprint.SizeBytes != before.Fingerprint.SizeBytes || after.Fingerprint.ContentNs == before.Fingerprint.ContentNs {
		t.Fatalf("same-size edit not seen: %+v -> %+v", before.Fingerprint, after.Fingerprint)
	}
}

func keys(m map[string]core.Item) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
