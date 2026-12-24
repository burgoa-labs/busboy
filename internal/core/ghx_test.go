package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestParseRemote(t *testing.T) {
	cases := map[string]Remote{
		"https://github.com/openai/plugins.git":    {Host: "github.com", Owner: "openai", Repo: "plugins"},
		"https://github.com/openai/plugins":        {Host: "github.com", Owner: "openai", Repo: "plugins"},
		"https://user@GitHub.com:443/acme/app.git": {Host: "github.com", Owner: "acme", Repo: "app"},
		"git@github.com:Me/app.git":                {Host: "github.com", Owner: "Me", Repo: "app", SSH: true},
		"ssh://git@github.com/acme/app.git":        {Host: "github.com", Owner: "acme", Repo: "app", SSH: true},
		"ssh://git@github.com:22/acme/app.git":     {Host: "github.com", Owner: "acme", Repo: "app", SSH: true},
		"github-work:acme/app.git":                 {Host: "github-work", Owner: "acme", Repo: "app", SSH: true},
		"git@ghe.example.com:acme/app.git":         {Host: "ghe.example.com", Owner: "acme", Repo: "app", SSH: true},
		// GitHub's SSH-over-port-443 endpoint is github.com.
		"ssh://git@ssh.github.com:443/acme/app.git": {Host: "github.com", Owner: "acme", Repo: "app", SSH: true},
		"git@ssh.github.com:acme/app.git":           {Host: "github.com", Owner: "acme", Repo: "app", SSH: true},
		"ssh://git@SSH.GitHub.com/acme/app.git":     {Host: "github.com", Owner: "acme", Repo: "app", SSH: true},
		"https://github.com/acme/app.git/":          {Host: "github.com", Owner: "acme", Repo: "app"},
		"https://github.com/acme/.git":              {Host: "github.com"},  // no repo name
		"https://ghe.example/org/group/app.git":     {Host: "ghe.example"}, // a subgroup: no owner
		"git@github.com:app.git":                    {Host: "github.com", SSH: true},
		"host:~user/app.git":                        {Host: "host", SSH: true},
		"/tmp/remotes/app.git":                      {Local: true},
		"../app.git":                                {Local: true},
		"file:///tmp/remotes/app.git":               {Local: true},
		"./dir:with/colon/app.git":                  {Local: true},
		"":                                          {},
		"https://github.com/":                       {Host: "github.com"},
		"https:///acme/app":                         {},
		":acme/app":                                 {},
	}
	for in, want := range cases {
		if got := ParseRemote(in); got != want {
			t.Errorf("ParseRemote(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestURLHost(t *testing.T) {
	cases := map[string]string{
		"https://github.com/openai/plugins/pull/495": "github.com",
		"https://GHE.example.com/a/b/pull/1":         "ghe.example.com",
		"git@github.com:a/b.git":                     "",
		"":                                           "",
	}
	for in, want := range cases {
		if got := URLHost(in); got != want {
			t.Errorf("URLHost(%q) = %q, want %q", in, got, want)
		}
	}
}

// authJSON is gh auth status --json, cut by its --jq to host, state,
// active and login.
const authJSON = "github.com\tsuccess\ttrue\tme\nghe.example.com\terror\ttrue\tcorp-me\nghe.example.com\tsuccess\tfalse\tother\n"

// ghRunner answers gh commands from a table and records every argv.
// auth answers gh auth status (JSON form); "" fails it as an older gh
// would.
type ghRunner struct {
	mu    sync.Mutex
	calls [][]string
	auth  string
	out   func(argv []string) string
}

func (r *ghRunner) Run(_ context.Context, _ string, argv ...string) (Result, error) {
	r.mu.Lock()
	r.calls = append(r.calls, argv)
	r.mu.Unlock()
	if has(argv, "auth", "status") {
		if r.auth == "" {
			return Result{}, &ErrExit{Argv: argv, Res: Result{ExitCode: 1}}
		}
		return Result{Stdout: r.auth}, nil
	}
	return Result{Stdout: r.out(argv)}, nil
}

func (r *ghRunner) work() [][]string {
	var out [][]string
	for _, c := range r.calls {
		if !has(c, "auth", "status") {
			out = append(out, c)
		}
	}
	return out
}

func newGHRunner(out func([]string) string) *ghRunner {
	return &ghRunner{auth: authJSON, out: out}
}

func has(argv []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(argv); i++ {
		ok := true
		for j, s := range seq {
			if argv[i+j] != s {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// Only a host gh reports as logged in ever reaches gh, whichever call
// names it; GH_REPO can't send an unnamed lookup elsewhere.
func TestUntrustedHostNeverReachesGH(t *testing.T) {
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "")
	r := newGHRunner(func([]string) string { return "[]" })
	gh := NewGH(r)
	ctx := context.Background()
	for _, host := range []string{"ghe.example.com", "evil.example", "GITHUB.COM"} {
		repo := Repo{Host: host, Owner: "acme", Name: "app"}
		if _, err := gh.PRsForBranch(ctx, "/d", repo, "main"); err == nil {
			t.Errorf("%s: branch lookup ran", host)
		}
		if _, err := gh.PRsForCommit(ctx, "/d", repo, "abc"); err == nil {
			t.Errorf("%s: commit lookup ran", host)
		}
		if _, err := gh.OpenPRs(ctx, "/d", repo); err == nil {
			t.Errorf("%s: open PR lookup ran", host)
		}
		if _, err := gh.Repo(ctx, repo); err == nil {
			t.Errorf("%s: repo lookup ran", host)
		}
	}
	t.Setenv("GH_REPO", "evil.example/acme/app")
	if _, err := gh.PRsForBranch(ctx, "/d", Repo{}, "main"); err == nil {
		t.Error("an unnamed lookup ran with GH_REPO set")
	}
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "evil.example")
	if _, err := gh.PRsForCommit(ctx, "/d", Repo{}, "abc"); err == nil {
		t.Error("an unnamed lookup ran with an untrusted GH_HOST")
	}
	if w := r.work(); len(w) != 0 {
		t.Fatalf("gh ran: %q", w)
	}
	for _, c := range r.calls {
		if has(c, "--show-token") || has(c, "-t") {
			t.Fatalf("argv %q", c)
		}
	}
}

// gh auth status is asked once per RealGH: its JSON form, else its text.
func TestHosts(t *testing.T) {
	r := newGHRunner(nil)
	gh := NewGH(r)
	for i := 0; i < 2; i++ {
		h, err := gh.Hosts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(h.Trusted) != 1 || h.Trusted["github.com"] != "me" || len(h.Known) != 2 {
			t.Fatalf("got %+v", h)
		}
	}
	if len(r.calls) != 1 || !has(r.calls[0], "--json", "hosts") {
		t.Fatalf("calls %q", r.calls)
	}

	// Older gh: no --json. The text form exits 1 when an account has a
	// problem, on stderr.
	text := `github.com
  ✓ Logged in to github.com account me (keyring)
  - Active account: true
  - Token: gho_************************************

  ✓ Logged in to github.com account second (keyring)
  - Active account: false
ghe.example.com
  X Failed to log in to ghe.example.com account corp-me (keyring)
  - Active account: true
  - The token in keyring is invalid.

  ✓ Logged in to ghe.example.com account spare (keyring)
  - Active account: false
old.example.com
  ✓ Logged in to old.example.com as old-me (/x/hosts.yml)
  ✓ Git operations for old.example.com configured to use https protocol.
`
	tr := &textAuth{stderr: text}
	h, err := NewGH(tr).Hosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Trusted) != 2 || h.Trusted["github.com"] != "me" || h.Trusted["old.example.com"] != "old-me" || len(h.Known) != 3 {
		t.Fatalf("got %+v", h)
	}
	if _, ok := h.Trusted["ghe.example.com"]; ok {
		t.Fatal("a host whose active account failed is trusted")
	}

	// No gh at all: unknown, not "logged in nowhere".
	if _, err := NewGH(failRunner{}).Hosts(context.Background()); err == nil {
		t.Fatal("no gh: want an error")
	}
}

// textAuth plays a gh without --json whose auth status exits 1.
type textAuth struct{ stderr string }

func (r *textAuth) Run(_ context.Context, _ string, argv ...string) (Result, error) {
	if has(argv, "--json") {
		return Result{}, &ErrExit{Argv: argv, Res: Result{ExitCode: 1, Stderr: "unknown flag: --json"}}
	}
	res := Result{ExitCode: 1, Stderr: r.stderr}
	return res, &ErrExit{Argv: argv, Res: res}
}

type failRunner struct{}

func (failRunner) Run(context.Context, string, ...string) (Result, error) {
	return Result{}, errors.New("exec: gh: not found")
}

// The commit lookup names the repo in full, host and path together, and
// reads the first page only, with each PR's author.
func TestPRsForCommitRepoAndFirstPage(t *testing.T) {
	r := newGHRunner(func([]string) string {
		return `[{"number":1,"state":"open","html_url":"https://github.com/a/b/pull/1","user":{"login":"me"},"base":{"ref":"release/1"},"head":{"sha":"s1"}},
{"number":2,"state":"closed","merged_at":"2024-01-01T00:00:00Z","html_url":"https://github.com/a/b/pull/2","user":null,"head":{"sha":"s2"}}]
`
	})
	repo := Repo{Host: "github.com", Owner: "a", Name: "b"}
	prs, err := NewGH(r).PRsForCommit(context.Background(), "/d", repo, "abc")
	if err != nil {
		t.Fatal(err)
	}
	argv := r.work()[0]
	if has(argv, "--paginate") || !has(argv, "--hostname", "github.com") || argv[len(argv)-1] != "repos/a/b/commits/abc/pulls?per_page=100" {
		t.Fatalf("argv %q", argv)
	}
	want := []PR{
		{Number: 1, State: "OPEN", HeadRefOID: "s1", URL: "https://github.com/a/b/pull/1", Author: "me", Repo: repo},
		{Number: 2, State: "MERGED", HeadRefOID: "s2", URL: "https://github.com/a/b/pull/2", Repo: repo},
	}
	if len(prs) != len(want) || prs[0] != want[0] || prs[1] != want[1] {
		t.Fatalf("got %+v", prs)
	}
	// No repo known: gh infers it, as before.
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "")
	if _, err := NewGH(r).PRsForCommit(context.Background(), "/d", Repo{}, "abc"); err != nil {
		t.Fatal(err)
	}
	w := r.work()
	if has(w[1], "--hostname") || !strings.HasPrefix(w[1][len(w[1])-1], "repos/{owner}/{repo}/") {
		t.Fatalf("argv %q", w[1])
	}
}

func TestPRListsRepoLimitAndAuthor(t *testing.T) {
	r := newGHRunner(func([]string) string {
		return `[{"number":3,"state":"OPEN","headRefOid":"h","url":"https://github.com/a/b/pull/3","author":{"login":"someone"},"baseRefName":"main"},
{"number":4,"state":"OPEN","headRefOid":"h","url":"https://github.com/a/b/pull/4","author":null}]`
	})
	gh := NewGH(r)
	repo := Repo{Host: "github.com", Owner: "a", Name: "b"}
	prs, err := gh.PRsForBranch(context.Background(), "/d", repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	w := r.work()
	if !has(w[0], "--limit", strconv.Itoa(PRListLimit)) || !has(w[0], "--repo", "github.com/a/b") || !has(w[0], "--head", "main") || !strings.Contains(strings.Join(w[0], " "), "author") {
		t.Fatalf("argv %q", w[0])
	}
	if len(prs) != 2 || prs[0].Author != "someone" || prs[0].BaseRef != "main" || prs[0].Repo != repo || prs[1].Author != "" {
		t.Fatalf("got %+v", prs)
	}
	if _, err := gh.OpenPRs(context.Background(), "/d", repo); err != nil {
		t.Fatal(err)
	}
	if w := r.work(); !has(w[1], "--state", "open") || has(w[1], "--head") {
		t.Fatalf("argv %q", w[1])
	}
}

// No PR lookup follows next-page links: gh api never gets --paginate and
// gh pr list asks for one page (100) at most.
func TestPRLookupsReadOnePage(t *testing.T) {
	t.Setenv("GH_REPO", "")
	t.Setenv("GH_HOST", "")
	if PRListLimit > 100 {
		t.Fatalf("PRListLimit %d is more than one page", PRListLimit)
	}
	r := newGHRunner(func([]string) string { return "[]" })
	gh := NewGH(r)
	ctx := context.Background()
	for _, repo := range []Repo{{}, {Host: "github.com", Owner: "a", Name: "b"}} {
		gh.PRsForBranch(ctx, "/d", repo, "main")
		gh.PRsForCommit(ctx, "/d", repo, "abc")
		gh.OpenPRs(ctx, "/d", repo)
		gh.Repo(ctx, repo)
	}
	w := r.work()
	if len(w) != 7 {
		t.Fatalf("%d gh calls, want 7: %q", len(w), w)
	}
	for _, argv := range w {
		if has(argv, "--paginate") {
			t.Errorf("argv %q follows next pages", argv)
		}
		for i, a := range argv {
			if a == "--limit" && (i+1 >= len(argv) || argv[i+1] != "100") {
				t.Errorf("argv %q: limit is not one page", argv)
			}
			if strings.Contains(a, "per_page=") && !strings.HasSuffix(a, "per_page=100") {
				t.Errorf("argv %q: page size", argv)
			}
		}
	}
}

// fakeGH is a gh script that logs, per call, its first two args, GH_HOST
// and whether GH_ENTERPRISE_TOKEN is set (never its value).
const fakeGH = `#!/bin/sh
printf '%s %s host=%s token=%s\n' "$1" "$2" "${GH_HOST-unset}" "${GH_ENTERPRISE_TOKEN+set}" >> "$FAKE_GH_LOG"
if [ "$1 $2" = "auth status" ]; then
  if [ "$3" = "--json" ] && [ -n "$FAKE_GH_OLD" ]; then echo "unknown flag: --json" >&2; exit 1; fi
  if [ "$3" = "--json" ]; then printf 'github.com\tsuccess\ttrue\tme\n'; else echo "  ✓ Logged in to github.com account me (keyring)"; fi
  exit 0
fi
echo '[]'
`

// gh auth status (JSON and text form) runs without GH_HOST, so gh never
// probes a host it isn't logged in to; tokens and other gh calls keep
// their environment.
func TestAuthStatusRunsWithoutGHHost(t *testing.T) {
	for _, old := range []string{"", "1"} {
		t.Run("old="+old, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "gh")
			if err := os.WriteFile(bin, []byte(fakeGH), 0o755); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(dir, "log")
			t.Setenv("FAKE_GH_LOG", log)
			t.Setenv("FAKE_GH_OLD", old)
			t.Setenv("GH_REPO", "")
			t.Setenv("GH_HOST", "github.com")
			t.Setenv("GH_ENTERPRISE_TOKEN", "not-a-real-token")
			command := CommandContext
			CommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
				if name != "gh" {
					t.Errorf("ran %q", name)
				}
				return command(ctx, bin, args...)
			}
			t.Cleanup(func() { CommandContext = command })

			if _, err := NewGH(RealRunner{}).PRsForCommit(context.Background(), dir, Repo{}, "abc"); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			var auth, api int
			for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
				switch {
				case strings.HasPrefix(line, "auth status "):
					auth++
					if line != "auth status host=unset token=set" {
						t.Errorf("auth status env: %q", line)
					}
				case strings.HasPrefix(line, "api "):
					api++
					if !strings.HasSuffix(line, " host=github.com token=set") {
						t.Errorf("api env: %q", line)
					}
				default:
					t.Errorf("unexpected call: %q", line)
				}
			}
			if wantAuth := 1 + len(old); auth != wantAuth || api != 1 {
				t.Fatalf("auth status %d times, api %d times:\n%s", auth, api, b)
			}
		})
	}
}

// A Runner that can't drop GH_HOST never runs gh auth status while it is
// set.
func TestAuthStatusRefusedWithGHHostAndPlainRunner(t *testing.T) {
	t.Setenv("GH_HOST", "evil.example")
	r := newGHRunner(nil)
	if _, err := NewGH(r).Hosts(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if len(r.calls) != 0 {
		t.Fatalf("gh ran: %q", r.calls)
	}
	t.Setenv("GH_HOST", "")
	if _, err := NewGH(r).Hosts(context.Background()); err != nil || len(r.calls) != 1 {
		t.Fatalf("no GH_HOST: %v, calls %q", err, r.calls)
	}
}

// Repo reads a fork's parent (on the fork's host) and the default
// branch, once per repo.
func TestRepoInfo(t *testing.T) {
	r := newGHRunner(func(argv []string) string {
		if has(argv, "repos/me/app") {
			return `{"parent":"acme/app","default":"trunk"}`
		}
		return `{"parent":"","default":"main"}`
	})
	gh := NewGH(r)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		info, err := gh.Repo(ctx, Repo{Host: "github.com", Owner: "me", Name: "app"})
		if err != nil || info.DefaultBranch != "trunk" || info.Parent != (Repo{Host: "github.com", Owner: "acme", Name: "app"}) {
			t.Fatalf("fork: %+v %v", info, err)
		}
		info, err = gh.Repo(ctx, Repo{Host: "github.com", Owner: "acme", Name: "app"})
		if err != nil || info.Parent.Known() {
			t.Fatalf("upstream: %+v %v", info, err)
		}
	}
	if w := r.work(); len(w) != 2 || !has(w[0], "--hostname", "github.com") {
		t.Fatalf("%d gh calls, want 2 (one per repo): %q", len(w), w)
	}
	if _, err := gh.Repo(ctx, Repo{Host: "github.com", Owner: "me"}); err == nil {
		t.Fatal("a repo with no name must fail")
	}
	if (Repo{Host: "github.com", Owner: "me", Name: "app?x=1"}).Known() {
		t.Fatal("a name GitHub doesn't allow is not a repo")
	}
}

// GH_REPO is [HOST/]OWNER/REPO or a repo URL; without a host the caller
// picks gh's default.
func TestRepoOverride(t *testing.T) {
	for _, c := range []struct {
		v    string
		want Repo
		ok   bool
	}{
		{"acme/app", Repo{Owner: "acme", Name: "app"}, true},
		{"GHE.example.com/corp/app", Repo{Host: "ghe.example.com", Owner: "corp", Name: "app"}, true},
		{"https://github.com/acme/app.git", Repo{Host: "github.com", Owner: "acme", Name: "app"}, true},
		{"git@ghe.example.com:corp/app.git", Repo{Host: "ghe.example.com", Owner: "corp", Name: "app"}, true},
		{"app", Repo{}, false},
		{"acme/", Repo{}, false},
		{"a/b/c/d", Repo{}, false},
		{"acme/my app", Repo{}, false},
	} {
		got, ok := RepoOverride(c.v)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("RepoOverride(%q) = %+v %v, want %+v %v", c.v, got, ok, c.want, c.ok)
		}
	}
}
