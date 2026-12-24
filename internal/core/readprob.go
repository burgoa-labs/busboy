package core

import (
	"context"
	"errors"
	"io/fs"
	"sort"
	"sync"
	"syscall"
)

// ReadProblems collects folders a scan could not read. A scan that
// hit one is partial: it may have missed items below them.
type ReadProblems struct {
	mu    sync.Mutex
	paths map[string]string
}

type readProblemsKey struct{}

// WithReadProblems returns ctx carrying a fresh collector.
func WithReadProblems(ctx context.Context) (context.Context, *ReadProblems) {
	rp := &ReadProblems{paths: map[string]string{}}
	return context.WithValue(ctx, readProblemsKey{}, rp), rp
}

// ReadProblem records that path could not be read. Something that is gone
// (removed while the scan ran) or a path through a file is not a read
// problem.
func ReadProblem(ctx context.Context, path string, err error) {
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return
	}
	rp, _ := ctx.Value(readProblemsKey{}).(*ReadProblems)
	if rp == nil {
		return
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	if _, ok := rp.paths[path]; !ok {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // the path is already the key
		}
		rp.paths[path] = err.Error()
	}
}

// List is every recorded path and its error, sorted by path.
func (rp *ReadProblems) List() [][2]string {
	if rp == nil {
		return nil
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	out := make([][2]string, 0, len(rp.paths))
	for p, e := range rp.paths {
		out = append(out, [2]string{p, e})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}
