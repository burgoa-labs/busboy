package main

// bb review says what keeps a kept checkout: an open PR, or a check busboy
// couldn't make (PROBE_FAILED), not the clean working tree it also has,
// whether the worktree scan or a category rule found it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

const uncheckedMsg = "Could not check PRs on ghe.example.com (gh is not logged in there)"

// fakeGHNoEnv is useFakeGH with no GH_REPO or GH_HOST.
func fakeGHNoEnv(t *testing.T, f *testfix.Fix) {
	t.Helper()
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "")
	useFakeGH(t, f)
}

// emptyConfig writes a config with no categories and returns its path.
func emptyConfig(t *testing.T, f *testfix.Fix) string {
	t.Helper()
	cfg := filepath.Join(f.Root, "empty.yaml")
	if err := os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// keptByUncheckedHost is a clean, pushed worktree whose push URL names a
// GitHub Enterprise host gh is not logged in to: PROBE_FAILED keeps it.
// It returns the review flags that scan only that worktree.
func keptByUncheckedHost(t *testing.T, f *testfix.Fix) []string {
	t.Helper()
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	f.Git(wt, "remote", "set-url", "--push", "origin", "https://ghe.example.com/acme/app.git")
	fakeGHNoEnv(t, f)
	return []string{"--config", emptyConfig(t, f), "--roots", filepath.Join(f.Home, "code", "app-worktrees"), "--budget", "0"}
}

type reviewItems struct {
	Items []struct{ Path, Tier, Reason string } `json:"items"`
}

func reviewItem(t *testing.T, args []string, suffix string) (tier, reason string) {
	t.Helper()
	code, out, errb := bb(t, append([]string{"review", "--json"}, args...)...)
	if code != 0 {
		t.Fatalf("review exit %d\n%s\n%s", code, out, errb)
	}
	var r reviewItems
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	for _, it := range r.Items {
		if strings.HasSuffix(it.Path, suffix) {
			return it.Tier, it.Reason
		}
	}
	t.Fatalf("%s not listed:\n%s", suffix, out)
	return "", ""
}

func reviewText(t *testing.T, args []string) string {
	t.Helper()
	code, out, errb := bb(t, append([]string{"review"}, args...)...)
	if code != 0 {
		t.Fatalf("review exit %d\n%s\n%s", code, out, errb)
	}
	return out
}

// PROBE_FAILED is what the row shows when it is what keeps the worktree.
func TestReviewKeepReasonIsTheBlock(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f) // unprotected: the keep tier
	args := keptByUncheckedHost(t, f)

	if tier, reason := reviewItem(t, args, "app-worktrees/a"); tier != "keep" || !strings.Contains(reason, uncheckedMsg) {
		t.Fatalf("tier %q reason %q, want keep and the couldn't-check reason", tier, reason)
	}
	if out := reviewText(t, args); !strings.Contains(out, uncheckedMsg) || strings.Contains(out, "Clean working tree") {
		t.Fatalf("text review doesn't say what keeps the worktree:\n%s", out)
	}
}

// Someone else's open PR on the same branch name keeps the worktree, and
// the row says whose it is.
func TestReviewKeepReasonOthersOpenPR(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f)
	args := keptByUncheckedHost(t, f)
	wt := filepath.Join(f.Home, "code", "app-worktrees", "a")
	f.Git(wt, "remote", "set-url", "--push", "origin", "https://github.com/someorg/repo.git")
	h := f.Git(wt, "rev-parse", "HEAD")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 495, State: "OPEN", HeadRefOID: h, Author: "stranger", URL: "https://github.com/someorg/repo/pull/495"}}
	const want = "Open PR #495 in someorg/repo matches this branch name (not opened from your account)"
	if tier, reason := reviewItem(t, args, "app-worktrees/a"); tier != "keep" || !strings.Contains(reason, want) {
		t.Fatalf("tier %q reason %q", tier, reason)
	}
	if out := reviewText(t, args); !strings.Contains(out, want) {
		t.Fatalf("text review doesn't name the PR:\n%s", out)
	}
}

// A protected worktree's explanation (why it is kept, and why its project
// is protected) is printed in full under the row when it doesn't fit next
// to the path, never dropped.
func TestReviewProtectedLongWhyNotDropped(t *testing.T) {
	f := testfix.New(t) // recent: protected
	args := keptByUncheckedHost(t, f)
	out := reviewText(t, args)
	if !strings.Contains(out, "Protected") && !strings.Contains(out, "protected") {
		t.Fatalf("worktree not protected:\n%s", out)
	}
	if !strings.Contains(out, "└ "+uncheckedMsg) {
		t.Fatalf("the long explanation was dropped:\n%s", out)
	}
}

// A worktree a category rule found (not the worktree scan) shows its
// couldn't-check reason too, not only its category.
func TestReviewCategoryCheckoutShowsCheck(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f)
	repo := f.Repo("app")
	wt := filepath.Join(f.Home, "wts", "a")
	f.SafePath(filepath.Dir(wt))
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Git(repo, "worktree", "add", "-q", "-b", "feat/a", wt)
	f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	f.Git(wt, "remote", "set-url", "--push", "origin", "https://ghe.example.com/acme/app.git")
	fakeGHNoEnv(t, f)
	cfg := filepath.Join(f.Root, "wts.yaml")
	if err := os.WriteFile(cfg, []byte(`version: 1
categories:
  - id: test.wts
    labels: {en: "Test worktrees"}
    safety_class: S1
    verdict: review
    confirmed: true
    reason: "Test worktrees."
    match:
      paths: ["~/wts/*"]
      type: dir
`), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(f.Root, "noroots")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config", cfg, "--roots", empty, "--budget", "0"}
	if tier, reason := reviewItem(t, args, "wts/a"); tier != "keep" || !strings.Contains(reason, uncheckedMsg) {
		t.Fatalf("tier %q reason %q", tier, reason)
	}
	out := reviewText(t, args)
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		if strings.Contains(line, "wts/a") {
			// On the row, or under it when it doesn't fit.
			if !strings.Contains(line, uncheckedMsg) && !(i+1 < len(lines) && strings.Contains(lines[i+1], "└ ") && strings.Contains(lines[i+1], uncheckedMsg)) {
				t.Fatalf("row doesn't name the check:\n%s", out)
			}
			return
		}
	}
	t.Fatalf("row not listed:\n%s", out)
}

// A kept worktree with more reasons than its review line shows points to
// scan's JSON for the rest, with the review's own --budget, --config and
// --roots: review's own JSON carries the same short line.
func TestReviewMoreReasonsPointsToScanJSON(t *testing.T) {
	f := testfix.New(t)
	noRecentProtection(t, f)
	repo := f.Repo("app")
	wt := f.Worktree(repo, "a", "feat/a")
	f.Commit(wt, "a.txt", "a")      // never pushed: unique commits, no upstream, no PR
	f.Write(wt, "a.txt", "changed") // uncommitted change
	f.Write(wt, "new.txt", "new")   // untracked file
	fakeGHNoEnv(t, f)
	cfg := filepath.Join(f.Root, "my config", "empty.yaml") // a space: quoted
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("version: 1\ncategories: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	roots := filepath.Join(f.Home, "code", "app-worktrees")
	args := []string{"--config", cfg, "--roots", roots, "--budget", "0"}
	hint := "more (see " + prog() + " scan --json --budget 0s --config " + shellQuote(cfg) + " --roots " + cliArg(roots) + ")"

	if tier, reason := reviewItem(t, args, "app-worktrees/a"); tier != "keep" || !strings.Contains(reason, hint) {
		t.Fatalf("tier %q reason %q, want keep and %q", tier, reason, hint)
	}
	if out := reviewText(t, args); !strings.Contains(out, hint) || strings.Contains(out, "(see --json)") {
		t.Fatalf("text review doesn't point to scan --json with the flags (%s):\n%s", hint, out)
	}
	// The printed command is one the shell reads back as the same flags.
	words := shellWords(hint[len("more (see ") : len(hint)-1])
	if len(words) != 9 || words[6] != cfg || words[8] != roots {
		t.Fatalf("words %q", words)
	}
}
