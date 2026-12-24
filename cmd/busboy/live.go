package main

// live.go: the map page served from 127.0.0.1 while busboy map runs, so the
// items busboy marks removable (or "needs review") can be moved to holding
// from the browser. Every move goes through runRm, the same code as
// "busboy rm --yes --json", so holding, undo, the dependency-folder rule, the
// /Volumes refusal, changed-since-the-scan checks, protected and session paths
// and the lock all apply unchanged. Static --html shares and the MCP view
// never carry any of this: their pages get live = null and draw no buttons.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/deps"
	"github.com/burgoa-labs/busboy/internal/diskmap"
)

// liveConfig is what the page learns about the live session.
type liveConfig struct {
	API     string   `json:"api"`
	Token   string   `json:"token"`
	Actions bool     `json:"actions"` // false when the map was made without the safety scan
	Deps    []string `json:"deps"`    // dependency folders among the actionable items
	Holding string   `json:"holding"`
	// HoldingDays is holding_days as configured.
	HoldingDays int `json:"holding_days"`
}

// liveServer serves one map page and its two actions on 127.0.0.1.
type liveServer struct {
	URL   string
	token string
	host  string // "127.0.0.1:port", the only Host and Origin accepted
	srv   *http.Server
	page  []byte
	mover *mapMover
}

// mapMover turns map paths into busboy rm calls. ids are the review ids from
// the scan the map was drawn from: an item that changed since then no longer
// matches its id, so rm refuses it.
type mapMover struct {
	mu  sync.Mutex
	ids map[string]string
	// batches are the holding batches this map made, newest last. Undo only
	// puts back these, so a repeated or replayed Undo can't reach a batch that
	// bb quick, auto or another map made.
	batches []string
	// scanArgs are the map's own --config and --roots, passed to rm so its
	// re-scan uses the same rules and roots as the map.
	scanArgs []string
}

// mapScanArgs are the --config and --roots of the busboy map running now.
var mapScanArgs []string

func newMapMover(items []core.Item) *mapMover {
	ids := map[string]string{}
	for _, it := range core.LiveItemsByPath(items) {
		ids[it.Path] = clean.ReviewID(it.Path, it.Fingerprint)
	}
	return &mapMover{ids: ids, scanArgs: append([]string{}, mapScanArgs...)}
}

// rmResult is busboy rm's JSON (schema busboy.rm.v1), plus its exit code.
type rmResult struct {
	Code    int              `json:"code"`
	OK      bool             `json:"ok"`
	Error   string           `json:"error,omitempty"`
	Batch   string           `json:"batch,omitempty"`
	Bytes   int64            `json:"bytes"`
	Moved   []clean.Entry    `json:"moved"`
	Skipped []map[string]any `json:"skipped,omitempty"`
	Refused []refusal        `json:"refused"`
	Undo    string           `json:"undo,omitempty"`
}

// typedPhrase is the confirmation busboy asks for: "remove 3 items".
func typedPhrase(n int) string { return fmt.Sprintf("remove %d %s", n, plural(n, "item")) }

// typedMatches applies typedConfirm's rule: case and extra spaces don't
// matter, and "remove 1 items" is accepted too.
func typedMatches(got string, n int) bool {
	g := strings.Join(strings.Fields(strings.ToLower(got)), " ")
	return n > 0 && (g == typedPhrase(n) || g == fmt.Sprintf("remove %d items", n))
}

var errBadPath = errors.New("paths must be absolute")

// remove moves paths to holding exactly as "busboy rm <ids> --yes --json"
// would (plus --reinstall-ok only when the person ticked it).
func (mv *mapMover) remove(paths []string, reinstallOK bool) (rmResult, error) {
	if len(paths) == 0 || len(paths) > 500 {
		return rmResult{}, errors.New("pick between 1 and 500 items")
	}
	args := []string{"rm"}
	back := map[string]string{}
	var notInScan []refusal
	for _, p := range paths {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return rmResult{}, errBadPath
		}
		if id, ok := mv.ids[p]; ok {
			args = append(args, id)
			back[id] = p
		} else {
			notInScan = append(notInScan, refusal{Arg: p, Path: p, Why: "not in this map's scan; run busboy map again"})
		}
	}
	// Only paths in this map's scan move from it, and one refused
	// pick moves nothing.
	if len(notInScan) > 0 {
		return rmResult{Code: 1, OK: false, Error: "nothing moved: " + plural(len(notInScan), "pick") + " not in this map's scan",
			Moved: []clean.Entry{}, Refused: notInScan}, nil
	}
	args = append(args, "--yes", "--json")
	args = append(args, mv.scanArgs...)
	if reinstallOK {
		args = append(args, "--reinstall-ok")
	}
	mv.mu.Lock()
	defer mv.mu.Unlock()
	var out bytes.Buffer
	code := run(args, &out, io.Discard)
	var res rmResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return rmResult{}, fmt.Errorf("busboy rm: %s", strings.TrimSpace(out.String()))
	}
	res.Code = code
	if res.Batch != "" && len(res.Moved) > 0 {
		mv.batches = append(mv.batches, res.Batch)
	}
	for i, r := range res.Refused {
		if p, ok := back[r.Arg]; ok {
			res.Refused[i].Arg, res.Refused[i].Path = p, p
			if strings.HasPrefix(r.Why, "unknown id") {
				res.Refused[i].Why = "changed since this map was made; run busboy map again"
			}
		}
	}
	if res.Moved == nil {
		res.Moved = []clean.Entry{}
	}
	if res.Refused == nil {
		res.Refused = []refusal{}
	}
	return res, nil
}

// undo is busboy undo --batch ID --json for the batch the page names (the
// one its move made), and only for a batch this map made: a move in another
// tab never changes which batch Undo restores. With no batch named,
// the newest batch this map made.
func (mv *mapMover) undo(batch ...string) json.RawMessage {
	mv.mu.Lock()
	defer mv.mu.Unlock()
	want := ""
	if len(batch) > 0 {
		want = batch[0]
	}
	idx := -1
	for i, b := range mv.batches {
		if b == want || (want == "" && i == len(mv.batches)-1) {
			idx = i
		}
	}
	if idx < 0 {
		msg := "nothing this map moved is in holding; " + prog() + " undo puts back the newest batch"
		if want != "" {
			msg = "batch " + want + " was not made by this map; " + prog() + " undo " + want + " puts it back"
		}
		b, _ := json.Marshal(map[string]any{"schema": "busboy.undo.v1", "ok": false, "batch": want, "restored": []any{}, "failed": []any{}, "error": msg})
		return b
	}
	id := mv.batches[idx]
	var out bytes.Buffer
	run([]string{"undo", "--batch", id, "--json"}, &out, io.Discard)
	var r struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(out.Bytes(), &r) == nil && (r.OK || strings.Contains(r.Error, "no longer in holding")) {
		mv.batches = append(mv.batches[:idx], mv.batches[idx+1:]...)
	}
	return json.RawMessage(bytes.TrimSpace(out.Bytes()))
}

// wait blocks until no move or undo is in flight.
func (mv *mapMover) wait() {
	mv.mu.Lock()
	mv.mu.Unlock()
}

func newToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// depsAmong lists the dependency folders the page might offer to move.
func depsAmong(n *diskmap.Node, out []string) []string {
	if n == nil {
		return out
	}
	if n.Verdict != "" && n.Path != "" && deps.Is(n.Path) {
		out = append(out, n.Path)
	}
	for _, c := range n.Children {
		out = depsAmong(c, out)
	}
	return out
}

// startLive serves the map on a random 127.0.0.1 port. The token is in the
// page URL and must come back on every POST; Close stops it.
func startLive(m *diskmap.Map, items []core.Item, start string) (*liveServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ls := &liveServer{token: newToken(), host: ln.Addr().String(), mover: newMapMover(items)}
	ls.URL = "http://" + ls.host + "/" + ls.token + "/"
	cfg := liveConfig{API: "/" + ls.token + "/api", Token: ls.token, Actions: items != nil, Deps: depsAmong(m.Tree, []string{}), Holding: clean.HoldingRoot(), HoldingDays: loadSettings().HoldingDays}
	old := m.Start
	m.Start = start
	var b bytes.Buffer
	err = diskmap.RenderLiveHTML(&b, m, cfg)
	m.Start = old
	if err != nil {
		ln.Close()
		return nil, err
	}
	ls.page = b.Bytes()
	ls.srv = &http.Server{Handler: ls, ReadHeaderTimeout: 5 * time.Second}
	go ls.srv.Serve(ln)
	return ls, nil
}

// Close stops the server; the page's buttons stop working. It stops taking
// requests, lets a move or undo already running finish (up to a minute), then
// waits for the mover, so busboy never exits halfway through a move.
func (ls *liveServer) Close() {
	if ls == nil || ls.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := ls.srv.Shutdown(ctx); err != nil {
		ls.srv.Close()
	}
	if ls.mover != nil {
		ls.mover.wait()
	}
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (ls *liveServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Host must be exactly our address: stops DNS rebinding.
	if r.Host != ls.host {
		writeJSONStatus(w, http.StatusMisdirectedRequest, map[string]any{"ok": false, "error": "bad host"})
		return
	}
	base := "/" + ls.token + "/"
	switch {
	case r.Method == http.MethodGet && r.URL.Path == base:
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Write(ls.page)
	case r.Method == http.MethodPost && (r.URL.Path == base+"api/rm" || r.URL.Path == base+"api/undo"):
		ls.api(w, r, strings.TrimPrefix(r.URL.Path, base+"api/"))
	default:
		http.NotFound(w, r)
	}
}

func (ls *liveServer) api(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Header.Get("Origin") != "http://"+ls.host {
		writeJSONStatus(w, http.StatusForbidden, map[string]any{"ok": false, "error": "bad origin"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Session-Token")), []byte(ls.token)) != 1 {
		writeJSONStatus(w, http.StatusForbidden, map[string]any{"ok": false, "error": "bad token"})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSONStatus(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "send JSON"})
		return
	}
	var req struct {
		Paths       []string `json:"paths"`
		Confirm     string   `json:"confirm"`
		ReinstallOK bool     `json:"reinstall_ok"`
		Batch       string   `json:"batch"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad request"})
		return
	}
	if kind == "undo" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(ls.mover.undo(req.Batch))
		return
	}
	if len(req.Paths) > 0 && !typedMatches(req.Confirm, len(req.Paths)) {
		// A phrase that doesn't match is a decline, as at the terminal: nothing moves, and it is not an error.
		writeJSONStatus(w, http.StatusOK, map[string]any{"ok": true, "declined": true, "moved": []any{}, "skipped": []any{}, "refused": []any{},
			"note": "That didn't match the phrase \"" + typedPhrase(len(req.Paths)) + "\", so nothing moved."})
		return
	}
	res, err := ls.mover.remove(req.Paths, req.ReinstallOK)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSONStatus(w, http.StatusOK, res)
}

// liveHash opens the page at a folder (the page reads #path=).
func liveHash(start string) string {
	if start == "" {
		return ""
	}
	return "#path=" + url.PathEscape(start)
}

// serveLiveMap is busboy map --open at a terminal: serve the page, open it,
// and keep serving until Enter or Ctrl+C.
func serveLiveMap(m *diskmap.Map, items []core.Item, stdout, stderr io.Writer) int {
	ls, err := startLive(m, items, "")
	if err != nil {
		printErr(stderr, err)
		return 1
	}
	defer ls.Close()
	if err := openTarget(ls.URL); err != nil {
		printErr(stderr, err)
	}
	fmt.Fprintln(stdout, "Live map: "+ls.URL)
	fmt.Fprintln(stdout, "Moves to holding work from the page while this runs (only from this Mac). Press Enter or Ctrl+C to stop.")
	// Ctrl+C stops the server the same way Enter does: a move already running
	// finishes first (ls.Close waits for it) instead of dying halfway.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	enter := make(chan struct{})
	go func() {
		defer recordGoroutinePanic()
		bufio.NewReader(stdin).ReadString('\n')
		close(enter)
	}()
	select {
	case <-enter:
	case <-sig:
	}
	return 0
}
