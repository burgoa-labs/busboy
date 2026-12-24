package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/diskmap"
)

// liveFor scans the fixture HOME the way busboy map does and starts the live
// page on 127.0.0.1. Everything here runs on temp fixtures only.
func liveFor(t *testing.T) (*liveServer, []core.Item) {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	items, err := doScanQuiet(cfg, nil, "", 60*time.Second, true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := &diskmap.Map{Schema: diskmap.SchemaVersion, Root: os.Getenv("HOME"), Tree: &diskmap.Node{Name: "home", Path: os.Getenv("HOME"), Kind: "dir"}}
	ls, err := startLive(m, items, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ls.Close)
	return ls, items
}

type liveReq struct {
	host, origin, token, ctype, path string
	body                             any
}

func (ls *liveServer) do(t *testing.T, q liveReq) (int, map[string]any) {
	t.Helper()
	if q.host == "" {
		q.host = ls.host
	}
	if q.ctype == "" {
		q.ctype = "application/json"
	}
	if q.path == "" {
		q.path = "api/rm"
	}
	b, _ := json.Marshal(q.body)
	r := httptest.NewRequest(http.MethodPost, "/"+ls.token+"/"+q.path, strings.NewReader(string(b)))
	r.Host = q.host
	if q.origin != "-" {
		if q.origin == "" {
			q.origin = "http://" + ls.host
		}
		r.Header.Set("Origin", q.origin)
	}
	if q.token != "-" {
		if q.token == "" {
			q.token = ls.token
		}
		r.Header.Set("X-Session-Token", q.token)
	}
	r.Header.Set("Content-Type", q.ctype)
	w := httptest.NewRecorder()
	ls.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func rmBody(paths []string, confirm string, reinstall bool) map[string]any {
	return map[string]any{"paths": paths, "confirm": confirm, "reinstall_ok": reinstall}
}

func firstRemovable(t *testing.T, items []core.Item, suffix string) string {
	t.Helper()
	for _, it := range items {
		if it.Verdict == core.Removable && strings.HasSuffix(it.Path, suffix) {
			return it.Path
		}
	}
	t.Fatalf("no removable item ending in %s", suffix)
	return ""
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// The live page only answers its own address, its own origin and
// its own per-session token, takes JSON only, and wants the typed confirmation.
// Each rejection moves nothing.
func TestLiveRejectsBadRequests(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, items := liveFor(t)
	p := firstRemovable(t, items, ".cache/yarn")
	ok := rmBody([]string{p}, typedPhrase(1), false)

	if !strings.HasPrefix(ls.URL, "http://127.0.0.1:") || len(ls.token) < 40 {
		t.Fatalf("live URL %q / token length %d", ls.URL, len(ls.token))
	}
	get := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		ls.ServeHTTP(w, r)
		return w
	}
	if w := get(ls.host, "/"+ls.token+"/"); w.Code != 200 || !strings.Contains(w.Body.String(), `"actions":true`) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("page: %d csp=%q", w.Code, w.Header().Get("Content-Security-Policy"))
	}
	if w := get("evil.example:80", "/"+ls.token+"/"); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("bad host GET: %d", w.Code)
	}
	if w := get(ls.host, "/wrong-token/"); w.Code != 404 {
		t.Fatalf("wrong token path: %d", w.Code)
	}
	cases := []struct {
		name string
		q    liveReq
		code int
		want string
	}{
		{"bad host", liveReq{host: "localhost.evil:1", body: ok}, http.StatusMisdirectedRequest, "bad host"},
		{"no origin", liveReq{origin: "-", body: ok}, 403, "bad origin"},
		{"bad origin", liveReq{origin: "http://evil.example", body: ok}, 403, "bad origin"},
		{"null origin", liveReq{origin: "null", body: ok}, 403, "bad origin"},
		{"no token", liveReq{token: "-", body: ok}, 403, "bad token"},
		{"bad token", liveReq{token: strings.Repeat("0", 48), body: ok}, 403, "bad token"},
		{"form post", liveReq{ctype: "text/plain", body: ok}, 415, "JSON"},
		{"relative path", liveReq{body: rmBody([]string{"../" + filepath.Base(p)}, typedPhrase(1), false)}, 400, ""},
		{"flag as path", liveReq{body: rmBody([]string{"--override-protection"}, typedPhrase(1), false)}, 400, ""},
		{"nothing picked", liveReq{body: rmBody(nil, typedPhrase(0), false)}, 400, ""},
	}
	for _, c := range cases {
		code, out := ls.do(t, c.q)
		msg, _ := out["error"].(string)
		if code != c.code || out["ok"] != false || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %d %v", c.name, code, out)
		}
	}
	// A phrase that doesn't match is a decline, not an error: 200,
	// ok true, declined, and nothing moves.
	for _, typed := range []string{"remove 2 items", ""} {
		code, out := ls.do(t, liveReq{body: rmBody([]string{p}, typed, false)})
		note, _ := out["note"].(string)
		if code != 200 || out["ok"] != true || out["declined"] != true || !strings.Contains(note, "remove 1 item") {
			t.Errorf("typed %q: %d %v", typed, code, out)
		}
	}
	if !exists(p) {
		t.Fatal("a rejected request moved the item")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("holding should be empty")
	}
}

// A good request goes through busboy rm (holding, undo batch) and
// Undo puts it back, like busboy undo.
func TestLiveMoveThenUndo(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	ls, items := liveFor(t)
	p := firstRemovable(t, items, ".cache/yarn")
	code, out := ls.do(t, liveReq{body: rmBody([]string{p}, "Remove  1 item", false)})
	if code != 200 || out["ok"] != true || out["batch"] == "" {
		t.Fatalf("move: %d %v", code, out)
	}
	if moved, _ := out["moved"].([]any); len(moved) != 1 || exists(p) {
		t.Fatalf("not moved: %v", out["moved"])
	}
	if bs, _ := clean.Batches(); len(bs) != 1 {
		t.Fatalf("want 1 holding batch, got %d", len(bs))
	}
	code, out = ls.do(t, liveReq{path: "api/undo", body: map[string]any{}})
	if code != 200 || out["ok"] != true || !exists(p) {
		t.Fatalf("undo: %d %v", code, out)
	}
}

// The same refusals as busboy rm: another volume, dependency folders
// without reinstall-ok, items changed since the map, protected paths, and the lock.
func TestLiveRefusals(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	if c, o, e := bb(t, "protect", "~/Library/Caches/foo"); c != 0 {
		t.Fatalf("protect: %d %s %s", c, o, e)
	}
	ls, items := liveFor(t)
	yarn := firstRemovable(t, items, ".cache/yarn")

	refusedWith := func(name string, body map[string]any, want string) {
		t.Helper()
		_, out := ls.do(t, liveReq{body: body})
		raw, _ := json.Marshal(out)
		if out["ok"] == true || !strings.Contains(string(raw), want) {
			t.Errorf("%s: want refusal %q, got %s", name, want, raw)
		}
	}
	// A path outside the map's scan (another volume here) never reaches rm.
	refusedWith("volume", rmBody([]string{"/Volumes/External/anything"}, typedPhrase(1), false), "not in this map's scan")
	refusedWith("protected", rmBody([]string{filepath.Join(f.Home, "Library/Caches/foo")}, typedPhrase(1), false), "protected")

	// changed since the map was made: the item grew after the scan
	os.WriteFile(filepath.Join(yarn, "new.bin"), make([]byte, 250000), 0o644)
	refusedWith("changed", rmBody([]string{yarn}, typedPhrase(1), false), "changed since this map was made")
	if !exists(yarn) {
		t.Fatal("changed item moved")
	}

	// the lock: another busboy clean is running
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	p := firstRemovable(t, items, ".npm/_cacache")
	_, out := ls.do(t, liveReq{body: rmBody([]string{p}, typedPhrase(1), false)})
	unlock()
	if out["ok"] == true || !exists(p) {
		t.Fatalf("moved while another busboy held the lock: %v", out)
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("holding should be empty")
	}
}

// Dependency folders need reinstall_ok, like rm --yes --reinstall-ok.
func TestLiveDependencyFolder(t *testing.T) {
	v := depsFixture(t)
	nm := filepath.Join(v.project, "node_modules")
	ls, _ := liveFor(t)
	if !strings.Contains(strings.Join(depsAmong(&diskmap.Node{Kind: "dir", Children: []*diskmap.Node{{Path: nm, Kind: "dir", Verdict: "review"}}}, nil), ","), "node_modules") {
		t.Error("depsAmong should flag node_modules for the reinstall checkbox")
	}
	_, out := ls.do(t, liveReq{body: rmBody([]string{nm}, typedPhrase(1), false)})
	if out["ok"] == true || !strings.Contains(out["error"].(string), "reinstall") || !exists(nm) {
		t.Fatalf("dependency folder without reinstall_ok: %v", out)
	}
	code, out := ls.do(t, liveReq{body: rmBody([]string{nm}, typedPhrase(1), true)})
	if code != 200 || out["ok"] != true || exists(nm) {
		t.Fatalf("with reinstall_ok: %d %v", code, out)
	}
	if _, out = ls.do(t, liveReq{path: "api/undo", body: map[string]any{}}); out["ok"] != true || !exists(nm) {
		t.Fatalf("undo: %v", out)
	}
}

// An open dev session protects its project here too.
func TestLiveSessionProtects(t *testing.T) {
	v := sessionFixture(t)
	ageProject(t, v.project)
	if c, o, e := bb(t, "start", "feature", "--project", v.project, "--json"); c != 0 {
		t.Fatalf("start %d %s %s", c, o, e)
	}
	ls, _ := liveFor(t)
	nm := filepath.Join(v.project, "node_modules")
	_, out := ls.do(t, liveReq{body: rmBody([]string{nm}, typedPhrase(1), true)})
	raw, _ := json.Marshal(out)
	if out["ok"] == true || !strings.Contains(string(raw), "protected") || !exists(nm) {
		t.Fatalf("session path not protected: %s", raw)
	}
}

// The typed confirmation is the CLI's: "remove N item(s)", any case and spacing.
func TestTypedPhrase(t *testing.T) {
	for _, c := range []struct {
		in string
		n  int
		ok bool
	}{
		{"remove 1 item", 1, true}, {"  Remove   1 ITEM ", 1, true}, {"remove 1 items", 1, true},
		{"remove 3 items", 3, true}, {"remove 2 items", 3, false}, {"yes", 1, false}, {"", 1, false}, {"remove 1 item please", 1, false},
	} {
		if typedMatches(c.in, c.n) != c.ok {
			t.Errorf("typedMatches(%q,%d) != %v", c.in, c.n, c.ok)
		}
	}
	if typedPhrase(1) != "remove 1 item" || typedPhrase(4) != "remove 4 items" {
		t.Error("phrase")
	}
}
