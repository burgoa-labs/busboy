package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/burgoa-labs/busboy/internal/deps"
)

func ageAll(t *testing.T, root string, days int) {
	t.Helper()
	old := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			os.Chtimes(p, old, old)
		}
		return nil
	})
}

// depsFixture: an old, untouched project with node_modules, node_modules/.cache,
// .venv and a Rust target, plus a safe bun cache.
func depsFixture(t *testing.T) *sessionWorld {
	t.Helper()
	v := sessionFixture(t)
	p := v.project
	put := func(rel string, n int) {
		q := filepath.Join(p, rel)
		os.MkdirAll(filepath.Dir(q), 0o755)
		os.WriteFile(q, make([]byte, n), 0o644)
	}
	os.WriteFile(filepath.Join(p, ".gitignore"), []byte("node_modules/\n.venv/\ntarget/\n"), 0o644)
	put("package.json", 20)
	put("pnpm-lock.yaml", 20)
	put("node_modules/left-pad/index.js", 400000)
	put(".venv/lib/site.py", 300000)
	put("uv.lock", 20)
	put("Cargo.toml", 20)
	put("target/debug/app", 300000)
	ageProject(t, p)
	ageAll(t, p, 60)
	return v
}

func TestDependencyFoldersExcluded(t *testing.T) {
	v := depsFixture(t)
	nm := filepath.Join(v.project, "node_modules")
	for _, args := range [][]string{{"quick", "--dry-run"}, {"clean", "--dry-run"}, {"clean", "--dry-run", "--include-review"}, {"clean", "--dry-run", nm}, {"clean", "--dry-run", "--include-review", filepath.Join(v.project, ".venv")}} {
		code, out, errb := bb(t, args...)
		for _, bad := range []string{"node_modules\n", "/node_modules ", "node_modules/", ".venv", "/target"} {
			_ = bad
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "Not cleaning") || strings.Contains(line, "reinstall needed") || strings.Contains(line, "skipped") {
				continue
			}
		}
		_ = code
		_ = errb
		// Planned items are listed before any "Not cleaning" section.
		plan := out
		if i := strings.Index(out, "Not cleaning"); i >= 0 {
			plan = out[:i]
		}
		for _, d := range []string{"app/node_modules ", "app/.venv", "app/target"} {
			if strings.Contains(plan, d) && !strings.Contains(plan, d[:len(d)-1]+"/.cache") {
				// allow node_modules/.cache lines
				for _, line := range strings.Split(plan, "\n") {
					if strings.Contains(line, d) && !strings.Contains(line, "node_modules/.cache") {
						t.Errorf("%v planned a dependency folder: %s", args, line)
					}
				}
			}
		}
	}
	// node_modules/.cache stays removable and plannable.
	_, out, _ := bb(t, "clean", "--dry-run")
	if !strings.Contains(out, "node_modules/.cache") {
		t.Errorf("node_modules/.cache missing from clean plan:\n%s", out)
	}
	tier, _ := reviewTier(t, "app/node_modules")
	if tier != "reinstall" {
		t.Errorf("node_modules review tier = %s, want reinstall", tier)
	}
	if tier, _ := reviewTier(t, "node_modules/.cache"); tier != "removable" {
		t.Errorf(".cache tier = %s, want removable", tier)
	}
}

func TestRmDependencyFolder(t *testing.T) {
	v := depsFixture(t)
	nm := filepath.Join(v.project, "node_modules")
	code, out, errb := bb(t, "rm", nm, "--dry-run")
	if code != 0 || !strings.Contains(out, "pnpm i") || !strings.Contains(out, "undo") {
		t.Fatalf("dry run plan: code %d\n%s\n%s", code, out, errb)
	}
	code, out, errb = bb(t, "rm", nm, "--yes")
	if code != 2 || !strings.Contains(errb, "--reinstall-ok") {
		t.Fatalf("rm --yes without --reinstall-ok: code %d\n%s\n%s", code, out, errb)
	}
	code, out, _ = bb(t, "rm", nm, "--yes", "--json")
	if code != 2 || !strings.Contains(out, "--reinstall-ok") {
		t.Fatalf("json refusal: code %d %s", code, out)
	}
	if _, err := os.Stat(nm); err != nil {
		t.Fatal("node_modules was moved despite refusal")
	}
	code, out, errb = bb(t, "rm", nm, "--yes", "--reinstall-ok", "--json")
	if code != 0 {
		t.Fatalf("rm with --reinstall-ok: %d\n%s\n%s", code, out, errb)
	}
	if _, err := os.Stat(nm); err == nil {
		t.Fatal("node_modules still there")
	}
	if code, out, errb = bb(t, "undo"); code != 0 {
		t.Fatalf("undo %d %s %s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(nm, "left-pad/index.js")); err != nil {
		t.Fatal("undo did not restore node_modules")
	}
	// A young node_modules that the scan doesn't list can still be named.
	young := filepath.Join(v.f.Home, "code", "fresh")
	os.MkdirAll(filepath.Join(young, "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(young, "node_modules", "x", "i.js"), make([]byte, 1000), 0o644)
	os.WriteFile(filepath.Join(young, "package-lock.json"), []byte("{}"), 0o644)
	code, out, errb = bb(t, "rm", filepath.Join(young, "node_modules"), "--dry-run")
	if code != 0 || !strings.Contains(out, "npm i") {
		t.Fatalf("young node_modules: %d\n%s\n%s", code, out, errb)
	}
}

func TestProtectionStillApplies(t *testing.T) {
	v := sessionFixture(t) // recent project: protected
	p := v.project
	os.WriteFile(filepath.Join(p, "node_modules", "a.js"), make([]byte, 10), 0o644)
	ageAll(t, filepath.Join(p, "node_modules"), 60)
	code, _, errb := bb(t, "rm", filepath.Join(p, "node_modules"), "--yes", "--reinstall-ok")
	if code == 0 || !strings.Contains(errb, "protected") {
		t.Fatalf("protected node_modules: %d %s", code, errb)
	}
}

func TestDoneSkipsDependencyFolders(t *testing.T) {
	v := sessionFixture(t)
	if code, out, errb := bb(t, "start", "--project", v.project); code != 0 {
		t.Fatalf("start %d %s %s", code, out, errb)
	}
	nm := filepath.Join(v.project, "node_modules")
	os.WriteFile(filepath.Join(nm, "big.bin"), make([]byte, 500000), 0o644)
	ageAll(t, nm, 60)
	ageProject(t, v.project)
	code, out, errb := bb(t, "done", "--project", v.project, "--json")
	if code != 0 {
		t.Fatalf("done %d %s %s", code, out, errb)
	}
	var d struct {
		Safe []struct {
			Path string `json:"path"`
		} `json:"safe_to_clear"`
	}
	json.Unmarshal([]byte(out), &d)
	for _, s := range d.Safe {
		if strings.HasSuffix(s.Path, "/node_modules") {
			t.Errorf("done suggested node_modules: %s", out)
		}
	}
}

func TestReinstallDetection(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(p, 0o755)
		return p
	}
	file := func(rel string) { os.WriteFile(filepath.Join(root, rel), []byte("x"), 0o644) }
	cases := []struct {
		dir, lock, dep, want string
	}{
		{"npm", "npm/package-lock.json", "npm/node_modules", "npm i"},
		{"pnpm", "pnpm/pnpm-lock.yaml", "pnpm/node_modules", "pnpm i"},
		{"yarn", "yarn/yarn.lock", "yarn/node_modules", "yarn"},
		{"bun", "bun/bun.lock", "bun/node_modules", "bun i"},
		{"uv", "uv/uv.lock", "uv/.venv", "uv sync"},
		{"pip", "pip/requirements.txt", "pip/venv", "pip install -r requirements.txt"},
		{"pods", "", "pods/Pods", "pod install"},
		{"rust", "rust/Cargo.toml", "rust/target", "cargo build"},
		{"go", "go/go.mod", "go/vendor", "go mod vendor"},
		{"php", "php/composer.json", "php/vendor", "composer install"},
	}
	for _, c := range cases {
		mk(c.dep)
		if c.lock != "" {
			file(c.lock)
		}
		p := filepath.Join(root, c.dep)
		if !deps.Is(p) {
			t.Errorf("%s not detected as dependency folder", c.dep)
		}
		if got := deps.Reinstall(p); got != c.want {
			t.Errorf("%s reinstall = %q, want %q", c.dep, got, c.want)
		}
	}
	cache := mk("npm/node_modules/.cache")
	if deps.Is(cache) {
		t.Error("node_modules/.cache must not be a dependency folder")
	}
	plainVendor := mk("plain/vendor")
	if deps.Is(plainVendor) {
		t.Error("vendor without go.mod or composer.json is not a dependency folder")
	}
}

func TestAccessCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	opened := 0
	old := openSettings
	openSettings = func() error { opened++; return nil }
	t.Cleanup(func() { openSettings = old })
	os.MkdirAll(filepath.Join(home, "Library", "Mail"), 0o755)
	os.MkdirAll(filepath.Join(home, "Library", "Messages"), 0o755)
	code, out, _ := bb(t, "access", "--check", "--json")
	var a struct {
		Granted  bool   `json:"granted"`
		Status   string `json:"full_disk_access"`
		Terminal string `json:"terminal_app"`
		Opened   bool   `json:"opened"`
	}
	json.Unmarshal([]byte(out), &a)
	if code != 0 || !a.Granted || a.Status != "granted" || a.Terminal != "Terminal" || a.Opened {
		t.Fatalf("granted: %d %s", code, out)
	}
	if os.Getuid() != 0 {
		os.Chmod(filepath.Join(home, "Library", "Mail"), 0)
		t.Cleanup(func() { os.Chmod(filepath.Join(home, "Library", "Mail"), 0o755) })
		code, out, _ = bb(t, "access", "--check", "--json")
		json.Unmarshal([]byte(out), &a)
		if code != 0 || a.Granted || a.Status != "not granted" {
			t.Fatalf("locked: %d %s", code, out)
		}
	}
	if opened != 0 {
		t.Fatal("--check opened System Settings")
	}
}

func TestSingleNumberHTML(t *testing.T) {
	for _, f := range []string{"../../internal/diskmap/template.html", "mcpview.html"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, "purgeable')") || strings.Contains(s, "fmt(v.purgeable)") || strings.Contains(s, "+' free'+(v.purgeable") {
			t.Errorf("%s still shows a separate purgeable figure", f)
		}
		if !strings.Contains(s, "v.free+v.purgeable") && !strings.Contains(s, "v.free+(v.purgeable||0)") {
			t.Errorf("%s does not show the combined available number", f)
		}
	}
}

func TestMCPViewUsesScanProtectionTotals(t *testing.T) {
	for _, want := range []string{
		`{l:"Safe to clear",count:T.safe_to_clear_items,n:T.safe_to_clear_bytes`,
		`{l:"Held back",count:T.held_back_items,n:T.held_back_bytes`,
		`t.held_back?"Held back"`,
	} {
		if !strings.Contains(mcpView, want) {
			t.Errorf("MCP view missing %s", want)
		}
	}
}
