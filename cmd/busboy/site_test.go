package main

import (
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Site/docs lists every command with its current one-line summary.
// The command reference is generated from busboy help; run make site after changing help text.
func TestSiteDocsMatchHelp(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "site", "docs", "index.html"))
	if err != nil {
		t.Fatalf("read site/docs: %v", err)
	}
	page := string(b)
	for _, c := range commands {
		if !strings.Contains(page, `id="cmd-`+c+`"`) {
			t.Errorf("site/docs is missing bb %s; run make site", c)
			continue
		}
		if d := cmdHelp[c]; d != nil && !strings.Contains(page, html.EscapeString(d.short)) {
			t.Errorf("site/docs has an old summary for bb %s; run make site", c)
		}
	}
}

// The site never shows a username, and /install is a real installer.
func TestSiteNoUsernameAndRealInstall(t *testing.T) {
	root := filepath.Join("..", "..", "site")
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || (!strings.HasSuffix(p, ".html") && !strings.HasSuffix(p, ".js")) {
			return err
		}
		b, _ := os.ReadFile(p)
		s := strings.NewReplacer("/Users/you", "", "/Users/&lt;name&gt;", "", "/Users/<name>", "").Replace(string(b))
		if strings.Contains(s, "/Users/") {
			t.Errorf("%s shows a /Users/ path", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "install"))
	// It downloads from busboy.sh, checks the download and never asks for
	// admin rights. install_script_test.go runs it.
	s := string(b)
	if err != nil || !strings.Contains(s, "https://busboy.sh") || !strings.Contains(s, "checksums.txt") ||
		strings.Contains(s, "sudo") || strings.Contains(s, "github.com") || !strings.HasSuffix(s, "\nmain \"$@\"\n") {
		t.Fatalf("site/install isn't the installer: %v\n%s", err, s)
	}
}

// scripts/site.mjs refuses to write a page that shows a personal detail. The repo keeps no list of
// real names: tokens come from BUSBOY_SITE_EXTRA_LEAKS or a gitignored .leaks.local, so this plants
// made-up ones: whole-word tokens are caught between hyphens and spaces but not inside a longer word,
// *token* entries are caught anywhere, and the placeholders and licensor name pass.
func TestSiteLeakCheckCatchesPlantedStrings(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs node")
	}
	script := filepath.Join("..", "..", "scripts", "site.mjs")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sha256") {
		t.Fatal("site.mjs has a built-in hashed list again; personal tokens belong in BUSBOY_SITE_EXTRA_LEAKS or .leaks.local")
	}
	const extra = "qzxplant, *vbnwplanted*"
	dir := t.TempDir()
	check := func(text string) (bool, string) {
		t.Helper()
		f := filepath.Join(dir, "page.html")
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, script, "--check-leaks", f)
		cmd.Env = append(os.Environ(), "BUSBOY_SITE_EXTRA_LEAKS="+extra)
		out, err := cmd.CombinedOutput()
		if _, exit := err.(*exec.ExitError); err != nil && !exit {
			t.Fatal(err)
		}
		return err != nil, string(out)
	}
	for _, text := range []string{
		"<p>made by QzxPlant.</p>",
		"<code>brew install qzxplant-labs/tap</code>",
		"<code>~/code/vbnwplanted-app</code>",
		"<code>xxVBNWPLANTEDyy</code>",
		"<code>/Users/somebody/code</code>",
	} {
		if caught, out := check(text); !caught {
			t.Errorf("not caught: %q\n%s", text, out)
		}
	}
	for _, text := range []string{
		"<p>qzxplanted and aqzxplant are other words</p>",
		"<p>&copy; Burgoa Labs LLC · github.com/burgoa-labs/busboy</p>",
		"<code>/Users/you/go/bin/busboy</code> <code>/Users/&lt;name&gt;</code>",
	} {
		if caught, out := check(text); caught {
			t.Errorf("wrongly caught: %q\n%s", text, out)
		}
	}
	// .leaks.local at the repo root works the same way (a copy of the script in a scratch repo).
	scratch := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scratch, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyScript := filepath.Join(scratch, "scripts", "site.mjs")
	if err := os.WriteFile(copyScript, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scratch, ".leaks.local"), []byte("# made-up\nmkqfile # trailing note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(scratch, "page.html")
	_ = os.WriteFile(page, []byte("<p>host mkqfile.local</p>"), 0o644)
	if out, err := exec.Command(node, copyScript, "--check-leaks", page).CombinedOutput(); err == nil {
		t.Errorf("token from .leaks.local not caught\n%s", out)
	}
	// The committed site passes with whatever tokens the builder has configured.
	var files []string
	_ = filepath.Walk(filepath.Join("..", "..", "site"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && (strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".js")) {
			files = append(files, p)
		}
		return nil
	})
	if out, err := exec.Command(node, append([]string{script, "--check-leaks"}, files...)...).CombinedOutput(); err != nil || len(files) < 4 {
		t.Fatalf("committed site fails the leak check (%d files): %v\n%s", len(files), err, out)
	}
}
