package redact

import (
	"strings"
	"testing"
)

func TestHashIsSaltedStableAndShort(t *testing.T) {
	a, b := NewHasher("salt-a"), NewHasher("salt-b")
	if a.Hash("repo", "acme") != a.Hash("repo", "acme") {
		t.Fatal("not stable")
	}
	if a.Hash("repo", "acme") == b.Hash("repo", "acme") {
		t.Fatal("not salted")
	}
	if a.Hash("repo", "acme") == a.Hash("item", "acme") {
		t.Fatal("kind not part of the hash")
	}
	if h := a.Hash("repo", "acme"); !strings.HasPrefix(h, "h-") || len(h) != 10 || strings.Contains(h, "acme") {
		t.Fatalf("hash %q", h)
	}
	if a.Hash("repo", "") != "" {
		t.Fatal("empty in, empty out")
	}
}

func TestTilde(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/zz":                "~",
		"/Users/zz/code/x":         "~/code/x",
		"/Users/zzz/code":          "/Users/zzz/code",
		"/Volumes/External/x":      "/Volumes/External/x",
		"/private/var/home/zz/a":   "/private/var/home/zz/a",
		"":                         "",
		"/Users/zz/":               "~/",
		"/Users/zz/Launch On Hold": "~/Launch On Hold",
	} {
		if got := Tilde("/Users/zz", in); got != want {
			t.Errorf("Tilde(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Tilde("/var/home/zz", "/private/var/home/zz/a"); got != "~/a" {
		t.Errorf("/private spelling: %q", got)
	}
}
