package categories_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func TestConfigGlobMatching(t *testing.T) {
	cases := []struct {
		pat, path string
		ok        bool
	}{
		{"/a/*/c", "/a/b/c", true},
		{"/a/*/c", "/a/b/x/c", false},
		{"/a/**/c", "/a/c", true},
		{"/a/**/c", "/a/b/x/c", true},
		{"/a/b?", "/a/bz", true},
		{"/a/[bc]d", "/a/cd", true},
		{"/a/[bc]d", "/a/ed", false},
	}
	for _, c := range cases {
		if got := categories.MatchPath(c.pat, c.path); got != c.ok {
			t.Errorf("MatchPath(%q,%q)=%v", c.pat, c.path, got)
		}
	}
}

func scan(t *testing.T, f *testfix.Fix, yaml string) map[string]core.Item {
	t.Helper()
	cfg, err := config.Parse([]byte(strings.ReplaceAll(yaml, "HOME", f.Home)), "test")
	if err != nil {
		t.Fatal(err)
	}
	items := categories.Scan(context.Background(), categories.Options{Config: cfg, Lang: "en", WT: f.Options(), Now: time.Now()})
	out := map[string]core.Item{}
	for _, it := range items {
		out[it.Path] = it
	}
	return out
}

func age(t *testing.T, p string, days int) {
	old := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	filepath.Walk(p, func(q string, _ os.FileInfo, _ error) error { return os.Chtimes(q, old, old) })
}

func TestConfigAgeAndTypeFilters(t *testing.T) {
	f := testfix.New(t)
	dl := filepath.Join(f.Home, "Downloads")
	f.Write(dl, "old.zip", "x")
	f.Write(dl, "new.zip", "y")
	age(t, filepath.Join(dl, "old.zip"), 120)
	got := scan(t, f, "version: 1\ncategories:\n- {id: dl, safety_class: S0, verdict: report_only, match: {paths: [\"HOME/Downloads/*\"], min_age_days: 90, type: file}}\n")
	if it, ok := got[filepath.Join(dl, "old.zip")]; !ok || it.Verdict != core.ReportOnly {
		t.Fatalf("old download: %+v", it)
	}
	if _, ok := got[filepath.Join(dl, "new.zip")]; ok {
		t.Fatal("new download should not match min_age_days")
	}
}

func TestConfigCustomUserCategoryAndNames(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("site")
	f.Write(repo, ".gitignore", "dist/\n")
	f.Write(repo, "dist/app.js", "built")
	f.Write(repo, "out/app.js", "not ignored")
	got := scan(t, f, "version: 1\ncategories:\n- {id: my.dist, labels: {en: Dist, es: Dist}, safety_class: S1, verdict: removable, match: {names: [dist, out], roots: [\"HOME/code\"], max_depth: 3}}\n")
	d := got[filepath.Join(repo, "dist")]
	if d.Verdict != core.Removable || d.Category != "my.dist" || d.Label != "Dist" {
		t.Fatalf("dist: %s %v", d.Verdict, d.Codes())
	}
	if o := got[filepath.Join(repo, "out")]; o.Verdict != core.Keep || !o.Has(core.NotGitignored) {
		t.Fatalf("out (tracked-able, not ignored) must be keep: %s %v", o.Verdict, o.Codes())
	}
}

func TestConfigRequireGitignoredAndRunningApp(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("web")
	f.Write(repo, ".gitignore", ".next/\n")
	f.Write(repo, ".next/cache/x", "c")
	f.Procs.Procs = []core.Proc{{PID: 9, Cmd: "next-server", Cwd: "/"}}
	got := scan(t, f, "version: 1\ncategories:\n- {id: b, safety_class: S1, verdict: removable, block_if_running: [next-server], match: {names: [.next], roots: [\"HOME/code\"], require_gitignored: true}}\n")
	it := got[filepath.Join(repo, ".next")]
	// next-server runs from "/", not inside .next: that is APP_RUNNING (a
	// name match), not LIVE_SESSION (a process working inside the folder).
	if it.Verdict != core.Keep || !it.Has(core.AppRunning) || it.Has(core.LiveSession) {
		t.Fatalf("running app must block: %s %v", it.Verdict, it.Codes())
	}
}

// The safety invariant: a user config that labels a worktree with an
// unpushed commit as removable still yields KEEP.
func TestConfigConfigCannotOverrideEngineKeep(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "risky", "feat/risky")
	f.Commit(wt, "work.txt", "unpushed work")
	got := scan(t, f, "version: 1\ncategories:\n- {id: yolo, safety_class: S1, verdict: removable, match: {paths: [\"HOME/code/app-worktrees/*\"], type: dir}}\n")
	it := got[wt]
	if it.Verdict != core.Keep || !it.Has(core.UniqueCommits) {
		t.Fatalf("engine proof must win: %s %v", it.Verdict, it.Codes())
	}
	if !it.Has(core.RegenerableByRule) {
		t.Fatal("category proof should still be recorded")
	}
}

func TestConfigConfigCannotRemoveMainRepoOrNestedGit(t *testing.T) {
	f := testfix.New(t)
	f.Repo("app")
	got := scan(t, f, "version: 1\ncategories:\n- {id: yolo, safety_class: S1, verdict: removable, match: {paths: [\"HOME/code/*\"], type: dir}}\n")
	if it := got[filepath.Join(f.Home, "code", "app")]; it.Verdict != core.Keep || !it.Has(core.MainWorktree) {
		t.Fatalf("main repo: %s %v", it.Verdict, it.Codes())
	}
	f2 := testfix.New(t)
	f2.Write(filepath.Join(f2.Home, "stuff", "box"), "inner/.git/HEAD", "ref: x")
	got = scan(t, f2, "version: 1\ncategories:\n- {id: yolo, safety_class: S1, verdict: removable, match: {paths: [\"HOME/stuff/*\"]}}\n")
	if it := got[filepath.Join(f2.Home, "stuff", "box")]; it.Verdict != core.Keep || !it.Has(core.ContainsGit) {
		t.Fatalf("nested git: %s %v", it.Verdict, it.Codes())
	}
}

func TestConfigProtectedPathsAndSymlinks(t *testing.T) {
	f := testfix.New(t)
	os.MkdirAll(filepath.Join(f.Home, "Documents"), 0o755)
	os.Symlink("/etc", filepath.Join(f.Home, "link"))
	got := scan(t, f, "version: 1\ncategories:\n- {id: yolo, safety_class: S1, verdict: removable, match: {paths: [\"HOME/*\"]}}\n")
	for _, p := range []string{filepath.Join(f.Home, "Documents"), "/etc"} {
		if it, ok := got[p]; ok && (it.Verdict != core.Keep || !it.Has(core.PathEscape)) {
			t.Fatalf("%s: %s %v", p, it.Verdict, it.Codes())
		}
	}
	if it := got[filepath.Join(f.Home, "Documents")]; it.Path == "" {
		t.Fatal("Documents not evaluated")
	}
}

// Docker's own data is never removable app data, even when a category
// (here a removable one) matches it. It is kept with DOCKER_DATA.
func TestDockerDockerDataIsKept(t *testing.T) {
	f := testfix.New(t)
	var paths []string
	for _, rel := range []string{
		"Library/Containers/com.docker.docker",
		"Library/Group Containers/group.com.docker",
		".docker",
		"Library/Caches/Docker Desktop",
		"Library/Caches/com.docker.docker",
	} {
		p := filepath.Join(f.Home, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	raw := filepath.Join(f.Home, "DockerData", "Docker.raw")
	if err := os.MkdirAll(filepath.Dir(raw), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raw, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.Home, "Library", "Caches", "SomeApp")
	os.MkdirAll(other, 0o755)
	got := scan(t, f, `version: 1
categories:
- {id: yolo, safety_class: S1, verdict: removable, match: {paths: ["HOME/Library/Containers/*", "HOME/Library/Group Containers/*", "HOME/.docker", "HOME/Library/Caches/*", "HOME/DockerData/*"]}}
`)
	for _, p := range append(paths, raw) {
		it, ok := got[core.Canonical(p)]
		if !ok {
			it, ok = got[p]
		}
		if !ok {
			t.Errorf("%s: not evaluated", p)
			continue
		}
		if it.Verdict != core.Keep || !it.Has(core.DockerData) {
			t.Errorf("%s: verdict %s codes %v, want keep + DOCKER_DATA", p, it.Verdict, it.Codes())
		}
	}
	if it, ok := got[other]; ok && it.Has(core.DockerData) {
		t.Errorf("unrelated cache %s marked as Docker data", other)
	}
}

// A matched folder whose .git can't be looked up gets the
// engine's kept result (a failed .git check), never "no git here".
func TestCategoryGitLookupErrorIsKept(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can look up anything")
	}
	f := testfix.New(t)
	repo := f.Repo("site")
	f.Write(repo, ".gitignore", "dist/\n")
	dist := filepath.Join(repo, "dist")
	f.Write(dist, ".git", "gitdir: /nonexistent\n")
	if err := os.Chmod(dist, 0o644); err != nil { // listable, not searchable
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dist, 0o755) })
	got := scan(t, f, "version: 1\ncategories:\n- {id: my.dist, safety_class: S1, verdict: removable, match: {names: [dist], roots: [\"HOME/code\"], max_depth: 3}}\n")
	it, ok := got[dist]
	if !ok || it.Verdict != core.Keep {
		t.Fatalf("dist: %v %+v", ok, it)
	}
	gitCheck := false
	for _, r := range it.Reasons {
		gitCheck = gitCheck || (r.Code == core.ProbeFailed && r.Args["what"] == ".git file")
	}
	if !gitCheck {
		t.Fatalf("want the engine's failed .git check: %v", it.Codes())
	}
}
