package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/clean"
	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/stats"
)

// One move engine, one delete, one restore engine. Outside internal/clean
// no code renames or removes user items: the only os.Rename / os.Remove /
// os.RemoveAll calls are busboy's own files (atomic writes, published output,
// the auto plist, session records). Every move goes through clean.Execute
// with the protection re-check, every restore through clean.RestoreRun, and
// the only permanent delete is clean.RunEmpty.
func TestOneSharedEngine(t *testing.T) {
	allowed := map[string]bool{
		"internal/core/rename.go": true, "internal/core/rename_other.go": true, "internal/core/rename_darwin.go": true,
		"internal/core/publish.go": true, "internal/core/atomic.go": true,
		// descriptor-bound helpers used only by the delete and restore engines
		"internal/core/fsat_unix.go": true, "internal/core/fsat_darwin.go": true, "internal/core/fsat_linux.go": true,
		"cmd/busboy/auto.go":          true, // the LaunchAgent plist
		"internal/session/session.go": true, // session records
	}
	root := filepath.Join("..", "..")
	execs, restores, empties := 0, 0, 0
	for _, dir := range []string{"cmd", "internal"} {
		filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			if strings.HasPrefix(rel, "internal/clean/") || strings.HasPrefix(rel, "internal/testfix/") {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				name := pkg.Name + "." + sel.Sel.Name
				switch name {
				case "os.Rename", "os.Remove", "os.RemoveAll", "core.RenameNoClobber", "syscall.Rename", "unix.Renameat":
					if !allowed[rel] {
						t.Errorf("%s: %s outside the shared engine", fset.Position(call.Pos()), name)
					}
				case "clean.Execute":
					execs++
					hasRecheck := false
					for _, a := range call.Args {
						if lit, ok := a.(*ast.CompositeLit); ok {
							for _, el := range lit.Elts {
								if kv, ok := el.(*ast.KeyValueExpr); ok {
									if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "ProtectedNow" {
										hasRecheck = true
									}
								}
							}
						}
					}
					if !hasRecheck {
						t.Errorf("%s: clean.Execute without the protection re-check (ProtectedNow)", fset.Position(call.Pos()))
					}
				case "clean.RestoreRun":
					restores++
				case "clean.RunEmpty":
					empties++
				}
				return true
			})
			return nil
		})
	}
	if execs == 0 || restores == 0 || empties != 1 {
		t.Fatalf("engine calls: execute %d, restore %d, empty %d", execs, restores, empties)
	}
}

// The map's Remove and Undo are bb rm and bb undo: a pinned item is
// refused there too, a moved item lands in holding, and Undo restores it.
func TestMapMovesThroughTheEngine(t *testing.T) {
	f := cacheFixture(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	pinned := filepath.Join(f.Home, ".npm/_cacache")
	if c, _, e := bb(t, "protect", pinned); c != 0 {
		t.Fatalf("protect: %s", e)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := scanReport(cfg, nil, "en", 0, true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	mv := newMapMover(rep.Items)
	res, err := mv.remove([]string{pinned}, false)
	if err != nil || len(res.Moved) != 0 || len(res.Refused) != 1 || !exists(pinned) {
		t.Fatalf("map moved a pinned item: %+v %v", res, err)
	}
	yarn := filepath.Join(f.Home, ".cache/yarn")
	res, err = mv.remove([]string{yarn}, false)
	if err != nil || len(res.Moved) != 1 || res.Batch == "" || exists(yarn) {
		t.Fatalf("map remove: %+v %v", res, err)
	}
	if bs, _ := clean.Batches(); len(bs) != 1 || bs[0].ID != res.Batch {
		t.Fatal("the map's move is not a holding batch")
	}
	var u struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal(mv.undo(), &u) != nil || !u.OK || !exists(yarn) {
		t.Fatal("map undo did not restore through the restore engine")
	}
}

// Selection happens under the lock: while another run holds it, undo
// picks nothing; once free, undo with no id takes the newest batch then.
func TestUndoPicksNewestUnderTheLock(t *testing.T) {
	_, oldID, newID := holdingFixture(t)
	unlock, err := clean.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if code, out, e := bb(t, "undo", "--json"); code != 1 || !strings.Contains(out+e, "another busboy") {
		t.Fatalf("undo while locked: %d %s %s", code, out, e)
	}
	if bs, _ := clean.Batches(); len(bs) != 2 {
		t.Fatal("a locked-out undo restored")
	}
	unlock()
	code, out, _ := bb(t, "undo", "--json")
	var r struct {
		Batch string `json:"batch"`
	}
	if json.Unmarshal([]byte(out), &r) != nil || code != 0 || r.Batch != newID {
		t.Fatalf("undo: %d %s (want %s)", code, out, newID)
	}
	if bs, _ := clean.Batches(); len(bs) != 1 || bs[0].ID != oldID {
		t.Fatal("undo took more than the newest batch")
	}
}

// The run touches only the confirmed list: an item that becomes
// safe to clear after the plan was confirmed stays where it is.
func TestOnlyTheConfirmedList(t *testing.T) {
	for _, cmd := range [][]string{{"clean", "--yes"}, {"quick", "--yes"}} {
		t.Run(cmd[0], func(t *testing.T) {
			f := cacheFixture(t)
			writeSettings(t, f.Home, map[string]any{"protect_days": -1})
			late := filepath.Join(f.Home, "Library/Caches/go-build/aa/late")
			afterPlanHook = func() {
				os.MkdirAll(filepath.Dir(late), 0o755)
				os.WriteFile(late, make([]byte, 70000), 0o644)
				scopeAgeAll(t, filepath.Join(f.Home, "Library/Caches/go-build"), 60)
			}
			t.Cleanup(func() { afterPlanHook = nil })
			if code, out, e := bb(t, cmd...); code != 0 {
				t.Fatalf("%v: %d %s %s", cmd, code, out, e)
			}
			if !exists(late) {
				t.Fatalf("%v moved an item that was not on the confirmed list", cmd)
			}
			// It was safe: the next run would take it.
			afterPlanHook = nil
			if _, out, _ := bb(t, "clean", "--dry-run"); !strings.Contains(out, "go-build") {
				t.Fatalf("late item not safe after all:\n%s", out)
			}
		})
	}
	// At the prompt: the answer confirms the printed list only.
	f := cacheFixture(t)
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	late := filepath.Join(f.Home, "Library/Caches/go-build/bb/late")
	afterPlanHook = func() {
		os.MkdirAll(filepath.Dir(late), 0o755)
		os.WriteFile(late, make([]byte, 70000), 0o644)
		scopeAgeAll(t, filepath.Join(f.Home, "Library/Caches/go-build"), 60)
	}
	t.Cleanup(func() { afterPlanHook = nil })
	interactive(t, "y\n")
	if code, out, e := ttyRun("quick"); code != 0 || !exists(late) {
		t.Fatalf("quick at a prompt: %d %s %s", code, out, e)
	}
}

// Reports come only from this run: a batch another run deleted (gone
// from holding before this run) is not counted, and a move reports only the
// batch it made.
func TestOnlyWhatThisRunDid(t *testing.T) {
	f, oldID, newID := holdingFixture(t)
	// Another run deleted the newer batch already.
	bs, _ := clean.Batches()
	for _, b := range bs {
		if b.ID == newID {
			os.RemoveAll(b.Dir)
		}
	}
	code, out, _ := bb(t, "empty", "--yes", "--json")
	var m struct {
		Bytes   int64    `json:"bytes"`
		Deleted []string `json:"deleted"`
		Items   []struct {
			Path string `json:"path"`
		} `json:"deleted_items"`
	}
	if json.Unmarshal([]byte(out), &m) != nil || code != 0 || m.Bytes <= 0 || len(m.Deleted) != 1 || m.Deleted[0] != oldID || len(m.Items) != 1 || !strings.HasSuffix(m.Items[0].Path, "old-stuff") {
		t.Fatalf("empty counted another run's batch: %d %s", code, out)
	}
	if strings.Contains(out, newID) {
		t.Fatalf("empty reported a batch it did not delete: %s", out)
	}
	// A move reports only its own batch.
	writeSettings(t, f.Home, map[string]any{"protect_days": -1})
	if c, _, e := bb(t, "rm", "~/.bun/install/cache", "--yes"); c != 0 {
		t.Fatalf("rm: %s", e)
	}
	code, out, _ = bb(t, "quick", "--yes", "--json")
	var q struct {
		Batch string `json:"batch"`
		Moved []struct {
			Orig string `json:"orig"`
		} `json:"moved"`
	}
	if json.Unmarshal([]byte(out), &q) != nil || code != 0 || q.Batch == "" {
		t.Fatalf("quick: %d %s", code, out)
	}
	for _, e := range q.Moved {
		if strings.Contains(e.Orig, ".bun") {
			t.Fatalf("quick reported rm's item as its own: %s", out)
		}
	}
	bs, _ = clean.Batches()
	for _, b := range bs {
		if b.ID == q.Batch && len(b.Items) != len(q.Moved) {
			t.Fatalf("quick reported %d moved, its batch has %d", len(q.Moved), len(b.Items))
		}
	}
	// stats counts the delete once, from the log of what ran.
	// stats counts the delete once, with the bytes that delete freed.
	if st := stats.Build(time.Now()); st.FreedItems != 1 || st.FreedBytes != m.Bytes {
		t.Fatalf("stats deleted %d items, %d bytes; want 1, %d", st.FreedItems, st.FreedBytes, m.Bytes)
	}
}

// lockProbe is a terminal answer that, when the prompt reads it, checks
// whether another busboy could take the lock right then.
type lockProbe struct {
	answer   string
	read     bool
	lockFree bool
}

func (p *lockProbe) Read(b []byte) (int, error) {
	if !p.read {
		p.read = true
		if unlock, err := clean.Lock(); err == nil {
			p.lockFree = true
			unlock()
		}
	}
	if p.answer == "" {
		return 0, io.EOF
	}
	n := copy(b, p.answer)
	p.answer = p.answer[n:]
	return n, nil
}

// The lock is held while a prompt is open, so nothing can change
// holding between the list shown and the answer.
func TestLockHeldDuringPrompt(t *testing.T) {
	_, oldID, _ := holdingFixture(t)
	writeSettings(t, os.Getenv("HOME"), map[string]any{"protect_days": -1})
	for _, args := range [][]string{{"clean"}, {"quick"}, {"rm", "~/.cache/yarn"}, {"empty", oldID}} {
		interactive(t, "")
		p := &lockProbe{answer: "n\n"}
		stdin = p
		code, out, errOut := ttyRun(args...)
		if !p.read {
			t.Fatalf("%v never prompted: %d %s %s", args, code, out, errOut)
		}
		if p.lockFree {
			t.Errorf("%v: the lock was free while the prompt was open", args)
		}
	}
}
