//go:build unix

package docker

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// A docker CLI that never answers (and leaves a child behind, like a
// CLI plugin) is killed with its whole process group on timeout.
func TestDockerHungDockerLeavesNoChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	fake := filepath.Join(dir, "docker")
	script := strings.ReplaceAll(`#!/bin/sh
sleep 600 &
echo $! > PIDFILE
sleep 600
wait
`, "PIDFILE", pidFile)
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := LookPath
	LookPath = func() (string, error) { return fake, nil }
	t.Cleanup(func() { LookPath = old })

	start := time.Now()
	r := Probe(context.Background(), Options{
		Runner:  core.RealRunner{Timeout: 7 * time.Second, KillGroup: true},
		Timeout: 2 * time.Second, Detail: true})
	if r.State != StateNoResponse {
		t.Fatalf("state = %s, want %s (%s)", r.State, StateNoResponse, r.Note)
	}
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("Probe took %v", d)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Skipf("fake docker never started its child: %v", err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d of the hung docker survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
