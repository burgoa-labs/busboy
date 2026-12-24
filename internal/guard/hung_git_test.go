package guard

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hungGit puts a git on PATH that starts a child holding stdout and then hangs,
// like a stuck hook or credential helper. It returns the child's marker.
func hungGit(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	marker := fmt.Sprintf("%d.%d", 50+os.Getpid()%40, time.Now().Nanosecond()%1000)
	script := "#!/bin/sh\nsleep " + marker + " &\nsleep " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Cleanup(func() { exec.Command("pkill", "-f", "sleep "+marker).Run() })
	return marker
}

// A hung git can't hold the protection check. Before 0.7.5 guard ran
// git with exec.CommandContext, which waits for a grandchild that still holds stdout.
func TestGuardHungGitTimesOut(t *testing.T) {
	marker := hungGit(t)
	old := gitTimeout
	gitTimeout = 300 * time.Millisecond
	defer func() { gitTimeout = old }()
	start := time.Now()
	if why := recentActivity(t.TempDir(), time.Now().Add(-14*24*time.Hour)); why != "" {
		t.Fatalf("hung git reported activity %q", why)
	}
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("recentActivity took %v with a hung git", d)
	}
	time.Sleep(200 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep "+marker).Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("git children left running: %s", out)
	}
}
