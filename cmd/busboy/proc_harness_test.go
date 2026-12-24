package main

// Process-level harness: the tests in proc_*_test.go run the real bb binary
// as separate processes, in a throwaway HOME and TMPDIR, and check real exit
// codes and the real filesystem. The binary is built once with the
// bbtesthooks tag, which only adds BUSBOY_TEST_PAUSE (stop at a named point
// until the test says go), so a test can change the filesystem at exactly
// the moment that matters, from another process.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

var procBin struct {
	once sync.Once
	dir  string
	path string
	err  error
}

// cleanupProcBin removes the built binary (called from TestMain).
func cleanupProcBin() {
	if procBin.dir != "" {
		_ = os.RemoveAll(procBin.dir)
	}
}

// bbBinary builds bb (with the test hooks) once per test run.
func bbBinary(t *testing.T) string {
	t.Helper()
	procBin.once.Do(func() {
		dir, err := os.MkdirTemp("", "bb-proc-bin-")
		if err != nil {
			procBin.err = err
			return
		}
		procBin.dir = dir
		out := filepath.Join(dir, "bb")
		cmd := exec.Command("go", "build", "-tags", "bbtesthooks", "-o", out, ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			procBin.err = errors.New("go build: " + err.Error() + "\n" + string(b))
			return
		}
		procBin.path = out
	})
	if procBin.err != nil {
		t.Fatal(procBin.err)
	}
	return procBin.path
}

// procWorld is one throwaway HOME for real bb processes.
type procWorld struct {
	t     *testing.T
	Root  string
	Home  string
	Tmp   string
	Pause string
	bin   string
	extra []string
}

// newProcWorld makes a throwaway HOME whose config only looks inside it.
func newProcWorld(t *testing.T) *procWorld {
	t.Helper()
	root := core.Canonical(t.TempDir())
	w := &procWorld{t: t, Root: root, Home: filepath.Join(root, "home"), Tmp: filepath.Join(root, "tmp"), Pause: filepath.Join(root, "pause"), bin: bbBinary(t)}
	for _, d := range []string{filepath.Join(w.Home, ".busboy"), filepath.Join(w.Home, "code"), w.Tmp, w.Pause} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	def, err := os.ReadFile(filepath.Join("..", "..", "internal", "config", "default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s := regexp.MustCompile(`worktree_roots:\n(  - .*\n)+`).ReplaceAllString(string(def), "worktree_roots:\n  - ~/code/*-worktrees\n")
	s = strings.ReplaceAll(s, `"/private/tmp/*"`, `"~/systmp/*"`)
	s = strings.ReplaceAll(s, `"/private/var/folders/*/*/T/*"`, `"~/var-folders/T/*"`)
	s = strings.ReplaceAll(s, `"/private/var/folders/*/*/C/*"`, `"~/var-folders/C/*"`)
	if strings.Contains(s, `"/private`) || strings.Contains(s, `"/tmp`) || strings.Contains(s, `"/var`) {
		t.Fatal("proc world config still reaches a system folder")
	}
	w.write(".busboy/config.yaml", s)
	w.write(".busboy/settings.json", `{"update_check": false}`)
	w.write(".gitconfig", "[init]\n\tdefaultBranch = main\n[user]\n\tname = Fixture\n\temail = fixture@example.invalid\n")
	return w
}

func (w *procWorld) write(rel, content string) string {
	w.t.Helper()
	p := filepath.Join(w.Home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *procWorld) env(pause string) []string {
	gitDir := "/usr/bin"
	if p, err := exec.LookPath("git"); err == nil {
		gitDir = filepath.Dir(p)
	}
	env := []string{
		"HOME=" + w.Home, "TMPDIR=" + w.Tmp + "/", "USER=" + os.Getenv("USER"),
		"PATH=" + gitDir + ":/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C.UTF-8", "NO_COLOR=1", "BUSBOY_NO_UI=1", "TERM=dumb",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(w.Home, ".gitconfig"),
		"BUSBOY_NO_UPDATE_CHECK=1", "DO_NOT_TRACK=1",
	}
	if pause != "" {
		env = append(env, "BUSBOY_TEST_PAUSE="+pause, "BUSBOY_TEST_PAUSE_DIR="+w.Pause)
	}
	return append(env, w.extra...)
}

func (w *procWorld) cmd(pause string, args ...string) *exec.Cmd {
	if !core.Within(w.Home, w.Root) {
		w.t.Fatal("unsafe world")
	}
	c := exec.Command(w.bin, args...)
	c.Env = w.env(pause)
	c.Dir = w.Home
	return c
}

// bb runs one bb process to the end: exit code, stdout, stderr.
func (w *procWorld) bb(args ...string) (int, string, string) {
	w.t.Helper()
	return w.bbIn("", args...)
}

// bbIn runs bb with stdin.
func (w *procWorld) bbIn(stdin string, args ...string) (int, string, string) {
	w.t.Helper()
	c := w.cmd("", args...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	c.Stdin = strings.NewReader(stdin)
	err := c.Run()
	return exitCode(w.t, err), out.String(), errb.String()
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	t.Fatalf("run bb: %v", err)
	return -1
}

// procRun is a bb process started in the background.
type procRun struct {
	w    *procWorld
	c    *exec.Cmd
	out  bytes.Buffer
	errb bytes.Buffer
	done chan error
}

// start runs bb in the background, stopping at the named pause points.
func (w *procWorld) start(pause string, args ...string) *procRun {
	w.t.Helper()
	return w.startIn("", pause, args...)
}

// startIn is start with stdin.
func (w *procWorld) startIn(stdin, pause string, args ...string) *procRun {
	w.t.Helper()
	r := &procRun{w: w, c: w.cmd(pause, args...), done: make(chan error, 1)}
	r.c.Stdout, r.c.Stderr = &r.out, &r.errb
	r.c.Stdin = strings.NewReader(stdin)
	if err := r.c.Start(); err != nil {
		w.t.Fatal(err)
	}
	go func() { r.done <- r.c.Wait() }()
	w.t.Cleanup(func() {
		select {
		case <-r.done:
		default:
			_ = r.c.Process.Kill()
		}
	})
	return r
}

// waitPoint waits until the process reached a pause point and returns the
// path it reported there.
func (r *procRun) waitPoint(point string) string {
	r.w.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(r.w.Pause, point+".reached")); err == nil {
			return string(b)
		}
		select {
		case err := <-r.done:
			r.done <- err
			r.w.t.Fatalf("bb exited before %s: %v\nstdout: %s\nstderr: %s", point, err, r.out.String(), r.errb.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.w.t.Fatalf("bb never reached %s\nstdout: %s\nstderr: %s", point, r.out.String(), r.errb.String())
	return ""
}

// release lets the process go on past a pause point.
func (r *procRun) release(point string) {
	r.w.t.Helper()
	if err := os.WriteFile(filepath.Join(r.w.Pause, point+".go"), nil, 0o600); err != nil {
		r.w.t.Fatal(err)
	}
}

// wait waits for the process to exit.
func (r *procRun) wait() (int, string, string) {
	r.w.t.Helper()
	select {
	case err := <-r.done:
		return exitCode(r.w.t, err), r.out.String(), r.errb.String()
	case <-time.After(120 * time.Second):
		_ = r.c.Process.Kill()
		r.w.t.Fatalf("bb did not finish\nstdout: %s\nstderr: %s", r.out.String(), r.errb.String())
	}
	return -1, "", ""
}

// exists reports whether p exists (without following a final symlink).
func pexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
