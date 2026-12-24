package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every command is killed with its children on timeout, and Run returns
// even when a grandchild still holds stdout (a stuck git hook, a gh helper). Before
// 0.7.5 only docker calls did this; a hung git or gh hung the whole scan.
func TestRunnerKillsHungGrandchildren(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	marker := fmt.Sprintf("%d.%d", 40+os.Getpid()%50, time.Now().Nanosecond()%1000)
	start := time.Now()
	_, err := RealRunner{Timeout: 300 * time.Millisecond}.Run(context.Background(), "", "sh", "-c", "sleep "+marker+" & sleep "+marker)
	if err == nil {
		t.Fatal("want a timeout error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run took %v; a grandchild holding stdout kept it waiting", d)
	}
	time.Sleep(200 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep "+marker).Output(); strings.TrimSpace(string(out)) != "" {
		exec.Command("pkill", "-f", "sleep "+marker).Run()
		t.Fatalf("children left running: %s", out)
	}
}

// Concurrent atomic writers never leave a mixed file or temp files.
func TestWriteFileAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := strings.Repeat(fmt.Sprintf("%02d", i), 20000)
			if err := WriteFileAtomic(p, []byte(body), 0o600); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, _ := os.ReadFile(p)
	if len(b) != 40000 || strings.Count(string(b), string(b[:2])) != 20000 {
		t.Fatalf("mixed content (%d bytes)", len(b))
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("temp files left: %v", ents)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}
