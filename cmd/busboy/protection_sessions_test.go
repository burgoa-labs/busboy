package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// sessionFixture: HOME with a safe bun cache, an old yarn cache inside a git project, and review logs.
type sessionWorld struct {
	f       *testfix.Fix
	project string
}

func sessionFixture(t *testing.T) *sessionWorld {
	t.Helper()
	f := testfix.New(t)
	put := func(rel string, n int) {
		p := filepath.Join(f.Home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".bun/install/cache/a", 300000)
	proj := filepath.Join(f.Home, "code", "app")
	os.MkdirAll(proj, 0o755)
	git := func(args ...string) {
		c := exec.Command("git", append([]string{"-C", proj}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(proj, "README.md"), []byte("app"), 0o644)
	os.WriteFile(filepath.Join(proj, ".gitignore"), []byte("node_modules/\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "init")
	put("code/app/node_modules/.cache/x", 200000)
	old := time.Now().Add(-5 * 24 * time.Hour)
	os.Chtimes(filepath.Join(proj, "node_modules/.cache/x"), old, old)
	os.Chtimes(filepath.Join(proj, "node_modules/.cache"), old, old)
	t.Setenv("NO_COLOR", "1")
	stdinTTY = func() bool { return false }
	t.Cleanup(func() {
		stdinTTY = func() bool { fi, err := os.Stdin.Stat(); return err == nil && fi.Mode()&os.ModeCharDevice != 0 }
	})
	return &sessionWorld{f: f, project: proj}
}

func gitCommitAt(t *testing.T, dir string, when time.Time) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, "README.md"), []byte(when.String()), 0o644)
	d := when.Format(time.RFC3339)
	c := exec.Command("git", "-C", dir, "commit", "-qam", "later")
	c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+d, "GIT_COMMITTER_DATE="+d)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("commit: %s", out)
	}
}

// ageProject makes the project look untouched for 60 days.
func ageProject(t *testing.T, proj string) {
	t.Helper()
	old := time.Now().Add(-60 * 24 * time.Hour)
	gitCommitAt(t, proj, old)
	filepath.Walk(proj, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

func reviewTier(t *testing.T, suffix string) (string, string) {
	t.Helper()
	code, out, errb := bb(t, "review", "--json")
	if code != 0 {
		t.Fatalf("review %d %s %s", code, out, errb)
	}
	var r struct {
		Items []struct {
			N    int    `json:"n"`
			ID   string `json:"id"`
			Tier string `json:"tier"`
			Path string `json:"path"`
		} `json:"items"`
	}
	json.Unmarshal([]byte(out), &r)
	for _, it := range r.Items {
		if strings.HasSuffix(it.Path, suffix) {
			return it.Tier, it.ID
		}
	}
	t.Fatalf("no item %s in %s", suffix, out)
	return "", ""
}

func TestRecentCommitsProtect(t *testing.T) {
	v := sessionFixture(t)
	tier, id := reviewTier(t, "node_modules/.cache")
	if tier != "protected" {
		t.Fatalf("recent project: tier %s", tier)
	}
	code, out, _ := bb(t, "rm", id, "--yes", "--json")
	if code == 0 || !strings.Contains(out, "protected") {
		t.Fatalf("rm --yes on protected: %d %s", code, out)
	}
	code, out, _ = bb(t, "rm", id, "--yes", "--override-protection", "--json")
	if code == 0 || !strings.Contains(out, "only works for a person") {
		t.Fatalf("override without a terminal: %d %s", code, out)
	}
	code, out, _ = bb(t, "clean", v.project+"/node_modules/.cache", "--yes")
	if _, err := os.Stat(filepath.Join(v.project, "node_modules/.cache")); err != nil {
		t.Fatalf("clean moved a protected item (exit %d): %s", code, out)
	}
	if bs, _ := clean.Batches(); len(bs) != 0 {
		t.Fatal("holding should be empty")
	}
	bb(t, "quick", "--yes")
	if _, err := os.Stat(filepath.Join(v.project, "node_modules/.cache")); err != nil {
		t.Fatal("quick moved a protected item")
	}
	// Old project: no longer protected.
	ageProject(t, v.project)
	if tier, _ := reviewTier(t, "app/node_modules"); tier == "protected" {
		t.Fatal("a project untouched for 60 days should not be protected")
	}
}

func TestPinnedProtection(t *testing.T) {
	sessionFixture(t)
	ageProject(t, filepath.Join(os.Getenv("HOME"), "code", "app"))
	if code, out, e := bb(t, "protect", "~/.bun/install/cache"); code != 0 {
		t.Fatalf("protect %d %s %s", code, out, e)
	}
	if tier, _ := reviewTier(t, "install/cache"); tier != "protected" {
		t.Fatalf("pinned tier %s", tier)
	}
	code, out, errb := bb(t, "rm", "~/.bun/install/cache", "--yes")
	out += errb
	if code == 0 || !strings.Contains(out, "protected") {
		t.Fatalf("rm pinned: %d %s", code, out)
	}
	_, out, _ = bb(t, "protect", "--list")
	if !strings.Contains(out, ".bun/install/cache") {
		t.Fatalf("list: %s", out)
	}
	if code, _, _ := bb(t, "unprotect", "~/.bun/install/cache"); code != 0 {
		t.Fatal("unprotect")
	}
	if tier, _ := reviewTier(t, "install/cache"); tier == "protected" {
		t.Fatal("still protected after unprotect")
	}
}

func TestSessionsAndProtection(t *testing.T) {
	v := sessionFixture(t)
	ageProject(t, v.project)
	code, out, e := bb(t, "start", "feature", "--project", v.project, "--json")
	if code != 0 {
		t.Fatalf("start %d %s %s", code, out, e)
	}
	var st struct {
		OK      bool   `json:"ok"`
		Project string `json:"project"`
	}
	if json.Unmarshal([]byte(out), &st) != nil || !st.OK || st.Project == "" {
		t.Fatalf("start json %s", out)
	}
	if tier, _ := reviewTier(t, "app/node_modules"); tier != "protected" {
		t.Fatalf("open session should protect the project, tier %s", tier)
	}
	_, out, _ = bb(t, "now")
	if !strings.Contains(out, "Open sessions") {
		t.Fatalf("now lacks open sessions:\n%s", out)
	}
	_, out, _ = bb(t, "status")
	if !strings.Contains(out, "Open dev sessions") {
		t.Fatalf("status lacks open sessions:\n%s", out)
	}
	// The session adds build output in the project and a cache outside it:
	// only the project's change is reported.
	projectArtifact(t, v.project, 150000)
	ageProject(t, v.project)
	os.MkdirAll(filepath.Join(v.f.Home, ".cache", "yarn"), 0o755)
	os.WriteFile(filepath.Join(v.f.Home, ".cache", "yarn", "a"), make([]byte, 150000), 0o644)
	code, out, e = bb(t, "check", "--project", v.project, "--json")
	if code != 0 {
		t.Fatalf("check %d %s %s", code, out, e)
	}
	var ck struct {
		Open    bool `json:"session_open"`
		Changes []struct {
			Path   string `json:"path"`
			Change string `json:"change"`
		} `json:"changes"`
		Free int64 `json:"free_bytes"`
	}
	if json.Unmarshal([]byte(out), &ck) != nil || !ck.Open || ck.Free <= 0 {
		t.Fatalf("check json %s", out)
	}
	found := false
	for _, c := range ck.Changes {
		if strings.HasSuffix(c.Path, "app/.next") && c.Change == "new" {
			found = true
		}
		if strings.HasSuffix(c.Path, ".cache/yarn") {
			t.Fatalf("check reported a change outside the project: %s", out)
		}
	}
	if !found {
		t.Fatalf("check missed the new build output: %s", out)
	}
	code, out, e = bb(t, "done", "--project", v.project, "--json")
	if code != 0 {
		t.Fatalf("done %d %s %s", code, out, e)
	}
	var dn struct {
		Safe []struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		} `json:"safe_to_clear"`
		Changes []struct {
			Path      string `json:"path"`
			Protected bool   `json:"protected"`
		} `json:"changes"`
		Moved []any  `json:"moved"`
		Cmd   string `json:"rm_command"`
	}
	if json.Unmarshal([]byte(out), &dn) != nil || len(dn.Moved) != 0 {
		t.Fatalf("done json %s", out)
	}
	ok := false
	for _, s := range dn.Safe {
		if strings.HasSuffix(s.Path, "app/.next") && s.ID != "" {
			ok = true
		}
		if strings.Contains(s.Path, "node_modules") {
			t.Fatalf("done suggested a protected item: %s", out)
		}
	}
	if !ok || !strings.Contains(dn.Cmd, "rm ") {
		t.Fatalf("done should suggest the build output with an id (its own session no longer protects it): %s", out)
	}
	if _, err := os.Stat(filepath.Join(v.project, ".next")); err != nil {
		t.Fatal("done moved something")
	}
	// done closed the only session on the project (and the project has no
	// recent activity), so nothing protects it any more.
	if tier, _ := reviewTier(t, "app/node_modules"); tier == "protected" {
		t.Fatalf("the closed session still protects the project (tier %s)", tier)
	}
	_, out, _ = bb(t, "done", "--json")
	if !strings.Contains(out, `"session_open": false`) {
		t.Fatalf("done after close: %s", out)
	}
}

func TestHooksAndStandbyPrintOnly(t *testing.T) {
	f := testfix.New(t)
	code, out, _ := bb(t, "hooks", "install")
	if code != 0 || !strings.Contains(out, "SessionStart") || !strings.Contains(out, "start --json") || !strings.Contains(out, "done --json") {
		t.Fatalf("hooks: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("hooks install without --apply wrote settings")
	}
	code, out, _ = bb(t, "standby", "install")
	if code != 0 || !strings.Contains(out, "StartInterval") || !strings.Contains(out, "--quiet") {
		t.Fatalf("standby: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(f.Home, "Library", "LaunchAgents", "com.busboy.check.plist")); !os.IsNotExist(err) {
		t.Fatal("standby install without --apply wrote a plist")
	}
	// --apply only inside the fixture HOME, merging existing settings.
	os.MkdirAll(filepath.Join(f.Home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(f.Home, ".claude", "settings.json"), []byte(`{"model":"x"}`), 0o600)
	if code, out, e := bb(t, "hooks", "install", "--apply"); code != 0 {
		t.Fatalf("apply %d %s %s", code, out, e)
	}
	b, _ := os.ReadFile(filepath.Join(f.Home, ".claude", "settings.json"))
	if !strings.Contains(string(b), `"model"`) || !strings.Contains(string(b), "SessionStart") {
		t.Fatalf("merge: %s", b)
	}
}
