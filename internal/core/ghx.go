package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
)

// PR is the part of a GitHub pull request Busboy needs.
type PR struct {
	Number     int    `json:"number"`
	State      string `json:"state"` // OPEN, MERGED, CLOSED
	HeadRefOID string `json:"headRefOid"`
	URL        string `json:"url"`
	// Author is the login that opened the PR; "" when GitHub didn't say.
	Author string `json:"-"`
	// BaseRef is the branch an open PR goes into (OpenPRs only).
	BaseRef string `json:"-"`
	// Repo is the repo the PR was looked up in; zero when gh inferred it.
	Repo Repo `json:"-"`
}

// Repo is one GitHub repository: HOST/OWNER/NAME. The zero Repo means
// "the repo gh infers from the checkout".
type Repo struct {
	Host, Owner, Name string
}

// Known: every part is set, and owner and name are plain GitHub names.
func (r Repo) Known() bool { return r.Host != "" && ghName(r.Owner) && ghName(r.Name) }

func ghName(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	return strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") == ""
}

// String is HOST/OWNER/NAME, the form gh's --repo flag takes.
func (r Repo) String() string { return r.Host + "/" + r.Owner + "/" + r.Name }

// Same compares two repos the way GitHub does: names are case-insensitive.
func (r Repo) Same(o Repo) bool {
	return strings.EqualFold(r.Host, o.Host) && strings.EqualFold(r.Owner, o.Owner) && strings.EqualFold(r.Name, o.Name)
}

// RepoInfo is what Busboy asks GitHub about a repo.
type RepoInfo struct {
	// Parent is the repo this one is a fork of; zero when it is no fork.
	Parent Repo
	// DefaultBranch is "" when GitHub didn't say.
	DefaultBranch string
}

// PRListLimit is the most PRs one lookup returns: one page, as gh never
// follows next-page links here. A lookup that returns this many may have
// left some out.
const PRListLimit = 100

// GH looks up pull requests. dir is a checkout of the repo. A zero repo
// lets gh infer the repo from dir.
type GH interface {
	// Hosts are the hosts gh reports as logged in, each with its login
	// ("" when gh didn't say), and every host gh knows, logged in or not.
	Hosts(ctx context.Context) (Hosts, error)
	// PRsForBranch lists the PRs into repo from a branch of this name in
	// any fork, at most PRListLimit of them.
	PRsForBranch(ctx context.Context, dir string, repo Repo, branch string) ([]PR, error)
	// PRsForCommit lists the PRs of repo GitHub associates with sha, at
	// most PRListLimit of them. When
	// sha is on the default branch GitHub leaves out open PRs that also
	// carry it: the caller checks those with OpenPRs.
	PRsForCommit(ctx context.Context, dir string, repo Repo, sha string) ([]PR, error)
	// OpenPRs lists the open PRs into repo, at most PRListLimit of them.
	OpenPRs(ctx context.Context, dir string, repo Repo) ([]PR, error)
	// Repo says whether repo is a fork, and its default branch.
	Repo(ctx context.Context, repo Repo) (RepoInfo, error)
}

// Hosts is what gh auth status reports.
type Hosts struct {
	// Trusted maps each host gh is logged in to (lower case) to the
	// active account's login, "" when gh didn't say.
	Trusted map[string]string
	// Known are all hosts gh lists, logged in or not.
	Known []string
}

// RealGH shells out to the gh CLI through the Runner. Every call that
// names a host goes through run, which refuses a host gh does not report
// as logged in: a host read from a remote never reaches gh otherwise.
type RealGH struct {
	R Runner

	once     sync.Once
	hosts    Hosts
	hostsErr error

	mu    sync.Mutex
	repos map[string]repoEntry
}

type repoEntry struct {
	info RepoInfo
	err  error
}

// NewGH is a RealGH for one scan: it asks gh auth status once.
func NewGH(r Runner) *RealGH { return &RealGH{R: r} }

// errUntrusted: a host gh is not logged in to was named.
var errUntrusted = errors.New("gh is not logged in to that host")

// run runs gh against host. host "" lets gh pick the repo from dir; that
// is refused when GH_REPO would send it elsewhere, and GH_HOST must be
// trusted too.
func (g *RealGH) run(ctx context.Context, dir, host string, args ...string) (Result, error) {
	if host == "" {
		if strings.TrimSpace(os.Getenv("GH_REPO")) != "" {
			return Result{}, errors.New("gh: GH_REPO is set, so the repo must be named")
		}
		host = NormalizeHost(os.Getenv("GH_HOST"))
	}
	if host != "" {
		hosts, err := g.Hosts(ctx)
		if err != nil {
			return Result{}, err
		}
		if _, ok := hosts.Trusted[host]; !ok {
			return Result{}, errUntrusted
		}
	}
	return g.R.Run(ctx, dir, append([]string{"gh"}, args...)...)
}

// Hosts reads gh auth status once: its JSON form, else its text. Never
// --show-token; the JSON form is cut to host, state and login.
func (g *RealGH) Hosts(ctx context.Context) (Hosts, error) {
	g.once.Do(func() { g.hosts, g.hostsErr = authHosts(ctx, g.R) })
	return g.hosts, g.hostsErr
}

// authAcct is one account gh auth status lists.
type authAcct struct {
	host, login        string
	ok, active, marked bool
}

func authHosts(ctx context.Context, r Runner) (Hosts, error) {
	var accts []*authAcct
	res, err := runAuth(ctx, r, "gh", "auth", "status", "--json", "hosts",
		"--jq", `.hosts[][] | [.host, .state, (.active|tostring), (.login // "")] | @tsv`)
	var ee *ErrExit
	switch {
	case err == nil:
		for _, line := range strings.Split(res.Stdout, "\n") {
			if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 4 {
				accts = append(accts, &authAcct{host: f[0], login: f[3], ok: f[1] == "success", active: f[2] == "true", marked: true})
			}
		}
	case !errors.As(err, &ee):
		return Hosts{}, errors.New("gh auth status failed") // no gh, or it timed out
	default:
		// An older gh without --json. The text form exits 1 when an
		// account has a problem; the others are still listed.
		res, err = runAuth(ctx, r, "gh", "auth", "status")
		if err != nil && !errors.As(err, &ee) {
			return Hosts{}, errors.New("gh auth status failed")
		} else if err != nil {
			res = ee.Res
		}
		accts = parseAuthText(res.Stdout + "\n" + res.Stderr)
	}
	h := Hosts{Trusted: map[string]string{}}
	for _, a := range accts {
		host := NormalizeHost(a.host)
		if host == "" {
			continue
		}
		h.Known = addString(h.Known, host)
		if a.ok && (!a.marked || a.active) {
			h.Trusted[host] = a.login
		}
	}
	return h, nil
}

// authUnset are left out of gh auth status's environment: gh adds
// GH_HOST's host to the ones it checks, sending that host's token, even
// when gh was never logged in there.
var authUnset = []string{"GH_HOST"}

// runAuth runs gh auth status without authUnset. A Runner that can't
// drop them runs it as is only when none is set.
func runAuth(ctx context.Context, r Runner, argv ...string) (Result, error) {
	if u, ok := r.(UnsetRunner); ok {
		return u.RunUnset(ctx, "", authUnset, argv...)
	}
	for _, k := range authUnset {
		if os.Getenv(k) != "" {
			return Result{}, errors.New("gh auth status: " + k + " is set")
		}
	}
	return r.Run(ctx, "", argv...)
}

// parseAuthText reads "✓ Logged in to HOST account LOGIN (...)" (or the
// older "as LOGIN"), "X Failed to log in to HOST ..." and the
// "- Active account: true|false" line that follows each.
func parseAuthText(out string) []*authAcct {
	var accts []*authAcct
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(l, "✓ Logged in to ")
		if !ok {
			rest, _ = strings.CutPrefix(l, "X Failed to log in to ")
		}
		switch {
		case rest != l:
			f := strings.Fields(rest)
			a := &authAcct{ok: ok}
			if len(f) > 0 {
				a.host = f[0]
			}
			if len(f) > 2 && (f[1] == "account" || f[1] == "as") {
				a.login = f[2]
			}
			accts = append(accts, a)
		case strings.HasPrefix(l, "- Active account:") && len(accts) > 0:
			a := accts[len(accts)-1]
			a.marked, a.active = true, strings.HasSuffix(l, "true")
		}
	}
	return accts
}

func addString(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func (g *RealGH) PRsForBranch(ctx context.Context, dir string, repo Repo, branch string) ([]PR, error) {
	return g.prList(ctx, dir, repo, "--head", branch, "--state", "all")
}

func (g *RealGH) OpenPRs(ctx context.Context, dir string, repo Repo) ([]PR, error) {
	return g.prList(ctx, dir, repo, "--state", "open")
}

func (g *RealGH) prList(ctx context.Context, dir string, repo Repo, filter ...string) ([]PR, error) {
	args := []string{"pr", "list"}
	if !repo.Known() {
		repo = Repo{}
	} else {
		args = append(args, "--repo", repo.String())
	}
	args = append(args, filter...)
	args = append(args, "--json", "number,state,headRefOid,url,author,baseRefName", "--limit", strconv.Itoa(PRListLimit))
	res, err := g.run(ctx, dir, repo.Host, args...)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		PR
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
		BaseRef string `json:"baseRefName"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &raw); err != nil {
		return nil, err
	}
	var prs []PR
	for _, p := range raw {
		pr := p.PR
		pr.BaseRef, pr.Repo = p.BaseRef, repo
		if p.Author != nil {
			pr.Author = p.Author.Login
		}
		prs = append(prs, pr)
	}
	return prs, nil
}

func (g *RealGH) PRsForCommit(ctx context.Context, dir string, repo Repo, sha string) ([]PR, error) {
	// A known repo is named in full, host and path together. Only the
	// first page is read.
	path := "repos/{owner}/{repo}"
	args := []string{"api"}
	if !repo.Known() {
		repo = Repo{}
	} else {
		args = append(args, "--hostname", repo.Host)
		path = "repos/" + repo.Owner + "/" + repo.Name
	}
	args = append(args, path+"/commits/"+sha+"/pulls?per_page="+strconv.Itoa(PRListLimit))
	res, err := g.run(ctx, dir, repo.Host, args...)
	if err != nil {
		return nil, err
	}
	type rawPR struct {
		Number   int     `json:"number"`
		State    string  `json:"state"`
		MergedAt *string `json:"merged_at"`
		HTMLURL  string  `json:"html_url"`
		User     *struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	var page []rawPR
	if err := json.Unmarshal([]byte(res.Stdout), &page); err != nil {
		return nil, err
	}
	var prs []PR
	for _, p := range page {
		st := strings.ToUpper(p.State)
		if p.MergedAt != nil {
			st = "MERGED"
		}
		pr := PR{Number: p.Number, State: st, HeadRefOID: p.Head.SHA, URL: p.HTMLURL, Repo: repo}
		if p.User != nil {
			pr.Author = p.User.Login
		}
		prs = append(prs, pr)
	}
	return prs, nil
}

func (g *RealGH) Repo(ctx context.Context, repo Repo) (RepoInfo, error) {
	if !repo.Known() {
		return RepoInfo{}, errors.New("gh repo: no repo")
	}
	key := strings.ToLower(repo.String())
	g.mu.Lock()
	e, ok := g.repos[key]
	g.mu.Unlock()
	if ok {
		return e.info, e.err
	}
	res, err := g.run(ctx, "", repo.Host, "api", "--hostname", repo.Host, "repos/"+repo.Owner+"/"+repo.Name,
		"--jq", `{parent: (.parent.full_name // ""), default: (.default_branch // "")}`)
	if err == nil {
		var raw struct{ Parent, Default string }
		if err = json.Unmarshal([]byte(res.Stdout), &raw); err == nil {
			e.info.DefaultBranch = raw.Default
			if o, n, ok := strings.Cut(raw.Parent, "/"); ok {
				e.info.Parent = Repo{Host: repo.Host, Owner: o, Name: n} // a fork lives on its parent's host
			}
		}
	}
	e.err = err
	if ctx.Err() == nil {
		g.mu.Lock()
		if g.repos == nil {
			g.repos = map[string]repoEntry{}
		}
		g.repos[key] = e
		g.mu.Unlock()
	}
	return e.info, e.err
}

// Remote is what Busboy reads from a git remote URL.
type Remote struct {
	// Host is the lower-case host name, without user or port (see
	// NormalizeHost); "" when the URL names none.
	Host string
	// Owner and Repo are the parts of an OWNER/REPO path (Repo without
	// .git); both "" when the path has another shape.
	Owner, Repo string
	// SSH: the host may be an ssh alias (scp-like or ssh:// URL).
	SSH bool
	// Local: a path or file:// URL, on this Mac.
	Local bool
}

// ParseRemote reads https://host/OWNER/REPO(.git), git@host:OWNER/REPO.git,
// ssh://git@host[:port]/OWNER/REPO.git, an ssh alias host:OWNER/REPO, or
// a local path.
func ParseRemote(url string) Remote {
	u := strings.TrimSpace(url)
	var r Remote
	var auth, path string
	switch {
	case u == "":
		return Remote{}
	case strings.HasPrefix(strings.ToLower(u), "file://"):
		return Remote{Local: true}
	case strings.Contains(u, "://"):
		scheme := strings.ToLower(u[:strings.Index(u, "://")])
		rest := u[strings.Index(u, "://")+3:]
		i := strings.Index(rest, "/")
		if i <= 0 {
			return Remote{}
		}
		auth, path = rest[:i], rest[i+1:]
		r.SSH = scheme == "ssh" || scheme == "git+ssh" || scheme == "ssh+git"
		if j := strings.LastIndex(auth, "@"); j >= 0 {
			auth = auth[j+1:]
		}
		if j := strings.LastIndex(auth, ":"); j >= 0 && !strings.Contains(auth, "]") {
			auth = auth[:j] // port
		}
	default:
		// scp-like [user@]host:path. A local path has no colon before its
		// first slash.
		i := strings.Index(u, ":")
		if i < 0 || strings.Contains(u[:i], "/") {
			return Remote{Local: true}
		}
		if i == 0 {
			return Remote{}
		}
		auth, path = u[:i], u[i+1:]
		if j := strings.LastIndex(auth, "@"); j >= 0 {
			auth = auth[j+1:]
		}
		r.SSH = true
	}
	if auth == "" {
		return Remote{}
	}
	r.Host = NormalizeHost(auth)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" && !strings.HasPrefix(parts[0], "~") {
		r.Owner, r.Repo = parts[0], strings.TrimSuffix(parts[1], ".git")
		if r.Repo == "" {
			r.Owner = ""
		}
	}
	return r
}

// RepoOverride reads a GH_REPO value: [HOST/]OWNER/REPO or a repo URL.
// Host is "" when the value names none (gh then picks one). ok is false
// when it is neither.
func RepoOverride(v string) (r Repo, ok bool) {
	v = strings.TrimSpace(v)
	if strings.Contains(v, "://") || strings.HasPrefix(v, "git@") {
		u := ParseRemote(v)
		r = Repo{Host: u.Host, Owner: u.Owner, Name: u.Repo}
		return r, r.Known()
	}
	parts := strings.Split(v, "/")
	switch len(parts) {
	case 2:
		r = Repo{Owner: parts[0], Name: parts[1]}
		return r, ghName(r.Owner) && ghName(r.Name)
	case 3:
		r = Repo{Host: NormalizeHost(parts[0]), Owner: parts[1], Name: parts[2]}
		return r, r.Known() && !strings.ContainsAny(r.Host, " \t\r\n")
	}
	return Repo{}, false
}

// NormalizeHost is host in lower case, with GitHub's SSH-over-HTTPS-port
// endpoint (ssh.github.com, port 443) read as github.com: the same
// repositories, the same accounts.
func NormalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "ssh.github.com" {
		return "github.com"
	}
	return h
}

// URLHost is the lower-case host of an http(s) URL such as a PR's html
// URL, without user or port, or "".
func URLHost(url string) string {
	u := strings.TrimSpace(url)
	lower := strings.ToLower(u)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return ""
	}
	return ParseRemote(u).Host
}

// FakeGH is an in-memory GH for tests.
type FakeGH struct {
	// ByBranch and ByCommit answer for every repo, unless ByRepoBranch
	// names the repo ("HOST/OWNER/NAME branch", lower case).
	ByBranch     map[string][]PR
	ByCommit     map[string][]PR
	ByRepoBranch map[string][]PR
	// Open answers OpenPRs for every repo; OpenErr fails it.
	Open    []PR
	OpenErr error
	Err     error
	// RepoErrs fails every PR lookup of a repo ("HOST/OWNER/NAME", lower
	// case).
	RepoErrs map[string]error
	// User is the login on github.com, unless Logins is set: the hosts gh
	// is logged in to, each with its login. HostsErr fails Hosts.
	User     string
	Logins   map[string]string
	HostsErr error
	// Repos answers Repo ("HOST/OWNER/NAME", lower case); a repo not in it
	// is no fork. RepoErr fails Repo.
	Repos   map[string]RepoInfo
	RepoErr error

	mu    sync.Mutex
	asked []Repo
}

func (f *FakeGH) Hosts(context.Context) (Hosts, error) {
	if f.HostsErr != nil {
		return Hosts{}, f.HostsErr
	}
	h := Hosts{Trusted: map[string]string{}}
	if f.Logins == nil {
		h.Trusted["github.com"] = f.User
	}
	for k, v := range f.Logins {
		h.Trusted[k] = v
	}
	for k := range h.Trusted {
		h.Known = append(h.Known, k)
	}
	return h, nil
}

// lookup records repo and says whether to fail; like RealGH it refuses
// a host gh is not logged in to.
func (f *FakeGH) lookup(repo Repo) error {
	f.mu.Lock()
	f.asked = append(f.asked, repo)
	f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if repo.Known() {
		h, _ := f.Hosts(context.Background())
		if _, ok := h.Trusted[repo.Host]; !ok {
			return errUntrusted
		}
		if err := f.RepoErrs[strings.ToLower(repo.String())]; err != nil {
			return err
		}
	}
	return nil
}

func (f *FakeGH) PRsForBranch(_ context.Context, _ string, repo Repo, branch string) ([]PR, error) {
	if err := f.lookup(repo); err != nil {
		return nil, err
	}
	if prs, ok := f.ByRepoBranch[strings.ToLower(repo.String())+" "+branch]; ok && repo.Known() {
		return prs, nil
	}
	return f.ByBranch[branch], nil
}

func (f *FakeGH) PRsForCommit(_ context.Context, _ string, repo Repo, sha string) ([]PR, error) {
	if err := f.lookup(repo); err != nil {
		return nil, err
	}
	return f.ByCommit[sha], nil
}

func (f *FakeGH) OpenPRs(_ context.Context, _ string, repo Repo) ([]PR, error) {
	if err := f.lookup(repo); err != nil {
		return nil, err
	}
	if f.OpenErr != nil {
		return nil, f.OpenErr
	}
	return f.Open, nil
}

func (f *FakeGH) Repo(_ context.Context, repo Repo) (RepoInfo, error) {
	if f.RepoErr != nil {
		return RepoInfo{}, f.RepoErr
	}
	return f.Repos[strings.ToLower(repo.String())], nil
}

// Asked are the repos PR lookups were made for, in order.
func (f *FakeGH) Asked() []Repo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Repo(nil), f.asked...)
}
