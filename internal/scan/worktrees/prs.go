package worktrees

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
)

// prLookup is what lookupPRs found: the PRs, what gh auth status said
// (for the login on each host), and each check it couldn't make, in the
// words of a PROBE_FAILED reason. Each of those keeps the folder.
type prLookup struct {
	prs       []core.PR
	hosts     core.Hosts
	unchecked []string
}

func (l *prLookup) note(what string) {
	for _, w := range l.unchecked {
		if w == what {
			return
		}
	}
	l.unchecked = append(l.unchecked, what)
}

func (l *prLookup) add(prs ...core.PR) {
	for _, p := range prs {
		dup := false
		for _, q := range l.prs {
			dup = dup || (p.URL != "" && p.URL == q.URL)
		}
		if !dup {
			l.prs = append(l.prs, p)
		}
	}
}

// notGitHub are public hosts known not to be GitHub.
var notGitHub = map[string]bool{"gitlab.com": true, "bitbucket.org": true}

// lookupPRs asks GitHub for the PRs from branch (or, with a detached HEAD,
// the PRs that contain head) in every GitHub repo named by any fetch or
// push URL of any remote, their fork parents, and GH_REPO's repo. Only
// hosts gh is logged in to are asked. A URL it can't read or place, a host
// gh isn't logged in to, or a failed lookup is noted; the PRs it did find
// still count. With no remote on a possible GitHub host and no GH_REPO,
// gh infers the repo as before, and its error is returned.
func lookupPRs(ctx context.Context, gh core.GH, g core.Git, dir, branch, head string) (prLookup, error) {
	var l prLookup
	if branch == "" {
		// Ancestry checks need the whole history.
		if out, err := g.Out(ctx, dir, "rev-parse", "--is-shallow-repository"); err != nil || strings.TrimSpace(out) != "false" {
			l.note("which PRs contain this commit (a shallow clone, or git could not say)")
		}
	}
	var hostsErr error
	asked := false
	trusted := func(host string) bool {
		if !asked {
			l.hosts, hostsErr = gh.Hosts(ctx)
			asked = true
		}
		_, ok := l.hosts.Trusted[host]
		return hostsErr == nil && ok
	}
	untrusted := func(host string) {
		if hostsErr != nil {
			l.note("PRs on " + host + " (could not ask gh which hosts it is logged in to)")
		} else {
			l.note("PRs on " + host + " (gh is not logged in there)")
		}
	}
	var repos []core.Repo
	addRepo := func(r core.Repo) {
		for _, x := range repos {
			if x.Same(r) {
				return
			}
		}
		repos = append(repos, r)
	}

	urls, err := remoteURLs(ctx, g, dir)
	if err != nil {
		l.note("PRs (could not read the remote URLs)")
	}
	sawGitHub := err != nil
	// An ssh alias counts only when the host it reaches is known: ssh -G
	// says, unless git runs its own ssh command (which may not read the
	// ssh config) for a host that is not well known or trusted.
	custom := -1
	resolve := func(alias string) string {
		if custom < 0 {
			custom = 0
			_, err := g.Out(ctx, dir, "config", "--get", "core.sshCommand")
			var ee *core.ErrExit
			if os.Getenv("GIT_SSH") != "" || os.Getenv("GIT_SSH_COMMAND") != "" || !errors.As(err, &ee) || ee.Res.ExitCode != 1 {
				custom = 1
			}
		}
		if custom == 0 {
			return sshHostname(ctx, g, dir, alias)
		}
		if alias == "github.com" || notGitHub[alias] || trusted(alias) {
			return alias
		}
		return ""
	}
	for _, url := range urls {
		u := core.ParseRemote(url)
		if u.Local {
			continue
		}
		sawGitHub = true
		host := u.Host
		if host == "" {
			l.note("PRs (could not read a remote URL)")
			continue
		}
		if u.SSH {
			if host = resolve(u.Host); host == "" {
				l.note("PRs on " + u.Host + " (could not tell which host this ssh alias reaches)")
				continue
			}
		}
		if notGitHub[host] {
			continue
		}
		if !trusted(host) {
			untrusted(host)
			continue
		}
		r := core.Repo{Host: host, Owner: u.Owner, Name: u.Repo}
		if !r.Known() {
			l.note("PRs on " + host + " (could not read the repo from a remote URL)")
			continue
		}
		addRepo(r)
	}
	if v := strings.TrimSpace(os.Getenv("GH_REPO")); v != "" {
		sawGitHub = true
		r, ok := core.RepoOverride(v)
		switch {
		case !ok:
			l.note("PRs of GH_REPO (could not read its value)")
		case r.Host == "":
			// gh's default host: GH_HOST, else the only host it knows,
			// else github.com.
			r.Host = core.NormalizeHost(os.Getenv("GH_HOST"))
			if r.Host == "" {
				trusted("")
				switch {
				case hostsErr != nil:
					l.note("PRs of GH_REPO (could not tell which GitHub host it means)")
				case len(l.hosts.Known) == 1:
					r.Host = l.hosts.Known[0]
				default:
					r.Host = "github.com"
				}
			}
		}
		if ok && r.Host != "" {
			if trusted(r.Host) {
				addRepo(r)
			} else {
				untrusted(r.Host)
			}
		}
	}

	// A fork's PRs usually go to its parent (asked in turn).
	defaults := map[string]string{}
	for i := 0; i < len(repos); i++ {
		r := repos[i]
		info, err := gh.Repo(ctx, r)
		if err != nil {
			l.note("whether " + r.String() + " is a fork whose parent has PRs (GitHub didn't answer)")
			continue
		}
		defaults[strings.ToLower(r.String())] = info.DefaultBranch
		if info.Parent.Known() {
			addRepo(info.Parent)
		}
	}

	inferred := !sawGitHub
	if inferred {
		repos = []core.Repo{{}} // gh picks the repo, as before
	}
	for _, r := range repos {
		name := "its repo"
		if r.Known() {
			name = r.String()
		}
		var got []core.PR
		var err error
		if branch != "" {
			got, err = gh.PRsForBranch(ctx, dir, r, branch)
			if err == nil && len(got) >= core.PRListLimit {
				l.note("every PR from a branch with this name in " + name + " (GitHub lists at least " + strconv.Itoa(core.PRListLimit) + ")")
			}
		} else {
			got, err = gh.PRsForCommit(ctx, dir, r, head)
			if err == nil && len(got) >= core.PRListLimit {
				l.note("every PR in " + name + " that contains this commit (GitHub lists at least " + strconv.Itoa(core.PRListLimit) + ")")
			}
			if err == nil && !hasOpen(got) {
				err = openPRsWithCommit(ctx, gh, g, dir, r, name, defaults[strings.ToLower(r.String())], head, &l)
			}
		}
		if err != nil {
			if inferred {
				return l, err
			}
			l.note("PRs in " + name + " (the lookup failed)")
			continue
		}
		l.add(got...)
	}
	if len(l.prs) > 0 {
		trusted("") // the logins, for the wording only
	}
	// The user's own open PR first: that is the one the reason names.
	sort.SliceStable(l.prs, func(i, j int) bool {
		return prWhose(l.prs[i], l.hosts) == "mine" && prWhose(l.prs[j], l.hosts) != "mine"
	})
	return l, nil
}

// remoteURLs are every fetch and push URL of every remote, as git reads
// them (insteadOf rewrites applied). err: one or more couldn't be read.
func remoteURLs(ctx context.Context, g core.Git, dir string) (urls []string, err error) {
	out, err := g.Out(ctx, dir, "remote")
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Fields(out) {
		if strings.HasPrefix(name, "-") {
			err = errors.New("remote name starts with -")
			continue
		}
		for _, args := range [][]string{{"remote", "get-url", "--all", name}, {"remote", "get-url", "--push", "--all", name}} {
			o, gerr := g.Out(ctx, dir, args...)
			if gerr != nil {
				err = gerr
				continue
			}
			for _, line := range strings.Split(o, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					urls = append(urls, line)
				}
			}
		}
	}
	return urls, err
}

// sshHostname is the host ssh connects to for alias (ssh -G reads the
// config without connecting), lower case, or "" when it can't tell.
func sshHostname(ctx context.Context, g core.Git, dir, alias string) string {
	if alias == "" || alias[0] == '-' || strings.ContainsAny(alias, " \t\r\n'\"\\") {
		return ""
	}
	res, err := g.R.Run(ctx, dir, "ssh", "-G", "--", alias)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok && strings.EqualFold(k, "hostname") {
			return core.NormalizeHost(v)
		}
	}
	return ""
}

// openPRsWithCommit adds to l the open PRs into repo whose head contains
// head, other than ones into its default branch (which can't carry a
// commit already on it, and which the commit lookup lists when the
// commit isn't). A list cut at PRListLimit or a comparison git can't make
// is noted.
func openPRsWithCommit(ctx context.Context, gh core.GH, g core.Git, dir string, repo core.Repo, name, def, head string, l *prLookup) error {
	open, err := gh.OpenPRs(ctx, dir, repo)
	if err != nil {
		return err
	}
	if len(open) >= core.PRListLimit {
		l.note("whether an open PR in " + name + " contains this commit (at least " + strconv.Itoa(core.PRListLimit) + " open PRs, too many to check)")
	}
	for _, p := range open {
		if p.State != "OPEN" || (def != "" && p.BaseRef == def) {
			continue
		}
		ok, err := g.IsAncestor(ctx, dir, head, p.HeadRefOID)
		switch {
		case err != nil:
			l.note("whether open PR #" + strconv.Itoa(p.Number) + " contains this commit (could not compare it with this checkout)")
		case ok:
			l.add(p)
		}
	}
	return nil
}

func hasOpen(prs []core.PR) bool {
	for _, p := range prs {
		if p.State == "OPEN" {
			return true
		}
	}
	return false
}

// openPRReason says an open PR keeps the folder, and whose it is: the
// user's (its author is the gh login on its host), someone else's, or,
// when either is unknown, neither.
func openPRReason(p core.PR, hosts core.Hosts, detached bool) core.Reason {
	args := map[string]string{"pr": strconv.Itoa(p.Number)}
	if repo := prRepoName(p); repo != "" {
		match := ".branch"
		if detached {
			match = ".commit"
		}
		args["repo"], args["form"] = repo, prWhose(p, hosts)+match
	}
	return core.NewReason(core.OpenPR, core.Block, args, p.URL)
}

func prWhose(p core.PR, hosts core.Hosts) string {
	host := p.Repo.Host
	if host == "" {
		host = core.URLHost(p.URL)
	}
	login := hosts.Trusted[host]
	switch {
	case p.Author == "" || login == "":
		return "unknown"
	case strings.EqualFold(p.Author, login):
		return "mine"
	}
	return "other"
}

// prRepoName is OWNER/NAME from the PR's URL (https://HOST/OWNER/NAME/
// pull/N), else from the repo it was looked up in, or "".
func prRepoName(p core.PR) string {
	r := p.Repo
	if parts := strings.Split(p.URL, "/"); core.URLHost(p.URL) != "" && len(parts) > 4 {
		r = core.Repo{Host: parts[2], Owner: parts[3], Name: parts[4]}
	}
	if !r.Known() {
		return ""
	}
	return r.Owner + "/" + r.Name
}
