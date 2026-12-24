package categories_test

import (
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/output"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// The npm cache with block_if_running [npm, node]: processes working inside
// the folder (LIVE_SESSION) and processes that only match by name
// (APP_RUNNING) are separate reasons, so every node process on the Mac is not
// counted as "using this". Both still block: the item stays Keep.

const npmCfg = "version: 1\ncategories:\n- {id: caches.npm, safety_class: S1, verdict: removable, block_if_running: [npm, node], match: {paths: [\"HOME/.npm/_cacache\"], type: dir}}\n"

func npmItem(t *testing.T, procs func(cache string) []core.Proc) core.Item {
	t.Helper()
	f := testfix.New(t)
	cache := filepath.Join(f.Home, ".npm", "_cacache")
	f.Write(cache, "index-v5/x", "c")
	f.Procs.Procs = procs(cache)
	it, ok := scan(t, f, npmCfg)[cache]
	if !ok {
		t.Fatal("npm cache not found")
	}
	for i := range it.Reasons {
		it.Reasons[i].Message = i18n.T("en", "reason."+it.Reasons[i].Code, it.Reasons[i].Args)
	}
	return it
}

func reason(it core.Item, code string) (core.Reason, bool) {
	for _, r := range it.Reasons {
		if r.Code == code {
			return r, true
		}
	}
	return core.Reason{}, false
}

func TestLiveSplitInsideOnly(t *testing.T) {
	it := npmItem(t, func(cache string) []core.Proc {
		return []core.Proc{{PID: 11, Cmd: "/usr/bin/vim", Cwd: filepath.Join(cache, "index-v5")}}
	})
	if it.Verdict != core.Keep {
		t.Fatalf("verdict %s %v", it.Verdict, it.Codes())
	}
	r, ok := reason(it, core.LiveSession)
	if !ok || it.Has(core.AppRunning) {
		t.Fatalf("want only LIVE_SESSION: %v", it.Codes())
	}
	if r.Message != "1 process is working inside this" {
		t.Fatalf("message %q", r.Message)
	}
	if w := output.Why(it); w != "1 process is working inside this" {
		t.Fatalf("why %q", w)
	}
}

func TestLiveSplitNameMatchOnly(t *testing.T) {
	it := npmItem(t, func(string) []core.Proc {
		var ps []core.Proc
		for i := 0; i < 16; i++ {
			ps = append(ps, core.Proc{PID: 100 + i, Cmd: "/opt/homebrew/bin/node", Cwd: "/"})
		}
		return append(ps, core.Proc{PID: 200, Cmd: "zsh", Cwd: "/"})
	})
	if it.Verdict != core.Keep {
		t.Fatalf("name match must still block: %s %v", it.Verdict, it.Codes())
	}
	r, ok := reason(it, core.AppRunning)
	if !ok || it.Has(core.LiveSession) {
		t.Fatalf("want only APP_RUNNING: %v", it.Codes())
	}
	want := "npm or node is running, so busboy won't clear this cache until it stops"
	if r.Message != want || r.Args["count"] != "16" || len(r.Evidence) != 16 {
		t.Fatalf("got %q count=%s evidence=%d", r.Message, r.Args["count"], len(r.Evidence))
	}
	if w := output.Why(it); w != want {
		t.Fatalf("why %q", w)
	}
}

func TestLiveSplitBoth(t *testing.T) {
	it := npmItem(t, func(cache string) []core.Proc {
		return []core.Proc{
			{PID: 11, Cmd: "/usr/bin/vim", Cwd: cache},
			{PID: 12, Cmd: "/bin/zsh", Cwd: filepath.Join(cache, "index-v5")},
			{PID: 13, Cmd: "npm", Cwd: "/tmp"},
		}
	})
	if it.Verdict != core.Keep {
		t.Fatalf("verdict %s %v", it.Verdict, it.Codes())
	}
	in, ok1 := reason(it, core.LiveSession)
	app, ok2 := reason(it, core.AppRunning)
	if !ok1 || !ok2 {
		t.Fatalf("want both reasons: %v", it.Codes())
	}
	if in.Message != "2 processes are working inside this" || in.Args["count"] != "2" {
		t.Fatalf("inside %q", in.Message)
	}
	if app.Args["count"] != "1" || app.Evidence[0] != "13 npm" {
		t.Fatalf("app %v %v", app.Args, app.Evidence)
	}
	want := "2 processes are working inside this · npm or node is running, so busboy won't clear this cache until it stops"
	if w := output.Why(it); w != want {
		t.Fatalf("why %q", w)
	}
	// The fingerprint still lists every pid (clean re-checks them).
	if len(it.Fingerprint.LiveProcs) != 3 {
		t.Fatalf("live procs %v", it.Fingerprint.LiveProcs)
	}
}

func TestLiveSplitNoProcs(t *testing.T) {
	it := npmItem(t, func(string) []core.Proc { return []core.Proc{{PID: 1, Cmd: "launchd", Cwd: "/"}} })
	if it.Has(core.LiveSession) || it.Has(core.AppRunning) {
		t.Fatalf("nothing running: %v", it.Codes())
	}
}
