package docker

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string
	reply func(argv []string) (core.Result, error)
}

func (f *fakeRunner) Run(ctx context.Context, dir string, argv ...string) (core.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, argv)
	f.mu.Unlock()
	return f.reply(argv)
}

const dfOut = `{"Active":"2","Reclaimable":"1.5GB (60%)","Size":"2.5GB","TotalCount":"5","Type":"Images"}
{"Active":"1","Reclaimable":"10MB (50%)","Size":"20MB","TotalCount":"3","Type":"Containers"}
{"Active":"1","Reclaimable":"300MB (75%)","Size":"400MB","TotalCount":"4","Type":"Local Volumes"}
{"Active":"0","Reclaimable":"800MB","Size":"800MB","TotalCount":"12","Type":"Build Cache"}`

const dfV = `{"Images":[{"Repository":"postgres","Tag":"16","ID":"abc","Size":"450MB","Containers":"1","CreatedSince":"2 weeks ago"},{"Repository":"node","Tag":"20","ID":"def","Size":"1.1GB","Containers":"0"}],"Containers":[{"Names":"db","Image":"postgres:16","State":"running","Status":"Up 2 hours","Size":"12MB (virtual 462MB)"}],"Volumes":[{"Name":"pgdata","Links":"1","Size":"100MB"}],"BuildCache":[{"ID":"x","Size":"500MB"},{"ID":"y","Size":"300MB"}]}`

func withDocker(t *testing.T) {
	old := LookPath
	LookPath = func() (string, error) { return "/fake/docker", nil }
	t.Cleanup(func() { LookPath = old })
}

func ok(argv []string) (core.Result, error) {
	s := strings.Join(argv, " ")
	switch {
	case strings.Contains(s, " info "):
		return core.Result{Stdout: `"27.3.1"|"/var/lib/docker"|"Docker Desktop"`}, nil
	case strings.Contains(s, " df -v "):
		return core.Result{Stdout: dfV}, nil
	case strings.Contains(s, " df "):
		return core.Result{Stdout: dfOut}, nil
	}
	return core.Result{}, &core.ErrExit{Argv: argv, Res: core.Result{ExitCode: 1}}
}

// A full report: totals, reclaimable, detail, suggestions; never a mutating argv.
func TestDockerReportAndNeverMutates(t *testing.T) {
	withDocker(t)
	f := &fakeRunner{reply: ok}
	r := Probe(context.Background(), Options{Runner: f, Detail: true})
	if r.State != StateOK || r.ServerVersion != "27.3.1" || r.DataRoot != "/var/lib/docker" {
		t.Fatalf("report = %+v", r)
	}
	if r.TotalBytes != 2_500_000_000+20_000_000+400_000_000+800_000_000 || r.ReclaimableBytes != 1_500_000_000+10_000_000+300_000_000+800_000_000 {
		t.Fatalf("totals %d / %d", r.TotalBytes, r.ReclaimableBytes)
	}
	if len(r.Images) != 2 || r.Images[0].Repository != "node" || r.BuildCacheBytes != 800_000_000 || len(r.Volumes) != 1 || r.Containers[0].Size != 12_000_000 {
		t.Fatalf("detail = %+v", r)
	}
	var cmds []string
	for _, s := range r.Suggestions {
		cmds = append(cmds, s.Command)
	}
	if strings.Join(cmds, ",") != "docker builder prune,docker container prune,docker image prune,docker image prune -a,docker volume prune" {
		t.Fatalf("suggestions = %v", cmds)
	}
	for _, c := range f.calls {
		if Forbidden(c[1:]) {
			t.Fatalf("mutating docker call: %v", c)
		}
	}
	if len(f.calls) != 5 {
		t.Fatalf("calls = %v", f.calls)
	}
}

// docker missing is a plain state, not an error.
func TestDockerNotInstalled(t *testing.T) {
	old := LookPath
	LookPath = func() (string, error) { return "", context.Canceled }
	t.Cleanup(func() { LookPath = old })
	r := Probe(context.Background(), Options{Runner: &fakeRunner{reply: ok}})
	if r.State != StateNotInstalled || !strings.Contains(r.Note, "isn't installed") || len(r.Suggestions) != 0 {
		t.Fatalf("%+v", r)
	}
}

// Daemon down, and a daemon that never answers (timeout).
func TestDockerNotRunningAndTimeout(t *testing.T) {
	withDocker(t)
	down := &fakeRunner{reply: func(argv []string) (core.Result, error) {
		res := core.Result{Stderr: "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", ExitCode: 1}
		return res, &core.ErrExit{Argv: argv, Res: res}
	}}
	if r := Probe(context.Background(), Options{Runner: down}); r.State != StateNotRunning {
		t.Fatalf("down: %+v", r)
	}
	hang := &fakeRunner{}
	hang.reply = func(argv []string) (core.Result, error) { return core.Result{}, nil }
	slow := core.Runner(runnerFunc(func(ctx context.Context, argv []string) (core.Result, error) {
		<-ctx.Done()
		return core.Result{}, ctx.Err()
	}))
	start := time.Now()
	r := Probe(context.Background(), Options{Runner: slow, Timeout: 50 * time.Millisecond})
	if r.State != StateNoResponse || time.Since(start) > 5*time.Second || !strings.Contains(r.Note, "responding") {
		t.Fatalf("hang: %+v", r)
	}
}

type runnerFunc func(ctx context.Context, argv []string) (core.Result, error)

func (f runnerFunc) Run(ctx context.Context, dir string, argv ...string) (core.Result, error) {
	return f(ctx, argv)
}

func TestDKParseSize(t *testing.T) {
	for in, want := range map[string]int64{"0B": 0, "512kB": 512_000, "1.5GB (60%)": 1_500_000_000, "12MB (virtual 462MB)": 12_000_000, "2KiB": 2048, "": 0, "3.2TB": 3_200_000_000_000} {
		if got := ParseSize(in); got != want {
			t.Fatalf("%q = %d, want %d", in, got, want)
		}
	}
	if !Forbidden([]string{"system", "prune"}) || Forbidden([]string{"system", "df", "-v", "--format", "{{json .}}"}) {
		t.Fatal("Forbidden")
	}
}
