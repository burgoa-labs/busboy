package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// buildBusboyWith builds the real busboy binary with the given -X overrides, so
// subprocess tests can point the update check and error reports at local servers.
func buildBusboyWith(t *testing.T, x ...string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "busboy")
	args := []string{"build", "-o", bin}
	if len(x) > 0 {
		args = append(args, "-ldflags", strings.Join(x, " "))
	}
	args = append(args, ".")
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if h := os.Getenv("R4_REAL_HOME"); h != "" {
		cmd.Env = append(cmd.Env, "GOMODCACHE="+filepath.Join(h, "go", "pkg", "mod"), "GOCACHE="+filepath.Join(h, "Library", "Caches", "go-build"))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// ptyCommand runs busboy attached to a pseudo-terminal, so it counts as an
// interactive run (the update check only runs then).
func ptyCommand(bin string, args ...string) *exec.Cmd {
	if runtime.GOOS == "linux" { // util-linux script takes the command as one string
		parts := []string{bin}
		for _, a := range args {
			parts = append(parts, strconv.Quote(a))
		}
		return exec.Command("script", "-q", "-e", "-c", strings.Join(parts, " "), "/dev/null")
	}
	return exec.Command("script", append([]string{"-q", "/dev/null", bin}, args...)...)
}

func updateCheckEnv(home string) []string {
	return []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "BUSBOY_LANG=en"}
}

// A fast command exits at once, the detached check finishes after it
// and writes the cache, and only one request goes out.
func TestUpdateCheckSurvivesFastExit(t *testing.T) {
	f := optOutFixture(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(700 * time.Millisecond) // slower than the command
		fmt.Fprint(w, `{"tag_name":"v9.9.9"}`)
	}))
	defer srv.Close()
	bin := buildBusboyWith(t, "-X main.updateURL="+srv.URL)
	start := time.Now()
	c := ptyCommand(bin, "status")
	c.Env = updateCheckEnv(f.Home)
	if out, err := c.CombinedOutput(); err != nil || c.ProcessState.ExitCode() != 0 {
		t.Fatalf("first launch: %v %s", err, out)
	}
	if d := time.Since(start); d > 600*time.Millisecond {
		t.Errorf("fast command took %v; it waited on the update check", d)
	}
	cache := filepath.Join(f.Home, ".busboy", "update-check.json")
	deadline := time.Now().Add(6 * time.Second)
	for {
		b, _ := os.ReadFile(cache)
		if strings.Contains(string(b), "9.9.9") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("detached check never wrote the cache: %s", b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// the second launch exits 0 and shows the notice (stderr, through the pty)
	c = ptyCommand(bin, "status")
	c.Env = updateCheckEnv(f.Home)
	out, err := c.CombinedOutput()
	if err != nil || c.ProcessState.ExitCode() != 0 {
		t.Fatalf("second launch: %v exit %d\n%s", err, c.ProcessState.ExitCode(), out)
	}
	if !strings.Contains(string(out), "busboy 9.9.9 is available") {
		t.Errorf("second launch didn't show the notice:\n%s", out)
	}
	time.Sleep(300 * time.Millisecond)
	if h := atomic.LoadInt32(&hits); h != 1 {
		t.Errorf("hits %d, want 1", h)
	}
}

// An unwritable ~/.busboy means no claim can be saved, so no request.
func TestNoClaimNoRequest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := optOutFixture(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		fmt.Fprint(w, `{"tag_name":"v9.9.9"}`)
	}))
	defer srv.Close()
	bin := buildBusboyWith(t, "-X main.updateURL="+srv.URL)
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	c := ptyCommand(bin, "status")
	c.Env = updateCheckEnv(f.Home)
	c.CombinedOutput()
	time.Sleep(700 * time.Millisecond)
	if h := atomic.LoadInt32(&hits); h != 0 {
		t.Errorf("%d requests without a saved claim", h)
	}
}

// An error report being sent delays exit by at most the small grace,
// even when the endpoint never answers.
func TestErrorReportExitBounded(t *testing.T) {
	f := optOutFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
	}))
	defer srv.Close()
	bin := buildBusboyWith(t, "-X main.telemetryEndpoint="+srv.URL)
	dir := filepath.Join(f.Home, ".busboy")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"error_reports":true,"install_id":"0123456789abcdef0123456789abcdef"}`), 0o600)
	bad := filepath.Join(f.Home, "broken.yaml")
	os.WriteFile(bad, []byte("categories: [\n"), 0o600)
	start := time.Now()
	c := exec.Command(bin, "scan", "--config", bad)
	c.Env = append(updateCheckEnv(f.Home), "BUSBOY_NO_UPDATE_CHECK=1")
	out, _ := c.CombinedOutput()
	d := time.Since(start)
	t.Logf("exit after %v: %s", d, out)
	if d > 2*time.Second {
		t.Errorf("exit took %v with a stalled telemetry endpoint", d)
	}
	if _, err := os.Stat(filepath.Join(dir, "last-error.json")); err != nil {
		t.Errorf("failure not recorded: %v", err)
	}
}

// JSON mode is read the way the flags are parsed. "--" is never a
// flag's value (scan --roots -- --json is a missing --roots value, and the
// --json after "--" is a word), and a flag is never another flag's value.
func TestJSONAfterDashDashValue(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"scan", "--roots", "--", "--json"}, false},
		{[]string{"scan", "--roots", "--json"}, true},
		{[]string{"scan", "--json", "--json=false"}, false},
		{[]string{"scan", "--json=false", "--json"}, true},
		{[]string{"scan", "--roots=--json"}, false},
		{[]string{"report", "--", "--json"}, false}, // "--" ends the flags
		{[]string{"scan", "--", "--json"}, false},
		{[]string{"rm", "3", "--json"}, true}, // flags may follow arguments
		{[]string{"rm", "--", "--json"}, false},
	} {
		if got := supportJSON(c.args); got != c.want {
			t.Errorf("supportJSON(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}
