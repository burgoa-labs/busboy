package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Result is a finished subprocess.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Runner is the ONE way Busboy runs git, gh, lsof, ps or anything else.
// Argument slices only; never a shell string.
type Runner interface {
	Run(ctx context.Context, dir string, argv ...string) (Result, error)
}

// ErrExit wraps a non-zero exit.
type ErrExit struct {
	Argv []string
	Res  Result
}

func (e *ErrExit) Error() string {
	return fmt.Sprintf("%s: exit %d: %s", strings.Join(e.Argv, " "), e.Res.ExitCode, strings.TrimSpace(e.Res.Stderr))
}

// RealRunner executes commands with a per-call timeout.
type RealRunner struct {
	Timeout time.Duration
	// KillGroup is kept for callers. Since 0.7.5 every command runs in its own
	// process group, the whole group is killed on timeout, and Wait gives up 2 s
	// later, so a hung git hook or gh helper holding stdout can't hang busboy.
	KillGroup bool
	// NoLazyFetch, when set, adds GIT_NO_LAZY_FETCH=1 so git in a partial
	// clone never downloads missing objects (report scans stay offline).
	NoLazyFetch bool
}

// CommandContext constructs the subprocess for RealRunner. Tests can trap both
// PATH lookups and absolute executable paths at this boundary.
var CommandContext = exec.CommandContext

func (r RealRunner) Run(ctx context.Context, dir string, argv ...string) (Result, error) {
	return r.run(ctx, dir, nil, argv)
}

// UnsetRunner is a Runner that can run a command with some environment
// variables removed.
type UnsetRunner interface {
	RunUnset(ctx context.Context, dir string, unset []string, argv ...string) (Result, error)
}

// RunUnset is Run with the variables named in unset left out.
func (r RealRunner) RunUnset(ctx context.Context, dir string, unset []string, argv ...string) (Result, error) {
	return r.run(ctx, dir, unset, argv)
}

func (r RealRunner) run(ctx context.Context, dir string, unset []string, argv []string) (Result, error) {
	if len(argv) == 0 {
		return Result{}, errors.New("empty argv")
	}
	to := r.Timeout
	if to == 0 {
		to = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	cmd := CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	setKillGroup(cmd)
	// GIT_OPTIONAL_LOCKS=0 stops git status from refreshing the index, so a
	// scan never writes into a repository. GH_PROMPT_DISABLED keeps gh quiet.
	cmd.Env = append(environWithout(unset), "GIT_OPTIONAL_LOCKS=0", "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if r.NoLazyFetch {
		cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	res := Result{Stdout: out.String(), Stderr: errb.String()}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return res, &ErrExit{Argv: argv, Res: res}
		}
		return res, err
	}
	return res, nil
}

func environWithout(unset []string) []string {
	env := os.Environ()
	if len(unset) == 0 {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, u := range unset {
			drop = drop || k == u
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// RecordingRunner wraps another Runner and records every argv it is asked to run.
type RecordingRunner struct {
	Inner Runner
	mu    sync.Mutex
	calls [][]string
}

func (r *RecordingRunner) Run(ctx context.Context, dir string, argv ...string) (Result, error) {
	r.mu.Lock()
	r.calls = append(r.calls, append([]string(nil), argv...))
	r.mu.Unlock()
	return r.Inner.Run(ctx, dir, argv...)
}

// Calls returns a copy of every recorded argv.
func (r *RecordingRunner) Calls() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([][]string, len(r.calls))
	copy(out, r.calls)
	return out
}
