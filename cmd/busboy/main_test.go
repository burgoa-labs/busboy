package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

func TestCLIScanJSONOnFixture(t *testing.T) {
	f := testfix.New(t)
	repo := f.Repo("app")
	f.Worktree(repo, "a", "feat/a")
	wt := f.Worktree(repo, "b", "feat/b")
	f.Commit(wt, "b.txt", "b")
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	if _, err := exec.LookPath("gh"); err != nil {
		t.Setenv("PATH", f.Root+":"+os.Getenv("PATH")) // gh absent: scan must fail closed, not crash
	}
	var out, errb bytes.Buffer
	code := run([]string{"scan", "--json", "--config", cfg, "--roots", filepath.Join(f.Home, "code", "app-worktrees")}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var rep struct {
		Items []struct{ Verdict string } `json:"items"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Items) != 2 {
		t.Fatalf("items = %d", len(rep.Items))
	}
	for _, it := range rep.Items {
		if it.Verdict != "keep" && it.Verdict != "removable" {
			t.Fatalf("unexpected verdict %s", it.Verdict)
		}
	}
}

func TestCLIConfigErrorIsLocalized(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("version: 1\ncategories:\n- {id: x, safety_class: S0, verdict: removable, match: {paths: [/x]}}\n"), 0o644)
	var out, errb bytes.Buffer
	if code := run([]string{"scan", "--lang", "es", "--config", bad}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "solo las categorías S1") {
		t.Fatal(errb.String())
	}
}

func TestCLICleanIsPlanOnlyThenStatusRestoreEmpty(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f) // this test covers the pre-protection clean mechanics
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	if _, err := exec.LookPath("gh"); err != nil {
		t.Setenv("PATH", f.Root+":"+os.Getenv("PATH"))
	}
	roots := filepath.Join(f.Home, "code", "app-worktrees")
	ghFor = func(core.Runner) core.GH { return f.GH }
	t.Cleanup(func() { ghFor = func(r core.Runner) core.GH { return core.NewGH(r) } })
	before := testfix.Snapshot(t, f.Home)
	var out, errb bytes.Buffer
	// No terminal and no --yes: the plan, then a refusal, exit 2.
	if code := run([]string{"clean", "--config", cfg, "--roots", roots}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "not confirmed") {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "app-worktrees/a") {
		t.Fatalf("plan output:\n%s", out.String())
	}
	out.Reset()
	if code := run([]string{"clean", "--dry-run", "--config", cfg, "--roots", roots}, &out, &errb); code != 0 || !strings.Contains(out.String(), "Dry run: nothing moved") {
		t.Fatalf("dry run: exit %d:\n%s", code, out.String())
	}
	if testfix.Snapshot(t, f.Home) != before {
		t.Fatal("clean without --yes changed files")
	}
	out.Reset()
	if code := run([]string{"clean", "--yes", "--config", cfg, "--roots", roots}, &out, &errb); code != 0 {
		t.Fatalf("clean --yes exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "Moved 1 item") || !strings.Contains(out.String(), "busboy empty") {
		t.Fatalf("clean output:\n%s", out.String())
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("worktree should be in holding")
	}
	out.Reset()
	run([]string{"status"}, &out, &errb)
	if !strings.Contains(out.String(), "1 batch") {
		t.Fatalf("status:\n%s", out.String())
	}
	out.Reset()
	if code := run([]string{"empty"}, &out, &errb); code != 2 {
		t.Fatal("empty without --yes off a terminal must refuse")
	}
	out.Reset()
	if code := run([]string{"restore"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "restored") {
		t.Fatalf("restore %d:\n%s%s", code, out.String(), errb.String())
	}
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Fatal("worktree not restored")
	}
}

func TestCLICleanRefusesKeepByName(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f) // this test covers the pre-protection clean mechanics
	repo := f.Repo("app")
	wt := f.Worktree(repo, "b", "feat/b")
	f.Commit(wt, "b.txt", "unpushed")
	cfg := filepath.Join(f.Root, "empty.yaml")
	os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644)
	var out, errb bytes.Buffer
	run([]string{"clean", wt, "--yes", "--config", cfg, "--roots", filepath.Join(f.Home, "code", "app-worktrees")}, &out, &errb)
	if _, err := os.Stat(filepath.Join(wt, "b.txt")); err != nil {
		t.Fatal("keep item was moved")
	}
	if !strings.Contains(out.String(), "never cleans") {
		t.Fatalf("output:\n%s", out.String())
	}
}

// noRecentProtection turns off the 14-day recent-activity protection for tests
// whose fixtures were all created moments ago.
func noRecentProtection(t *testing.T, f *testfix.Fix) {
	t.Helper()
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"protect_days": -1}`), 0o600)
}
