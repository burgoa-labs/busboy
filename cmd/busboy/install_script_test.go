package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// installServer serves one fake release for every platform, laid out like
// busboy.sh. With corrupt set, no archive matches its checksum.
func installServer(t *testing.T, corrupt bool) string {
	t.Helper()
	program := "#!/bin/sh\necho busboy 9.8.7\n"
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "busboy", Mode: 0o755, Size: int64(len(program))}); err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(tw, program)
	tw.Close()
	gz.Close()

	served := map[string][]byte{"/dl/latest": []byte("9.8.7\n")}
	var sums strings.Builder
	for _, target := range []string{"darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"} {
		name := "busboy_9.8.7_" + target + ".tar.gz"
		served["/dl/v9.8.7/"+name] = archive.Bytes()
		sum := sha256.Sum256(archive.Bytes())
		if corrupt {
			sum[0]++
		}
		fmt.Fprintf(&sums, "%x  %s\n", sum, name)
	}
	served["/dl/v9.8.7/checksums.txt"] = []byte(sums.String())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := served[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// runInstall pipes site/install to sh, as the documented one-liner does.
func runInstall(t *testing.T, home, base string, env ...string) (string, error) {
	t.Helper()
	script, err := os.Open(filepath.Join("..", "..", "site", "install"))
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close()
	cmd := exec.Command("sh")
	cmd.Stdin = script
	cmd.Env = append([]string{"HOME=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + t.TempDir(), "BUSBOY_BASE_URL=" + base}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstallScriptInstalls(t *testing.T) {
	home := t.TempDir()
	base := installServer(t, false)
	for _, run := range []string{"first install", "install over it"} {
		out, err := runInstall(t, home, base)
		if err != nil {
			t.Fatalf("%s: %v\n%s", run, err, out)
		}
		if !strings.Contains(out, "Installed busboy 9.8.7") || !strings.Contains(out, "export PATH=") || !strings.Contains(out, "bb scan") {
			t.Errorf("%s: missing next steps:\n%s", run, out)
		}
	}
	bin := filepath.Join(home, ".local", "bin")
	if out, err := exec.Command(filepath.Join(bin, "bb")).Output(); err != nil || string(out) != "busboy 9.8.7\n" {
		t.Errorf("bb: %q, %v", out, err)
	}
	if left, _ := filepath.Glob(filepath.Join(bin, ".busboy-install-*")); len(left) > 0 {
		t.Errorf("left temporary files: %v", left)
	}
}

func TestInstallScriptRefusesBadChecksum(t *testing.T) {
	home := t.TempDir()
	out, err := runInstall(t, home, installServer(t, true))
	if err == nil || !strings.Contains(out, "doesn't match its checksum") {
		t.Fatalf("want a checksum refusal, got %v\n%s", err, out)
	}
	if _, err := os.Lstat(filepath.Join(home, ".local", "bin", "busboy")); !os.IsNotExist(err) {
		t.Errorf("busboy was installed anyway: %v", err)
	}
}

func TestInstallScriptLeavesAnotherBB(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "bb")
	if err := os.WriteFile(other, []byte("babashka"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := runInstall(t, t.TempDir(), installServer(t, false), "BUSBOY_INSTALL_DIR="+dir)
	if err != nil || !strings.Contains(out, "belongs to another program") {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, _ := os.ReadFile(other); string(b) != "babashka" {
		t.Errorf("bb was replaced: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "busboy")); err != nil {
		t.Error(err)
	}
}

func TestInstallScriptUnknownVersion(t *testing.T) {
	out, err := runInstall(t, t.TempDir(), installServer(t, false), "BUSBOY_VERSION=0.0.1")
	if err == nil || !strings.Contains(out, "can't download") {
		t.Fatalf("%v\n%s", err, out)
	}
}
