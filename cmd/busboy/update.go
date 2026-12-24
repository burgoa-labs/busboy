package main

// The update notice (0.8.0). At most once a day, on an interactive run,
// busboy asks GitHub for the latest release in the background (1.5 s
// timeout) and caches the answer in ~/.busboy/update-check.json. When a newer
// version is known it prints one line on stderr, at most once a day. It never
// updates itself and never prints with --json or in MCP mode.
//
// The run that starts the day's check claims it in the cache first (under a
// file lock, so concurrent runs don't all ask), with a random token, and
// starts the check in a detached copy of busboy (--update-fetch <token>), so
// no command ever waits for the network and the check still finishes after
// the command has exited; its answer is written to the cache for a later run
// to show. The fetch uses the token once, only while the claim is fresh, and
// writes its answer only if the cache still holds its own claim (or none).
// A claim whose check never wrote an answer (it couldn't start, or died) is
// retried after updateClaimFor. The notice is claimed the same way, so it
// prints once, and only once it is saved as shown.
//
// Off with "update_check": false in ~/.busboy/settings.json,
// BUSBOY_NO_UPDATE_CHECK=1, DO_NOT_TRACK=1, or in CI.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
)

// updateURL is GitHub's latest-release endpoint. Tests point it at an
// httptest server; empty turns the check off (TestMain does that).
var updateURL = "https://api.github.com/repos/burgoa-labs/busboy/releases/latest"

// updateTimeout bounds the request.
const updateTimeout = 1500 * time.Millisecond

var updateHTTP = &http.Client{Timeout: updateTimeout}

const updateEvery = 24 * time.Hour

// updateClaimFor is how long a started check holds its claim. Another run
// in that window doesn't ask again; a claim whose check never wrote an
// answer (the detached check couldn't start or died, or the in-process
// fallback was cut short by the command exiting) is retried after it, and
// its token is no longer accepted.
const updateClaimFor = 10 * time.Minute

type updateCache struct {
	CheckedAt  time.Time `json:"checked_at"`
	ClaimedAt  time.Time `json:"claimed_at,omitempty"`  // a run started a check then
	ClaimToken string    `json:"claim_token,omitempty"` // the started check's token
	ClaimUsed  bool      `json:"claim_used,omitempty"`  // a fetch has taken the token (no replay)
	Latest     string    `json:"latest,omitempty"`
	NotifiedAt time.Time `json:"notified_at,omitempty"`
}

func updateCachePath() string { return filepath.Join(clean.Dir(), "update-check.json") }

func readUpdateCache() updateCache {
	var c updateCache
	if b, err := os.ReadFile(updateCachePath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func writeUpdateCache(c updateCache) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(clean.Dir(), 0o700); err != nil {
		return err
	}
	return core.WriteFileAtomic(updateCachePath(), append(b, '\n'), 0o600)
}

// updateFetchArg starts the hidden detached check: busboy re-runs itself with
// it and the claim's token in its own session, so the check finishes and
// writes the cache even when the command that started it has already exited.
// Nothing waits for it.
const updateFetchArg = "--update-fetch"

// updateFetchMain handles "busboy --update-fetch [token]". It reports whether
// args were that.
func updateFetchMain(args []string) bool {
	if len(args) < 1 || len(args) > 2 || args[0] != updateFetchArg {
		return false
	}
	token := ""
	if len(args) == 2 {
		token = args[1]
	}
	runUpdateFetch(token)
	return true
}

// spawnUpdateFetch starts the detached check. Tests replace it with an
// in-process check.
var spawnUpdateFetch = func(token string) error {
	_, err := startUpdateFetch(token)
	return err
}

// updateFetchExe is the program the detached check runs: busboy itself.
var updateFetchExe = os.Executable

// startUpdateFetch starts the check in its own session. It is reaped (an
// asynchronous Wait, like the error sender) if busboy is still running when
// it exits, so a long-running busboy (bb mcp) never collects zombies.
func startUpdateFetch(token string) (*exec.Cmd, error) {
	exe, err := updateFetchExe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, updateFetchArg, token)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	return cmd, nil
}

func newClaimToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// takeFetchClaim decides, under the lock, whether this fetch may ask GitHub,
// and returns the claim token the fetch's answer belongs to. With a token,
// it must be the cache's claim, fresh (claimed less than updateClaimFor
// ago) and not used yet; it is marked used, so a replay of the same command
// line asks nothing. Without one (busboy --update-fetch run by hand), it
// asks only when the cache is a day old and no other run holds a fresh
// claim, and it takes its own claim first. If the claim can't be saved, it
// asks nothing.
func takeFetchClaim(token string, now time.Time) (string, bool) {
	mine, ok := "", false
	held := withUpdateLockWait(2*time.Second, func() {
		c := readUpdateCache()
		if token != "" {
			if c.ClaimToken != token || c.ClaimUsed || !within(c.ClaimedAt, now, updateClaimFor) {
				return // another run's claim, a replay, or an expired claim
			}
			c.ClaimUsed = true
		} else {
			if within(c.CheckedAt, now, updateEvery) || within(c.ClaimedAt, now, updateClaimFor) {
				return
			}
			if token = newClaimToken(); token == "" {
				return
			}
			c.ClaimedAt, c.ClaimToken, c.ClaimUsed = now, token, true
		}
		mine, ok = token, writeUpdateCache(c) == nil
	})
	return mine, held && ok
}

// runUpdateFetch is the detached check: it asks GitHub (1.5 s timeout) and
// writes the answer, unless the check was turned off since it was started or
// takeFetchClaim says no.
func runUpdateFetch(token string) {
	if updateCheckOff() != "" {
		return
	}
	mine, ok := takeFetchClaim(token, updateClock())
	if !ok {
		return
	}
	latest, err := fetchLatest(updateURL, updateHTTP)
	saveFetchResult(mine, latest, err, updateClock())
}

// updateClock is the fetch's clock; tests that drive startUpdateCheck with
// made-up times set it to the same times.
var updateClock = time.Now

// saveFetchResult writes a fetch's answer, only while the cache's claim is
// still this fetch's: once a claim expired and another run claimed the check
// (or a newer check finished), the late answer is dropped. A result older
// than the cached one is never written over it.
func saveFetchResult(mine, latest string, err error, now time.Time) {
	withUpdateLockWait(2*time.Second, func() {
		c := readUpdateCache() // keep a notice another run recorded meanwhile
		if c.ClaimToken != mine || mine == "" {
			return // another claim replaced this one, or a newer check already finished
		}
		at := now
		if !c.ClaimedAt.IsZero() {
			at = c.ClaimedAt // the time the run that started the check saw
		}
		if !c.CheckedAt.IsZero() && at.Before(c.CheckedAt) {
			return // older than the newest result: never overwrite it
		}
		c.CheckedAt = at
		c.ClaimedAt, c.ClaimToken, c.ClaimUsed = time.Time{}, "", false
		if err == nil {
			c.Latest = latest
		}
		// A failed check also waits a day: offline is not worth retrying every run.
		writeUpdateCache(c)
	})
}

// withUpdateLock runs f holding an exclusive lock on the update cache, so
// concurrent busboy runs claim a check or a notice exactly once. The lock is
// held only for a read and a write. If the lock can't be taken (a read-only
// home), f runs anyway: the worst case is a duplicate check, never a failure.
func withUpdateLock(f func()) bool {
	if os.MkdirAll(clean.Dir(), 0o700) != nil {
		f()
		return false
	}
	fh, err := os.OpenFile(filepath.Join(clean.Dir(), "update-check.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		f()
		return false
	}
	defer fh.Close()
	// Non-blocking: if another run holds the lock, skip rather than stall.
	if syscall.Flock(int(fh.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	defer syscall.Flock(int(fh.Fd()), syscall.LOCK_UN)
	f()
	return true
}

// withUpdateLockWait is withUpdateLock for the background fetch, which no
// one waits on: it retries a busy lock for up to d (the run that started it
// may be printing its notice) instead of skipping at once.
func withUpdateLockWait(d time.Duration, f func()) bool {
	deadline := time.Now().Add(d)
	for {
		ran := false
		held := withUpdateLock(func() { ran = true; f() })
		if held || ran || time.Now().After(deadline) {
			return held
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func within(t, now time.Time, d time.Duration) bool {
	return !t.IsZero() && now.Sub(t) < d && !t.After(now)
}

// updateCheckOff names what turned the check off, or "".
func updateCheckOff() string {
	switch {
	case updateURL == "":
		return "disabled"
	case envOn("BUSBOY_NO_UPDATE_CHECK"):
		return "BUSBOY_NO_UPDATE_CHECK"
	case envOn("DO_NOT_TRACK"):
		return "DO_NOT_TRACK"
	case inCI():
		return "CI"
	}
	if p := supportSettings().UpdateCheck; p != nil && !*p {
		return "update_check"
	}
	return ""
}

// updateRun is one command's check; the notice comes from the cache only.
type updateRun struct {
	cache updateCache
}

// startUpdateCheck starts a background check when the cache is a day old
// and no other run has claimed the check. The claim is written before the
// request goes out, so a run that exits early (or a run started meanwhile)
// doesn't send another. It returns nil when the check is off.
func startUpdateCheck(now time.Time) *updateRun {
	if updateCheckOff() != "" {
		return nil
	}
	u := &updateRun{}
	claimed := false
	token := newClaimToken()
	held := withUpdateLock(func() {
		c := readUpdateCache()
		u.cache = c
		if token == "" || within(c.CheckedAt, now, updateEvery) || within(c.ClaimedAt, now, updateClaimFor) {
			return
		}
		c.ClaimedAt, c.ClaimToken, c.ClaimUsed = now, token, false // a replaced (expired) claim starts unused
		if writeUpdateCache(c) != nil {
			return // the claim couldn't be saved: don't ask
		}
		u.cache, claimed = c, true
	})
	if !held {
		claimed = false // no lock, no durable claim: don't ask
	}
	if !claimed {
		return u
	}
	// The check runs in a detached copy of busboy, so a fast command exiting
	// doesn't lose it; its answer is shown by a later run. If it can't start,
	// fall back to this process (abandoned if the command exits first).
	if spawnUpdateFetch(token) != nil {
		go runUpdateFetch(token)
	}
	return u
}

func fetchLatest(url string, client *http.Client) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "busboy/"+canonicalVersion())
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	var rel struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", err
	}
	v := strings.TrimPrefix(strings.TrimSpace(rel.Tag), "v")
	if rel.Draft || rel.Prerelease || parseVersion(v) == nil {
		return "", fmt.Errorf("no usable release")
	}
	return v, nil
}

// notify prints the one-line notice when a newer version is known (from an
// earlier run's check) and the user hasn't seen it today. It never waits
// for a check this run started. The notice is claimed under the lock, so
// two runs at once print it once.
func (u *updateRun) notify(w io.Writer, now time.Time) {
	show := ""
	withUpdateLock(func() {
		c := readUpdateCache() // the newest answer, whoever wrote it
		if c.Latest == "" || !newerVersion(c.Latest, version) || within(c.NotifiedAt, now, updateEvery) {
			return
		}
		c.NotifiedAt = now
		if writeUpdateCache(c) != nil {
			return // not saved as shown: say nothing, rather than every run
		}
		show = c.Latest
	})
	if show == "" {
		return
	}
	lang := i18n.Detect("")
	fmt.Fprintln(w, i18n.T(lang, "ui.update.available", map[string]string{"latest": show, "current": version, "cmd": upgradeHint()}))
}

// upgradeHint is how this copy of busboy was installed, as a command.
func upgradeHint() string {
	exe, err := os.Executable()
	if err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
	}
	if strings.Contains(exe, "/Cellar/") || strings.Contains(exe, "/Caskroom/") || strings.Contains(exe, "/homebrew/") || strings.Contains(exe, "/linuxbrew/") {
		return "`brew upgrade busboy`"
	}
	return "`go install github.com/burgoa-labs/busboy/cmd/busboy@latest`"
}

// parseVersion reads 1.2.3 or 1.2.3-pre. nil when it isn't one.
func parseVersion(v string) []int {
	nums, pre, _ := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	parts := strings.Split(nums, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return nil
	}
	out := make([]int, 4)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	out[3] = 1 // a release sorts after its pre-releases
	if pre != "" {
		out[3] = 0
	}
	return out
}

// newerVersion reports whether latest is newer than current. A current
// version busboy can't read (a dev build) never gets the notice.
func newerVersion(latest, current string) bool {
	l, c := parseVersion(latest), parseVersion(current)
	if l == nil || c == nil {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}
