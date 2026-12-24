package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/storage"
)

// stubAuto keeps launchd and Notification Center out of tests.
func stubAuto(t *testing.T) (*[]string, *[]string) {
	t.Helper()
	fake := stubLaunchd(t)
	return &fake.calls, &fake.notes
}

// stubLaunchd installs a fake launchd (and notifier) for one test.
func stubLaunchd(t *testing.T) *fakeLaunchd {
	t.Helper()
	ol, op, on := launchctl, launchctlPrint, autoNotify
	fake := &fakeLaunchd{}
	launchctl = func(a ...string) error {
		fake.calls = append(fake.calls, strings.Join(a, " "))
		return fake.run(a...)
	}
	launchctlPrint = fake.print
	autoNotify = func(title, msg string) error { fake.notes = append(fake.notes, msg); return nil }
	t.Cleanup(func() { launchctl, launchctlPrint, autoNotify = ol, op, on })
	return fake
}

// fakeLaunchd stands in for launchd: bootstrap loads the plist it is given
// (keeping its time), bootout unloads, print answers like launchctl print.
type fakeLaunchd struct {
	calls, notes  []string
	loaded        bool
	plist         []byte
	failBootstrap bool // bootstrap fails (rollback case)
	stuck         bool // bootout "works" but the job stays loaded
	// onBootstrapFail runs when bootstrap fails (to break the rollback).
	onBootstrapFail func()
	// probeFailsAfterBootout: launchd can't be asked once bootout ran.
	probeFailsAfterBootout, bootedOut bool
	noTime                            bool // print says loaded but gives no time
}

func (f *fakeLaunchd) run(a ...string) error {
	if len(a) == 0 {
		return nil
	}
	switch a[0] {
	case "bootstrap":
		if f.failBootstrap {
			f.failBootstrap = false // once: the rollback can load the old job again
			if f.onBootstrapFail != nil {
				f.onBootstrapFail()
			}
			return fmt.Errorf("launchctl bootstrap: Bootstrap failed: 5: Input/output error")
		}
		b, err := os.ReadFile(a[len(a)-1])
		if err != nil {
			return err
		}
		f.loaded, f.plist = true, b
	case "bootout":
		f.bootedOut = true
		if !f.loaded {
			return fmt.Errorf("launchctl bootout: Boot-out failed: 3: No such process")
		}
		if !f.stuck {
			f.loaded = false
		}
	}
	return nil
}

func (f *fakeLaunchd) print(target string) (string, error) {
	if f.probeFailsAfterBootout && f.bootedOut {
		return "", fmt.Errorf("launchctl print: exit status 5: Input/output error")
	}
	if f.loaded && f.noTime {
		return "{\n\tstate = waiting\n}", nil
	}
	if !f.loaded {
		return "Could not find service \"" + autoLabel + "\" in domain for port", fmt.Errorf("exit status 113")
	}
	at := plistTime(f.plist)
	return "{\n\tevent triggers = {\n\t\t\"Hour\" => " + fmt.Sprint(atoiOr(at[:2])) + "\n\t\t\"Minute\" => " + at[3:] + "\n\t}\n}", nil
}

func writeSettings(t *testing.T, home string, s map[string]any) {
	t.Helper()
	os.MkdirAll(filepath.Join(home, ".busboy"), 0o700)
	b, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(home, ".busboy", "settings.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// auto is off by default; on --dry-run prints a valid LaunchAgent and
// changes nothing.
func TestAutoOffByDefaultAndDryRun(t *testing.T) {
	f := cacheFixture(t)
	calls, _ := stubAuto(t)
	_, out, _ := bb(t, "auto", "status", "--json")
	var st autoStatus
	if json.Unmarshal([]byte(out), &st) != nil || st.On || st.Config.Quick || st.Config.Time != "10:00" || st.Config.SafeGB != 1 || st.Config.LowPct != 10 || st.Config.LowGB != 20 {
		t.Fatalf("defaults: %s", out)
	}
	code, out, errb := bb(t, "auto", "on", "--dry-run", "--time", "07:45")
	if code != 0 || !strings.Contains(out, "<string>sh.busboy.auto</string>") || !strings.Contains(out, "<string>run</string>") || !strings.Contains(out, "Dry run: nothing written") {
		t.Fatalf("dry run: %d\n%s\n%s", code, out, errb)
	}
	i := strings.Index(out, "<?xml")
	j := strings.Index(out, "</plist>") + len("</plist>")
	v, err := storage.ParsePlist(out[i:j])
	d, _ := v.(map[string]any)
	cal, _ := d["StartCalendarInterval"].(map[string]any)
	args, _ := d["ProgramArguments"].([]any)
	if err != nil || d["Label"] != "sh.busboy.auto" || len(args) != 3 || args[1] != "auto" || args[2] != "run" || cal == nil {
		t.Fatalf("plist does not parse right: %v %v", err, d)
	}
	if h, m := cal["Hour"], cal["Minute"]; !(h == int64(7) || h == 7.0 || h == 7) || !(m == int64(45) || m == 45.0 || m == 45) {
		t.Fatalf("calendar %v", cal)
	}
	if _, err := os.Stat(filepath.Join(f.Home, "Library/LaunchAgents/sh.busboy.auto.plist")); err == nil || len(*calls) != 0 {
		t.Fatal("dry run wrote the plist or called launchctl")
	}
	if code, _, _ := bb(t, "auto", "on", "--time", "25:00"); code != 2 {
		t.Fatal("bad time accepted")
	}
}

// On/off in a temp HOME write and remove the LaunchAgent and talk to
// launchctl (stubbed); --time is saved as auto_time.
func TestAutoOnOffTempHome(t *testing.T) {
	f := cacheFixture(t)
	calls, _ := stubAuto(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "stats_price_per_gb": 0.02})
	if code, out, e := bb(t, "auto", "on", "--time", "6:30"); code != 0 || !strings.Contains(out, "06:30") {
		t.Fatalf("on: %d %s %s", code, out, e)
	}
	pl := filepath.Join(f.Home, "Library/LaunchAgents/sh.busboy.auto.plist")
	b, err := os.ReadFile(pl)
	if err != nil || !strings.Contains(string(b), "<integer>6</integer>") || !strings.Contains(string(b), "<integer>30</integer>") {
		t.Fatalf("plist: %v %s", err, b)
	}
	if strings.Join(*calls, "|") != "bootout gui/"+strconv.Itoa(os.Getuid())+"/sh.busboy.auto|bootstrap gui/"+strconv.Itoa(os.Getuid())+" "+pl {
		t.Fatalf("launchctl calls: %v", *calls)
	}
	s, _ := os.ReadFile(filepath.Join(f.Home, ".busboy/settings.json"))
	if !strings.Contains(string(s), "\"auto_time\": \"06:30\"") || !strings.Contains(string(s), "stats_price_per_gb") {
		t.Fatalf("settings: %s", s)
	}
	if _, out, _ := bb(t, "auto", "status"); !strings.Contains(out, "is on") {
		t.Fatalf("status: %s", out)
	}
	if code, _, _ := bb(t, "auto", "off"); code != 0 {
		t.Fatal("off")
	}
	if _, err := os.Stat(pl); err == nil {
		t.Fatal("plist still there after off")
	}
}

// A run notifies over the threshold and writes a summary; without
// auto_quick it moves nothing. --dry-run sends and writes nothing.
func TestAutoRunNotifiesOnly(t *testing.T) {
	f := cacheFixture(t)
	_, notes := stubAuto(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_notify_safe_gb": 0.0001})
	code, out, _ := bb(t, "auto", "run", "--dry-run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || r.SafeBytes <= 0 || r.Notification == "" || r.Notified || len(*notes) != 0 {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".busboy/auto/last.json")); err == nil {
		t.Fatal("dry run wrote a summary")
	}
	code, out, _ = bb(t, "auto", "run", "--json")
	if json.Unmarshal([]byte(out), &r) != nil || code != 0 || !r.Notified || len(*notes) != 1 || !strings.Contains((*notes)[0], "safe to clear") || r.Quick != nil {
		t.Fatalf("run: %d %s %v", code, out, *notes)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".busboy/auto/last.json")); err != nil {
		t.Fatal("no summary")
	}
	if !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("a run without auto_quick moved something")
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("holding should be empty")
	}
}

// auto_quick moves only safe-to-clear items (undoable), never review
// items or dependency folders, keeps what is in holding, and respects protection.
func TestAutoQuickOnlySafe(t *testing.T) {
	f := cacheFixture(t)
	stubAuto(t)
	noRecentProtection(t, f)
	nm := filepath.Join(f.Home, "code", "app", "node_modules")
	os.MkdirAll(filepath.Join(nm, "x"), 0o755)
	os.WriteFile(filepath.Join(nm, "x", "i.js"), make([]byte, 90000), 0o644)
	os.WriteFile(filepath.Join(f.Home, "code", "app", "package-lock.json"), []byte("{}"), 0o644)
	ageAll(t, filepath.Join(f.Home, "code"), 60)
	// something already in holding stays there (auto never empties holding)
	if c, o, e := bb(t, "rm", "~/.bun/install/cache", "--yes", "--json"); c != 0 {
		t.Fatalf("pre-hold: %d %s %s", c, o, e)
	}
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true, "auto_empty_expired": true, "holding_days": -1})
	if c, o, e := bb(t, "protect", "~/.npm/_cacache"); c != 0 {
		t.Fatalf("protect %d %s %s", c, o, e)
	}
	for _, p := range []string{".cache/yarn", ".npm/_cacache"} {
		if !exists(filepath.Join(f.Home, p)) {
			t.Fatalf("fixture lacks %s", p)
		}
	}
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || r.Quick == nil || r.Quick.Error != "" || r.Quick.Moved == 0 {
		t.Fatalf("auto quick: %d %s", code, out)
	}
	if exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("removable cache was not moved")
	}
	if !exists(nm) {
		t.Fatal("auto_quick moved a dependency folder")
	}
	if !exists(filepath.Join(f.Home, ".npm/_cacache")) {
		t.Fatal("auto_quick moved a protected path")
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatalf("want the earlier batch kept plus one new batch, got %d", len(bs))
	}
	if c, _, _ := bb(t, "undo"); c != 0 || !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("bb undo did not bring back what auto_quick moved")
	}
}

// auto_quick waits for the lock like every other move. The lock is
// taken before the scan and plan, so a held lock stops the run early.
func TestAutoQuickRespectsLock(t *testing.T) {
	f := cacheFixture(t)
	stubAuto(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "auto_quick": true})
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	code, out, _ := bb(t, "auto", "run", "--json")
	var r autoRun
	if json.Unmarshal([]byte(out), &r) != nil || code != 1 || r.OK || !strings.Contains(r.Error, "another busboy") || (r.Quick != nil && r.Quick.Moved != 0) {
		t.Fatalf("locked run: %d %s", code, out)
	}
	if !exists(filepath.Join(f.Home, ".cache/yarn")) {
		t.Fatal("moved while locked")
	}
}

// fakeVolume stands in for a mounted other volume (a temp folder): tests never
// probe or walk real mounts.
func fakeVolume(t *testing.T) string {
	t.Helper()
	mnt := t.TempDir()
	os.MkdirAll(filepath.Join(mnt, "Movies"), 0o755)
	os.WriteFile(filepath.Join(mnt, "Movies", "a.mov"), make([]byte, 300000), 0o644)
	os.MkdirAll(filepath.Join(mnt, "proj", "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(mnt, "proj", "node_modules", "x", "i.js"), make([]byte, 50000), 0o644)
	old := probeVolumes
	probeVolumes = func(context.Context) ([]storage.Volume, []storage.APFSVolume, []string) {
		return []storage.Volume{{Name: "Macintosh HD", Mount: "/", Boot: true, Kind: "internal", Capacity: 500e9, Used: 200e9, Free: 300e9},
			{Name: "Ext", Mount: mnt, Kind: "external", Capacity: 2e12, Used: 1e9, Free: 2e12 - 1e9}}, nil, nil
	}
	t.Cleanup(func() { probeVolumes = old })
	return mnt
}

// volumes are capacity-only until allowed; allow/deny edit settings and
// refuse things that aren't mounted volumes.
func TestVolumesAllowDeny(t *testing.T) {
	f := cacheFixture(t)
	mnt := fakeVolume(t)
	_, out, _ := bb(t, "volumes", "--json")
	if !strings.Contains(out, `"state": "capacity only"`) || strings.Contains(out, `"allowed": true`) {
		t.Fatalf("default: %s", out)
	}
	if c, _, e := bb(t, "volumes", "allow", "/"); c != 2 || !strings.Contains(e, "always") {
		t.Fatalf("allow /: %d %s", c, e)
	}
	if c, _, e := bb(t, "volumes", "allow", filepath.Join(mnt, "Movies")); c != 2 || !strings.Contains(e, "isn't a mounted volume") {
		t.Fatalf("allow a folder: %d %s", c, e)
	}
	if c, o, e := bb(t, "volumes", "allow", mnt); c != 0 || !strings.Contains(o, "report only") {
		t.Fatalf("allow: %d %s %s", c, o, e)
	}
	s, _ := os.ReadFile(filepath.Join(f.Home, ".busboy/settings.json"))
	if !strings.Contains(string(s), mnt) {
		t.Fatalf("settings: %s", s)
	}
	if _, out, _ = bb(t, "volumes"); !strings.Contains(out, "allowed (report only)") {
		t.Fatalf("list: %s", out)
	}
	if c, _, _ := bb(t, "volumes", "deny", mnt); c != 0 {
		t.Fatal("deny")
	}
	if _, out, _ = bb(t, "volumes", "--json"); strings.Contains(out, `"allowed": true`) {
		t.Fatalf("still allowed: %s", out)
	}
}

func TestListCommandsRejectPositionals(t *testing.T) {
	cacheFixture(t)
	for _, args := range [][]string{
		{"volumes", "bogus"},
		{"volumes", "--", "bogus"}, {"scan", "bogus"}, {"storage", "bogus"}, {"history", "bogus"},
		{"status", "bogus"}, {"paths", "bogus"}, {"stats", "bogus"}, {"docker", "bogus"},
		{"now", "bogus"}, {"review", "bogus"}, {"quick", "bogus"}, {"quick", "--dry-run", "bogus"},
		{"check", "bogus"}, {"check", "--", "--json"},
		{"auto", "status", "bogus"},
	} {
		cmd := args[0]
		if cmd == "auto" {
			cmd = "auto status"
		}
		code, out, errOut := bb(t, args...)
		want := prog() + " " + cmd + ": unexpected argument " + strconv.Quote(args[len(args)-1]) + "\n" + usageText(cmd)
		if code != 2 || out != "" || errOut != want {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{
		{"volumes", "--json", "bogus"}, {"volumes", "bogus", "--json"},
		{"check", "bogus", "--json"}, {"now", "--json", "bogus"}, {"review", "bogus", "--json"},
	} {
		code, out, errOut := bb(t, args...)
		var result map[string]any
		if err := json.Unmarshal([]byte(out), &result); err != nil || code != 2 || errOut != "" ||
			result["schema"] != "busboy."+args[0]+".v1" || result["ok"] != false || result["error"] != "unexpected positional argument" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}

// An allowed volume is walked by scan and storage as report only, map
// walks it without verdicts or actions, and cleanup there is refused.
func TestAllowedVolumeIsReportOnly(t *testing.T) {
	f := cacheFixture(t)
	noRecentProtection(t, f)
	mnt := fakeVolume(t)
	if c, out, e := bb(t, "map", "/Volumes/busboy-test-not-allowed", "--json"); c != 2 || e != "" || !strings.Contains(out, "volumes allow") || !strings.Contains(out, `"ok": false`) {
		t.Fatalf("map of a not-allowed volume: %d %s %s", c, out, e)
	}
	if c, _, e := bb(t, "map", "/Volumes/busboy-test-not-allowed"); c != 2 || !strings.Contains(e, "volumes allow") {
		t.Fatalf("map of a not-allowed volume, text: %d %s", c, e)
	}
	writeSettings(t, f.Home, map[string]any{"protect_days": -1, "volumes": []string{mnt}})
	code, out, _ := bb(t, "scan", "--json")
	var sc struct {
		Other []storage.VolumeTop `json:"other_volumes"`
	}
	if json.Unmarshal([]byte(out), &sc) != nil || len(sc.Other) != 1 || sc.Other[0].Mount != mnt || len(sc.Other[0].Top) == 0 || sc.Other[0].Top[0].Name != "Movies" {
		t.Fatalf("scan other_volumes: %d %.400s", code, out)
	}
	if _, out, _ = bb(t, "scan"); !strings.Contains(out, "Other volumes (report only)") || !strings.Contains(out, "coming later") {
		t.Fatalf("scan text lacks the report-only section")
	}
	code, out, e := bb(t, "map", mnt, "--json")
	if code != 0 || !strings.Contains(e, "Report only") || strings.Contains(out, `"verdict"`) {
		t.Fatalf("map allowed volume: %d %s %.300s", code, e, out)
	}
	for _, p := range []string{filepath.Join(mnt, "Movies"), filepath.Join(mnt, "proj", "node_modules")} {
		code, out, _ := bb(t, "rm", p, "--yes", "--reinstall-ok", "--json")
		if code == 0 || !strings.Contains(out, "coming later") || !exists(p) {
			t.Fatalf("rm on another volume: %d %s", code, out)
		}
	}
	// bb storage marks it allowed and lists what's at its top
	code, out, _ = bb(t, "storage", "--json")
	var st storage.Report
	if json.Unmarshal([]byte(out), &st) != nil {
		t.Fatalf("storage json: %d", code)
	}
	found := false
	for _, v := range st.Volumes {
		if v.Mount == mnt {
			found = v.Allowed && len(v.Top) > 0
		}
	}
	if !found {
		t.Fatalf("storage lacks the allowed volume's top folders: %.500s", out)
	}
}

// auto status and the volumes list are read-only info tools; there is
// no tool that turns auto on, allows a volume, or cleans anything.
func TestMCPReadOnlyInfo(t *testing.T) {
	f := cacheFixture(t)
	mnt := fakeVolume(t)
	writeSettings(t, f.Home, map[string]any{"volumes": []string{mnt}})
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(fakeDeps(t, t.TempDir())).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, _ := cs.ListTools(ctx, nil)
	for _, tl := range tools.Tools {
		for _, bad := range []string{"auto_on", "auto_off", "auto_run", "allow", "deny", "clean", "rm", "empty"} {
			if tl.Name == bad || (strings.HasPrefix(tl.Name, bad+"_") && tl.Name != "clean_plan") { // clean_plan is the dry-run plan
				t.Fatalf("write tool exposed: %s", tl.Name)
			}
		}
	}
	for name, want := range map[string]string{"auto_status": "busboy auto is off", "volumes": "allowed (report only)"} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, err, res)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, want) {
			t.Fatalf("%s text: %s", name, txt)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Home, "Library/LaunchAgents/sh.busboy.auto.plist")); err == nil {
		t.Fatal("MCP turned auto on")
	}
}

func atoiOr(s string) int { n, _ := strconv.Atoi(s); return n }
