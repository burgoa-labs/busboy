package docker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// full answers every read-only call busboy makes, Compose details included.
func full(argv []string) (core.Result, error) {
	s := strings.Join(argv, " ")
	switch {
	case strings.Contains(s, " ps -a "):
		return core.Result{Stdout: `{"Names":"db","Image":"postgres:16","Labels":"com.docker.compose.project=shop","State":"running","Size":"12MB"}`}, nil
	case strings.Contains(s, " image ls "):
		return core.Result{Stdout: `{"ID":"abc","Repository":"postgres","Tag":"16","Size":"450MB"}`}, nil
	case strings.Contains(s, " image inspect "):
		return core.Result{Stdout: `abc|{"com.docker.compose.project":"shop"}`}, nil
	}
	return ok(argv)
}

// A complete report is ok; not installed and not running are
// complete reports whose state says which; an error, a timeout or a failed
// docker system df is incomplete with ok false and an error.
func TestDockerReportStates(t *testing.T) {
	withDocker(t)
	if r := Probe(context.Background(), Options{Runner: &fakeRunner{reply: full}, Detail: true}); !r.OK || r.Incomplete || r.Error != "" || len(r.Warnings) != 0 {
		t.Fatalf("complete: %+v", r)
	}
	down := &fakeRunner{reply: func(argv []string) (core.Result, error) {
		res := core.Result{Stderr: "Cannot connect to the Docker daemon. Is the docker daemon running?", ExitCode: 1}
		return res, &core.ErrExit{Argv: argv, Res: res}
	}}
	if r := Probe(context.Background(), Options{Runner: down}); r.State != StateNotRunning || !r.OK || r.Incomplete {
		t.Fatalf("not running: %+v", r)
	}
	broken := &fakeRunner{reply: func(argv []string) (core.Result, error) {
		res := core.Result{Stderr: "permission denied while trying to connect", ExitCode: 1}
		return res, &core.ErrExit{Argv: argv, Res: res}
	}}
	if r := Probe(context.Background(), Options{Runner: broken}); r.State != StateError || r.OK || !r.Incomplete || r.Error == "" {
		t.Fatalf("error: %+v", r)
	}
	slow := runnerFunc(func(ctx context.Context, argv []string) (core.Result, error) {
		<-ctx.Done()
		return core.Result{}, ctx.Err()
	})
	if r := Probe(context.Background(), Options{Runner: slow, Timeout: 30 * time.Millisecond}); r.OK || !r.Incomplete || !strings.Contains(r.Error, "responding") {
		t.Fatalf("timeout: %+v", r)
	}
	dfFails := &fakeRunner{reply: func(argv []string) (core.Result, error) {
		if strings.Contains(strings.Join(argv, " "), " system df ") {
			return core.Result{}, &core.ErrExit{Argv: argv, Res: core.Result{ExitCode: 1}}
		}
		return full(argv)
	}}
	if r := Probe(context.Background(), Options{Runner: dfFails}); r.OK || !r.Incomplete || !strings.Contains(r.Error, "docker system df failed") {
		t.Fatalf("df failed: %+v", r)
	}
}

// A Compose detail call that fails is a warning and marks the
// report incomplete; the totals are still there.
func TestComposeDetailFailures(t *testing.T) {
	withDocker(t)
	for _, bad := range []string{" ps -a ", " image ls ", " image inspect "} {
		f := &fakeRunner{reply: func(argv []string) (core.Result, error) {
			if strings.Contains(strings.Join(argv, " "), bad) {
				return core.Result{Stderr: "boom"}, &core.ErrExit{Argv: argv, Res: core.Result{ExitCode: 1, Stderr: "boom"}}
			}
			return full(argv)
		}}
		r := Probe(context.Background(), Options{Runner: f, Detail: true})
		if r.OK || !r.Incomplete || len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "Compose details") || r.TotalBytes == 0 {
			t.Fatalf("%s failing: %+v", bad, r)
		}
	}
}
