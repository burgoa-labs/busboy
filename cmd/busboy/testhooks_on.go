//go:build bbtesthooks

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// Test builds only (go build -tags bbtesthooks): BUSBOY_TEST_PAUSE=point1,point2
// and BUSBOY_TEST_PAUSE_DIR=dir make the binary stop at those points, write
// dir/<point>.reached (with the path), and wait until dir/<point>.go exists,
// so a test process can change the filesystem at exactly that moment.
func init() {
	// BUSBOY_TEST_FAIL=syncdir: every folder sync after an atomic write fails.
	if strings.Contains(os.Getenv("BUSBOY_TEST_FAIL"), "syncdir") {
		core.SyncDirHook = func(dir string) error { return errors.New("injected folder sync failure") }
	}
	points := os.Getenv("BUSBOY_TEST_PAUSE")
	dir := os.Getenv("BUSBOY_TEST_PAUSE_DIR")
	if points == "" || dir == "" {
		return
	}
	want := map[string]bool{}
	for _, p := range strings.Split(points, ",") {
		want[strings.TrimSpace(p)] = true
	}
	core.PauseHook = func(point, path string) {
		if !want[point] {
			return
		}
		_ = os.WriteFile(filepath.Join(dir, point+".reached"), []byte(path), 0o600)
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, point+".go")); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
