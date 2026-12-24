package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Proc is a running process, its current directory and the files and
// folders it has open.
type Proc struct {
	PID  int
	PPID int // parent pid (0 when unknown)
	Cmd  string
	Cwd  string
	// Open lists the files and folders the process has open (its program
	// and mapped files included), as the system reports them, sorted. A
	// process with a file open inside a folder is using that folder, wherever its working directory is.
	Open []string
	// openFold is Open in lower case, sorted (set by ParseLsof and procFS),
	// for volumes that ignore case.
	openFold []string
	// canon is set when Cwd is already canonical, so ProcsUnder doesn't
	// resolve symlinks again for every item it is asked about.
	canon bool
}

// ProcLister lists processes with their cwd.
type ProcLister interface {
	List(ctx context.Context) ([]Proc, error)
}

// SystemProcs uses one global lsof call (macOS) or /proc (Linux).
type SystemProcs struct{ R Runner }

func (s SystemProcs) List(ctx context.Context) ([]Proc, error) {
	if _, err := exec.LookPath("lsof"); err == nil {
		// Every open file, not only working directories.
		res, err := s.R.Run(ctx, "", "lsof", "+c", "0", "-n", "-P", "-w", "-FpcRftn")
		procs := ParseLsof(res.Stdout)
		// Exit 1 can include a usable inventory when lsof cannot inspect
		// some processes. A timeout or unusable output must fail closed.
		if err != nil && (res.ExitCode != 1 || ctx.Err() != nil) {
			return nil, err
		}
		for _, p := range procs {
			if p.PID > 0 && filepath.IsAbs(p.Cwd) {
				return canonicalize(procs), nil
			}
		}
		if err != nil {
			return nil, err
		}
		return nil, errors.New("lsof returned no process working directories")
	}
	if _, err := os.Stat("/proc/self/cwd"); err == nil {
		p, err := procFS()
		return canonicalize(p), err
	}
	return nil, errors.New("no lsof and no /proc")
}

// ParseLsof parses lsof -F p,c,R,f,t,n output. The file named by an "fcwd"
// set is the working directory; every other regular file or folder (types
// REG and DIR, or no type given) with an absolute name is an open file. A
// name with no f field before it (lsof -d cwd output) is the working
// directory, as before.
func ParseLsof(out string) []Proc {
	var procs []Proc
	var cur *Proc
	fd, typ, sawFD := "", "", false
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ := strconv.Atoi(line[1:])
			procs = append(procs, Proc{PID: pid})
			cur = &procs[len(procs)-1]
			fd, typ, sawFD = "", "", false
		case 'c':
			if cur != nil {
				cur.Cmd = line[1:]
			}
		case 'R':
			if cur != nil {
				cur.PPID, _ = strconv.Atoi(line[1:])
			}
		case 'f':
			fd, typ, sawFD = line[1:], "", true
		case 't':
			typ = line[1:]
		case 'n':
			if cur == nil {
				continue
			}
			name := line[1:]
			switch {
			case !sawFD || fd == "cwd":
				if cur.Cwd == "" {
					cur.Cwd = name
				}
			case fd == "rtd":
				// The process's root folder (/), not a file it uses.
			case (typ == "" || typ == "REG" || typ == "DIR") && strings.HasPrefix(name, "/"):
				cur.Open = append(cur.Open, name)
			}
		}
	}
	for i := range procs {
		procs[i].setOpen(procs[i].Open)
	}
	return procs
}

// setOpen stores the open files sorted, with their lower-case index.
func (p *Proc) setOpen(open []string) {
	sort.Strings(open)
	p.Open = slices.Compact(open)
	p.openFold = make([]string, len(p.Open))
	for i, o := range p.Open {
		p.openFold[i] = strings.ToLower(o)
	}
	sort.Strings(p.openFold)
}

// openWithin reports a name in sorted that is path or inside it.
func openWithin(sorted []string, path string) bool {
	for _, key := range []string{path, path + "/"} {
		i := sort.SearchStrings(sorted, key)
		if i < len(sorted) && Within(sorted[i], path) {
			return true
		}
	}
	return false
}

func procFS() ([]Proc, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var procs []Proc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cwd, err := os.Readlink(filepath.Join("/proc", e.Name(), "cwd"))
		if err != nil {
			continue
		}
		cmd, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		var open []string
		if fds, err := os.ReadDir(filepath.Join("/proc", e.Name(), "fd")); err == nil {
			for _, f := range fds {
				if t, err := os.Readlink(filepath.Join("/proc", e.Name(), "fd", f.Name())); err == nil && strings.HasPrefix(t, "/") {
					open = append(open, t)
				}
			}
		}
		pr := Proc{PID: pid, Cmd: strings.TrimSpace(string(cmd)), Cwd: cwd}
		pr.setOpen(open)
		procs = append(procs, pr)
	}
	return procs, nil
}

// FakeProcs is a fixed process table for tests.
type FakeProcs struct {
	Procs []Proc
	Err   error
}

func (f FakeProcs) List(context.Context) ([]Proc, error) { return f.Procs, f.Err }

// ProcsUnder returns processes using path: their canonical working
// directory is inside it, or they have it or a file or folder inside it
// open.
func ProcsUnder(procs []Proc, path string) []Proc {
	var out []Proc
	for _, p := range procs {
		if p.cwdWithin(path) || p.HasOpenWithin(path) {
			out = append(out, p)
		}
	}
	return out
}

// ProcsWorkingIn returns processes whose canonical working directory is
// inside path (a dev server working in a project), open files aside.
func ProcsWorkingIn(procs []Proc, path string) []Proc {
	var out []Proc
	for _, p := range procs {
		if p.cwdWithin(path) {
			out = append(out, p)
		}
	}
	return out
}

func (p Proc) cwdWithin(path string) bool {
	if !filepath.IsAbs(p.Cwd) {
		return false
	}
	cwd := p.Cwd
	if !p.canon {
		cwd = Canonical(cwd)
	}
	return Within(cwd, path)
}

// HasOpenWithin reports whether the process has path, or anything inside
// it, open. Open is sorted, so this is a binary search for path's prefix.
// Names are compared as the system reports them and, where the volume
// ignores case, ignoring case too.
func (p Proc) HasOpenWithin(path string) bool {
	if len(p.Open) == 0 || path == "" {
		return false
	}
	lp := strings.ToLower(path)
	if p.openFold == nil {
		// A Proc built by hand (tests): Open may not be sorted.
		folded := false
		for _, o := range p.Open {
			if Within(o, path) {
				return true
			}
			folded = folded || Within(strings.ToLower(o), lp)
		}
		return folded && CaseInsensitive(path)
	}
	// path itself sorts first; a sibling such as path+"-x" may sit between
	// path and path+"/...", so both are looked up. The volume is asked
	// about case only when a name matches with case ignored.
	if openWithin(p.Open, path) {
		return true
	}
	return openWithin(p.openFold, lp) && CaseInsensitive(path)
}

// canonicalize resolves every cwd once, up front.
func canonicalize(procs []Proc) []Proc {
	for i := range procs {
		if procs[i].Cwd != "" {
			procs[i].Cwd = Canonical(procs[i].Cwd)
		}
		procs[i].canon = true
	}
	return procs
}

// SplitSelf removes busboy's own process, the processes it started (lsof)
// and the chain of parents that share its working folder (the shell, and
// /usr/bin/time or a script that ran it) from procs. Without this, running
// "bb scan" from inside a worktree reports "4 running processes are using
// this" for processes that only exist because busboy is running. selfCwd
// must be canonical. The folder busboy runs from is reported separately
// (SELF_CWD), so it stays protected.
func SplitSelf(procs []Proc, self, parent int, selfCwd string) []Proc {
	byPID := map[int]Proc{}
	for _, p := range procs {
		byPID[p.PID] = p
	}
	drop := map[int]bool{self: true}
	for pid, seen := parent, 0; pid > 1 && seen < 64; seen++ {
		p, ok := byPID[pid]
		if !ok {
			break
		}
		cwd := p.Cwd
		if !p.canon {
			cwd = Canonical(cwd)
		}
		if cwd != selfCwd {
			break // an ancestor working somewhere else is a real user of that folder
		}
		drop[pid] = true
		pid = p.PPID
	}
	var out []Proc
	for _, p := range procs {
		if drop[p.PID] || p.PPID == self {
			continue
		}
		out = append(out, p)
	}
	return out
}

// MissingTool reports whether err is a command that is not installed (git
// not on PATH), as opposed to one that ran and failed.
func MissingTool(err error) bool { return errors.Is(err, exec.ErrNotFound) }
