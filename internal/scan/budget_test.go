package scan

import (
	"context"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/core"
)

// Budget 0 runs the scan with no time limit; a positive budget is a
// deadline.
func TestBudgetZeroMeansNoLimit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var deadline bool
	runCtxHook = func(ctx context.Context) { _, deadline = ctx.Deadline() }
	t.Cleanup(func() { runCtxHook = nil })
	o := Options{Config: config.Default(), Roots: []string{t.TempDir()}, Runner: core.RealRunner{}, SkipCategories: true}
	if _, err := Run(context.Background(), o); err != nil || deadline {
		t.Fatalf("budget 0: deadline %v, err %v", deadline, err)
	}
	o.Budget = time.Minute
	if _, err := Run(context.Background(), o); err != nil || !deadline {
		t.Fatalf("budget 1m: deadline %v, err %v", deadline, err)
	}
}
