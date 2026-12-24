//go:build unix

package core

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A timed-out command run with KillGroup takes its children with it
// (docker CLI plugins can outlive a killed docker info).
func TestRunnerKillGroupReapsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	start := time.Now()
	_, err := RealRunner{Timeout: time.Second, KillGroup: true}.Run(context.Background(), "",
		"sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run took %v", d)
	}
	b, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		// sh didn't get to start the child before the timeout (a loaded machine): nothing to reap.
		t.Skipf("child never started within the timeout: %v", rerr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
