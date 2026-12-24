package worktrees_test

// Any matched open PR keeps a checkout, whoever opened it; the reason says
// whose it is. Every fetch and push URL is checked: a host gh is not
// logged in to, a URL or ssh alias busboy can't place, or a failed lookup
// keeps the checkout, and such a host never reaches gh.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
	"github.com/burgoa-labs/busboy/internal/testfix"
)

// pushedWT is a clean worktree on feat/a, pushed to its local origin. The
// remotes added after that are never fetched or pushed to.
func pushedWT(t *testing.T) (*testfix.Fix, string, string) {
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "")
	t.Setenv("GIT_SSH", "")
	t.Setenv("GIT_SSH_COMMAND", "")
	f, repo := setup(t)
	wt := f.Worktree(repo, "a", "feat/a")
	h := f.Commit(wt, "a.txt", "a")
	f.Git(wt, "push", "-q", "origin", "feat/a")
	return f, wt, h
}

func addRemote(f *testfix.Fix, wt, name, url string) { f.Git(wt, "remote", "add", name, url) }

func openPR(n int, head, author, repo string) core.PR {
	return core.PR{Number: n, State: "OPEN", HeadRefOID: head, Author: author, URL: "https://github.com/" + repo + "/pull/" + strconv.Itoa(n)}
}

// messages are the item's reasons of code, in English.
func messages(it core.Item, code string) []string {
	var out []string
	for _, r := range it.Reasons {
		if r.Code == code {
			out = append(out, i18n.Reason("en", r.Code, r.Args))
		}
	}
	return out
}

func wantMessage(t *testing.T, it core.Item, code, want string) {
	t.Helper()
	for _, m := range messages(it, code) {
		if strings.Contains(m, want) {
			return
		}
	}
	t.Fatalf("%s: no %q in %q", code, want, messages(it, code))
}

// scanWith scans with another runner (one that fakes ssh, or gh itself).
func scanWith(t *testing.T, f *testfix.Fix, r core.Runner, gh core.GH) map[string]core.Item {
	t.Helper()
	o := f.Options()
	o.Runner, o.GH = r, gh
	items, err := worktrees.Scan(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return core.LiveItemsByPath(items)
}

// script runs git for real; it answers ssh -G and gh itself, recording
// every gh argv. A nil answer fails the command.
type script struct {
	inner   core.Runner
	ssh     map[string]string // alias -> ssh -G output
	gh      func(argv []string) (string, bool)
	shallow string

	mu    sync.Mutex
	ghRan [][]string
}

func (s *script) Run(ctx context.Context, dir string, argv ...string) (core.Result, error) {
	fail := func() (core.Result, error) {
		return core.Result{}, &core.ErrExit{Argv: argv, Res: core.Result{ExitCode: 255}}
	}
	switch {
	case argv[0] == "ssh":
		out, ok := s.ssh[argv[len(argv)-1]]
		if !ok {
			return fail()
		}
		return core.Result{Stdout: out}, nil
	case argv[0] == "gh":
		s.mu.Lock()
		s.ghRan = append(s.ghRan, argv)
		s.mu.Unlock()
		if s.gh == nil {
			return fail()
		}
		out, ok := s.gh(argv)
		if !ok {
			return fail()
		}
		return core.Result{Stdout: out}, nil
	case s.shallow != "" && strings.Join(argv, " ") == "git rev-parse --is-shallow-repository":
		if s.shallow == "fail" {
			return fail()
		}
		return core.Result{Stdout: s.shallow + "\n"}, nil
	}
	return s.inner.Run(ctx, dir, argv...)
}

func TestOpenPRFromSomeoneElseKeeps(t *testing.T) {
	f, wt, h := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/someorg/repo.git")
	f.GH.ByBranch["feat/a"] = []core.PR{openPR(495, h, "stranger", "someorg/repo")}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
	wantMessage(t, it, core.OpenPR, "Open PR #495 in someorg/repo matches this branch name (not opened from your account)")
}

func TestYourOpenPRSaysSo(t *testing.T) {
	f, wt, h := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/acme/app.git")
	f.GH.ByBranch["feat/a"] = []core.PR{openPR(495, h, "stranger", "acme/app"), openPR(12, h, "ME", "acme/app")}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
	wantMessage(t, it, core.OpenPR, "Your open PR #12 in acme/app matches this branch name")
}

// An author or login busboy can't read changes the wording only.
func TestOpenPRUnknownAuthorOrLoginKeeps(t *testing.T) {
	for name, login := range map[string]string{"unknown author": "me", "failed login lookup": ""} {
		t.Run(name, func(t *testing.T) {
			f, wt, h := pushedWT(t)
			addRemote(f, wt, "up", "https://github.com/acme/app.git")
			f.GH.Logins = map[string]string{"github.com": login}
			author := ""
			if login == "" {
				author = "me"
			}
			f.GH.ByBranch["feat/a"] = []core.PR{openPR(12, h, author, "acme/app")}
			it := f.Scan()[wt]
			expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
			m := messages(it, core.OpenPR)
			if len(m) != 1 || m[0] != "Open PR #12 in acme/app matches this branch name" {
				t.Fatalf("got %q", m)
			}
		})
	}
}

// Merged PRs count whoever opened them, as before.
func TestMergedPRFromSomeoneElseCounts(t *testing.T) {
	f, wt, h := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/acme/app.git")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 7, State: "MERGED", HeadRefOID: h, Author: "stranger", URL: "https://github.com/acme/app/pull/7"}}
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.MergedPRContainsHead, core.ReachableFromRemote)
}

// A full first page of branch PRs may leave some out: kept.
func TestBranchPRListCapKeeps(t *testing.T) {
	f, wt, h := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/acme/app.git")
	for i := 0; i < core.PRListLimit; i++ {
		f.GH.ByBranch["feat/a"] = append(f.GH.ByBranch["feat/a"], core.PR{Number: i, State: "MERGED", HeadRefOID: h, URL: "https://github.com/acme/app/pull/" + strconv.Itoa(i)})
	}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.MergedPRContainsHead, core.ProbeFailed, core.ReachableFromRemote)
	wantMessage(t, it, core.ProbeFailed, "every PR from a branch with this name in github.com/acme/app (GitHub lists at least 100)")
}

func TestPushURLOnlyEnterpriseHostKeeps(t *testing.T) {
	f, wt, h := pushedWT(t)
	f.Git(wt, "remote", "set-url", "--push", "origin", "https://ghe.example.com/acme/app.git")
	f.GH.ByBranch["feat/a"] = []core.PR{{Number: 7, State: "MERGED", HeadRefOID: h, URL: "https://github.com/acme/app/pull/7"}}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
	wantMessage(t, it, core.ProbeFailed, "Could not check PRs on ghe.example.com (gh is not logged in there)")
	for _, r := range f.GH.Asked() {
		if r.Host == "ghe.example.com" {
			t.Fatalf("asked %v", r)
		}
	}
}

func TestGitHubRemoteGHNotLoggedInThereKeeps(t *testing.T) {
	f, wt, _ := pushedWT(t)
	addRemote(f, wt, "up", "git@ssh.github.com:acme/app.git")
	f.GH.Logins = map[string]string{"ghe.example.com": "me"}
	it := scanWith(t, f, &script{inner: testfix.Rec, ssh: map[string]string{"github.com": "hostname github.com\n"}}, f.GH)[wt]
	expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
	wantMessage(t, it, core.ProbeFailed, "PRs on github.com (gh is not logged in there)")
}

func TestHostsUnknownKeeps(t *testing.T) {
	f, wt, _ := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/acme/app.git")
	f.GH.HostsErr = errors.New("gh auth status failed")
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
	wantMessage(t, it, core.ProbeFailed, "PRs on github.com (could not ask gh which hosts it is logged in to)")
}

// One host failing keeps the checkout; an open PR found on another still
// says so.
func TestSecondPRHostFailingKeeps(t *testing.T) {
	for _, state := range []string{"OPEN", "MERGED"} {
		t.Run(state, func(t *testing.T) {
			f, wt, h := pushedWT(t)
			addRemote(f, wt, "up", "https://github.com/acme/app.git")
			addRemote(f, wt, "corp", "https://ghe.example.com/acme/app.git")
			f.GH.Logins = map[string]string{"github.com": "me", "ghe.example.com": "me"}
			f.GH.RepoErrs = map[string]error{"ghe.example.com/acme/app": errors.New("HTTP 502")}
			f.GH.ByBranch["feat/a"] = []core.PR{{Number: 7, State: state, HeadRefOID: h, Author: "me", URL: "https://github.com/acme/app/pull/7"}}
			it := f.Scan()[wt]
			want := core.MergedPRContainsHead
			if state == "OPEN" {
				want = core.OpenPR
				wantMessage(t, it, core.OpenPR, "Your open PR #7 in acme/app")
			}
			expect(t, it, core.Keep, core.CleanTree, want, core.ProbeFailed, core.ReachableFromRemote)
			wantMessage(t, it, core.ProbeFailed, "PRs in ghe.example.com/acme/app (the lookup failed)")
		})
	}
}

// Every GitHub repo the remotes name is asked, with each fork's parent;
// well-known non-GitHub hosts and local paths are not a reason to keep.
func TestEveryGitHubRepoAsked(t *testing.T) {
	f, wt, h := pushedWT(t)
	addRemote(f, wt, "mine", "https://github.com/me/app.git")
	addRemote(f, wt, "lib", "https://github.com/other/lib.git")
	addRemote(f, wt, "mirror", "https://gitlab.com/acme/group/app.git")
	f.GH.Repos = map[string]core.RepoInfo{"github.com/me/app": {Parent: core.Repo{Host: "github.com", Owner: "acme", Name: "app"}}}
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.ReachableFromRemote)
	got := map[string]bool{}
	for _, r := range f.GH.Asked() {
		got[strings.ToLower(r.String())] = true
	}
	for _, r := range []string{"github.com/me/app", "github.com/other/lib", "github.com/acme/app"} {
		if !got[r] {
			t.Errorf("%s not asked: %v", r, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("asked %v", got)
	}

	f.GH.ByRepoBranch = map[string][]core.PR{"github.com/acme/app feat/a": {openPR(3, h, "me", "acme/app")}}
	expect(t, f.Scan()[wt], core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
}

// An untrusted host never appears in a gh argv, whether it comes from a
// fetch URL, a push URL, an ssh alias or GH_REPO.
func TestUntrustedHostNeverInGHArgv(t *testing.T) {
	f, wt, _ := pushedWT(t)
	addRemote(f, wt, "up", "https://github.com/acme/app.git")
	f.Git(wt, "remote", "set-url", "--push", "up", "https://ghe.example.com/acme/app.git")
	addRemote(f, wt, "corp", "work:acme/app.git")
	t.Setenv("GH_REPO", "ghe3.example.com/acme/app")
	s := &script{inner: testfix.Rec, ssh: map[string]string{"work": "user git\nhostname ghe2.example.com\n"}}
	s.gh = func(argv []string) (string, bool) {
		j := strings.Join(argv, " ")
		switch {
		case strings.HasPrefix(j, "gh auth status --json"):
			return "github.com\tsuccess\ttrue\tme\nghe.example.com\terror\ttrue\tme\n", true
		case strings.HasPrefix(j, "gh api --hostname github.com repos/acme/app "):
			return `{"parent":"","default":"main"}`, true
		case strings.HasPrefix(j, "gh pr list --repo github.com/acme/app "):
			return "[]", true
		}
		return "", false
	}
	it := scanWith(t, f, s, core.NewGH(s))[wt]
	expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
	for _, h := range []string{"ghe.example.com", "ghe2.example.com", "ghe3.example.com"} {
		wantMessage(t, it, core.ProbeFailed, "PRs on "+h+" (gh is not logged in there)")
	}
	asked := false
	for _, argv := range s.ghRan {
		j := strings.Join(argv, " ")
		if strings.Contains(j, "ghe") || strings.Contains(j, "work") || strings.Contains(j, "show-token") {
			t.Errorf("gh argv %q", argv)
		}
		asked = asked || strings.HasPrefix(j, "gh pr list --repo github.com/acme/app ")
	}
	if !asked {
		t.Fatalf("github.com/acme/app not asked: %q", s.ghRan)
	}
}

// An ssh alias counts only when busboy can tell the host it reaches.
func TestSSHAliasMustResolve(t *testing.T) {
	cases := []struct {
		name, url, sshCmd string
		ssh               map[string]string
		keep              bool
	}{
		{"ssh -G fails", "work:acme/app.git", "", nil, true},
		{"resolves to github.com", "work:acme/app.git", "", map[string]string{"work": "hostname github.com\n"}, false},
		{"own ssh command, alias", "work:acme/app.git", "ssh -i key", map[string]string{"work": "hostname github.com\n"}, true},
		{"own ssh command, github.com", "git@github.com:acme/app.git", "ssh -i key", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, wt, _ := pushedWT(t)
			addRemote(f, wt, "up", c.url)
			t.Setenv("GIT_SSH_COMMAND", c.sshCmd)
			it := scanWith(t, f, &script{inner: testfix.Rec, ssh: c.ssh}, f.GH)[wt]
			if c.keep {
				expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
				wantMessage(t, it, core.ProbeFailed, "PRs on work (could not tell which host this ssh alias reaches)")
			} else {
				expect(t, it, core.Removable, core.CleanTree, core.ReachableFromRemote)
			}
		})
	}
}

// core.sshCommand in the repo's config is git's own ssh command too.
func TestSSHCommandConfigKeeps(t *testing.T) {
	f, wt, _ := pushedWT(t)
	addRemote(f, wt, "up", "work:acme/app.git")
	f.Git(wt, "config", "core.sshCommand", "ssh -F /dev/null")
	it := scanWith(t, f, &script{inner: testfix.Rec, ssh: map[string]string{"work": "hostname github.com\n"}}, f.GH)[wt]
	expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
}

func TestGHRepo(t *testing.T) {
	t.Run("hostless, one Enterprise host", func(t *testing.T) {
		f, wt, h := pushedWT(t)
		t.Setenv("GH_REPO", "org/app")
		f.GH.Logins = map[string]string{"ghe.example.com": "me"}
		f.GH.ByRepoBranch = map[string][]core.PR{"ghe.example.com/org/app feat/a": {openPR(4, h, "me", "org/app")}}
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
		if a := f.GH.Asked(); len(a) != 1 || a[0] != (core.Repo{Host: "ghe.example.com", Owner: "org", Name: "app"}) {
			t.Fatalf("asked %v", a)
		}
	})
	t.Run("hostless, hosts unknown", func(t *testing.T) {
		f, wt, _ := pushedWT(t)
		t.Setenv("GH_REPO", "org/app")
		f.GH.HostsErr = errors.New("gh auth status failed")
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
		wantMessage(t, it, core.ProbeFailed, "PRs of GH_REPO (could not tell which GitHub host it means)")
	})
	t.Run("GH_HOST untrusted", func(t *testing.T) {
		f, wt, _ := pushedWT(t)
		t.Setenv("GH_REPO", "org/app")
		t.Setenv("GH_HOST", "ghe.example.com")
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
		if len(f.GH.Asked()) != 0 {
			t.Fatalf("asked %v", f.GH.Asked())
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		f, wt, _ := pushedWT(t)
		t.Setenv("GH_REPO", "not a repo")
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
		wantMessage(t, it, core.ProbeFailed, "PRs of GH_REPO (could not read its value)")
	})
}

// A repo with only local remotes asks gh to infer the repo, as before.
func TestLocalRemotesInferRepo(t *testing.T) {
	f, wt, h := pushedWT(t)
	f.GH.ByBranch["feat/a"] = []core.PR{openPR(42, h, "me", "acme/app")}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
	wantMessage(t, it, core.OpenPR, "Your open PR #42 in acme/app matches this branch name")
	if a := f.GH.Asked(); len(a) != 1 || a[0] != (core.Repo{}) {
		t.Fatalf("asked %v", a)
	}
}

// detachedWT is a pushed, clean worktree with a detached HEAD.
func detachedWT(t *testing.T) (*testfix.Fix, string, string) {
	f, wt, h := pushedWT(t)
	f.Git(wt, "checkout", "-q", "--detach")
	return f, wt, h
}

func TestDetachedOpenPRSaysCommit(t *testing.T) {
	f, wt, h := detachedWT(t)
	f.GH.ByCommit[h] = []core.PR{openPR(3, h, "stranger", "acme/app")}
	it := f.Scan()[wt]
	expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ReachableFromRemote)
	wantMessage(t, it, core.OpenPR, "Open PR #3 in acme/app contains this commit (not opened from your account)")
}

// A shallow clone (or not knowing) leaves every ancestry check in doubt;
// an open PR still says so.
func TestShallowDetachedKeeps(t *testing.T) {
	for _, shallow := range []string{"true", "fail"} {
		t.Run(shallow, func(t *testing.T) {
			f, wt, h := detachedWT(t)
			f.GH.ByCommit[h] = []core.PR{{Number: 3, State: "MERGED", HeadRefOID: h, URL: "https://github.com/acme/app/pull/3"}}
			s := &script{inner: testfix.Rec, shallow: shallow}
			it := scanWith(t, f, s, f.GH)[wt]
			expect(t, it, core.Keep, core.CleanTree, core.MergedPRContainsHead, core.ProbeFailed, core.ReachableFromRemote)
			wantMessage(t, it, core.ProbeFailed, "which PRs contain this commit")

			f.GH.ByCommit[h] = []core.PR{openPR(4, h, "me", "acme/app")}
			it = scanWith(t, f, s, f.GH)[wt]
			expect(t, it, core.Keep, core.CleanTree, core.OpenPR, core.ProbeFailed, core.ReachableFromRemote)
		})
	}
	// Not shallow: the merged PR proves it.
	f, wt, h := detachedWT(t)
	f.GH.ByCommit[h] = []core.PR{{Number: 3, State: "MERGED", HeadRefOID: h, URL: "https://github.com/acme/app/pull/3"}}
	expect(t, f.Scan()[wt], core.Removable, core.CleanTree, core.MergedPRContainsHead, core.ReachableFromRemote)
}

// An open PR whose head this checkout doesn't have, or a list cut at its
// limit, leaves the result in doubt.
func TestDetachedAncestryInDoubtKeeps(t *testing.T) {
	missing := strings.Repeat("d", 40)
	t.Run("missing object", func(t *testing.T) {
		f, wt, _ := detachedWT(t)
		f.GH.Open = []core.PR{{Number: 9, State: "OPEN", HeadRefOID: missing, BaseRef: "release", URL: "https://github.com/acme/app/pull/9"}}
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
		wantMessage(t, it, core.ProbeFailed, "whether open PR #9 contains this commit")
	})
	t.Run("list cap", func(t *testing.T) {
		f, wt, _ := detachedWT(t)
		older := f.Git(wt, "rev-parse", "HEAD~1") // doesn't contain HEAD
		for i := 0; i < core.PRListLimit; i++ {
			f.GH.Open = append(f.GH.Open, core.PR{Number: i, State: "OPEN", HeadRefOID: older, BaseRef: "release"})
		}
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.ProbeFailed, core.ReachableFromRemote)
		wantMessage(t, it, core.ProbeFailed, "too many to check")
	})
	t.Run("commit lookup cap", func(t *testing.T) {
		f, wt, h := detachedWT(t)
		for i := 0; i < core.PRListLimit; i++ {
			f.GH.ByCommit[h] = append(f.GH.ByCommit[h], core.PR{Number: i, State: "MERGED", HeadRefOID: h, URL: "https://github.com/acme/app/pull/" + strconv.Itoa(i)})
		}
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.MergedPRContainsHead, core.ProbeFailed, core.ReachableFromRemote)
		wantMessage(t, it, core.ProbeFailed, "every PR in its repo that contains this commit (GitHub lists at least 100)")
	})
	t.Run("merged PR head missing", func(t *testing.T) {
		f, wt, h := detachedWT(t)
		f.GH.ByCommit[h] = []core.PR{
			{Number: 1, State: "MERGED", HeadRefOID: missing},
			{Number: 2, State: "MERGED", HeadRefOID: h},
		}
		it := f.Scan()[wt]
		expect(t, it, core.Keep, core.CleanTree, core.MergedPRContainsHead, core.ProbeFailed, core.ReachableFromRemote)
	})
}
