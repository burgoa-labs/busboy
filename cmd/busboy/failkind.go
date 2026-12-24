package main

// Error kinds (0.8.0). A failing command's kind is decided where the error is
// produced, from the error's type (errors.Is / errors.As), never from the
// text it prints: the same failure has the same kind in every language.
// Commands that only return an exit code mark the kind with setFailKind at
// the error site; run() reads it once the command returns. With no kind set,
// exit 2 counts as usage_or_refused and anything else as other.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"sync"
	"syscall"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
)

const (
	kindPanic          = "panic"
	kindConfig         = "config"
	kindBadJSON        = "bad_json"
	kindDiskFull       = "disk_full"
	kindPermission     = "permission"
	kindTimeout        = "timeout"
	kindNetwork        = "network"
	kindLocked         = "locked"
	kindIncomplete     = "incomplete"
	kindNotFound       = "not_found"
	kindUsage          = "usage"
	kindRefused        = "refused"
	kindUsageOrRefused = "usage_or_refused"
	kindOther          = "other"
)

// knownKinds is every kind busboy defines. A recorded kind outside it (an
// old or edited last-error.json) is shown as other.
var knownKinds = map[string]bool{kindPanic: true, kindConfig: true, kindBadJSON: true, kindDiskFull: true, kindPermission: true,
	kindTimeout: true, kindNetwork: true, kindLocked: true, kindIncomplete: true, kindNotFound: true, kindUsage: true,
	kindRefused: true, kindUsageOrRefused: true, kindOther: true}

// failKind is the kind of the current command's failure, set where the
// error is produced. The first kind set in a run wins: it is the root cause.
var failKind struct {
	mu   sync.Mutex
	kind string
}

func setFailKind(k string) {
	failKind.mu.Lock()
	defer failKind.mu.Unlock()
	if failKind.kind == "" && knownKinds[k] {
		failKind.kind = k
	}
}

// takeFailKind returns the kind set during this run and clears it.
func takeFailKind() string {
	failKind.mu.Lock()
	defer failKind.mu.Unlock()
	k := failKind.kind
	failKind.kind = ""
	return k
}

// exitKind is the kind for a run that exited with code: the one set at the
// error site, or one from the exit code alone.
func exitKind(code int) string {
	if k := takeFailKind(); k != "" {
		return k
	}
	if code == 2 {
		return kindUsageOrRefused
	}
	return kindOther
}

// errKind classifies an error by its type and wrapped causes.
func errKind(err error) string {
	if err == nil {
		return ""
	}
	var cfgErrs config.Errors
	var cfgErr *config.Error
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	var netErr net.Error
	var opErr *net.OpError
	var urlErr *url.Error
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return kindDiskFull
	case errors.Is(err, fs.ErrPermission): // EACCES and EPERM too
		return kindPermission
	case errors.Is(err, clean.ErrLocked):
		return kindLocked
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout():
		return kindTimeout
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.As(err, &urlErr):
		return kindNetwork
	case errors.As(err, &cfgErrs) || errors.As(err, &cfgErr):
		return kindConfig
	case errors.Is(err, clean.ErrSettingsJSON) || errors.As(err, &syn) || errors.As(err, &typ):
		return kindBadJSON
	case errors.Is(err, fs.ErrNotExist):
		return kindNotFound
	}
	return kindOther
}

// failErr records err's kind for this run and returns it.
func failErr(err error) string {
	k := errKind(err)
	setFailKind(k)
	return k
}

// printErr prints err as commands always have and records its kind.
func printErr(w io.Writer, err error) {
	fmt.Fprintln(w, err)
	failErr(err)
}

// usageFail marks this run's failure as a usage mistake (a bad flag, an
// unknown command, a missing argument).
func usageFail() { setFailKind(kindUsage) }
