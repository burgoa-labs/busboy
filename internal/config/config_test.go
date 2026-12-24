package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

func TestConfigDefaultParsesAndCoversCategories(t *testing.T) {
	c := Default()
	want := []string{"caches.user", "caches.npm", "logs.old", "temp.old", "downloads.old", "dev.node_modules", "dev.build_artifacts"}
	have := map[string]Category{}
	for _, cat := range c.Categories {
		have[cat.ID] = cat
	}
	for _, id := range want {
		if _, ok := have[id]; !ok {
			t.Errorf("default config missing %s", id)
		}
	}
	if d := have["downloads.old"]; d.Verdict != core.ReportOnly || d.SafetyClass != core.S0 {
		t.Errorf("old downloads must be S0 report_only, got %s %s", d.SafetyClass, d.Verdict)
	}
	for _, cat := range c.Categories {
		if cat.Verdict == core.Removable && cat.SafetyClass != core.S1 {
			t.Errorf("%s removable but not S1", cat.ID)
		}
		// Spanish is optional: a missing es label falls back to English.
		if cat.Labels["en"] == "" {
			t.Errorf("%s needs an en label", cat.ID)
		}
		if cat.Labels["es"] == "" && cat.Label("es") != cat.Labels["en"] {
			t.Errorf("%s: missing es label must fall back to English", cat.ID)
		}
	}
	if len(c.WorktreeRoots) == 0 {
		t.Error("no worktree roots")
	}
}

func TestConfigExampleMatchesEmbedded(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "examples", "default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, DefaultYAML) {
		t.Fatal("examples/default.yaml drifted from internal/config/default.yaml")
	}
}

func keys(err error) map[string]bool {
	out := map[string]bool{}
	var es Errors
	if errors.As(err, &es) {
		for _, e := range es {
			out[e.Key] = true
		}
	}
	return out
}

func TestConfigValidationErrors(t *testing.T) {
	cases := map[string]string{
		"config.err.version":            "version: 2\ncategories: []\n",
		"config.err.parse":              "version: 1\nbogus_field: 1\n",
		"config.err.removable_needs_s1": "version: 1\ncategories:\n- {id: x, safety_class: S0, verdict: removable, match: {paths: [/tmp/x]}}\n",
		"config.err.bad_verdict":        "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: nuke, match: {paths: [/tmp/x]}}\n",
		"config.err.bad_class":          "version: 1\ncategories:\n- {id: x, safety_class: S9, verdict: review, match: {paths: [/tmp/x]}}\n",
		"config.err.no_match":           "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {}}\n",
		"config.err.names_need_roots":   "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {names: [dist]}}\n",
		"config.err.dup_id":             "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {paths: [/a]}}\n- {id: x, safety_class: S1, verdict: review, match: {paths: [/b]}}\n",
		"config.err.bad_size":           "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {paths: [/a], min_size: lots}}\n",
		"config.err.bad_glob":           "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {paths: [\"/a/[\"]}}\n",
		"config.err.bad_type":           "version: 1\ncategories:\n- {id: x, safety_class: S1, verdict: review, match: {paths: [/a], type: socket}}\n",
	}
	for key, y := range cases {
		_, err := Parse([]byte(y), "test")
		if !keys(err)[key] {
			t.Errorf("%s: got %v", key, err)
		}
	}
}

func TestConfigJSONAcceptedAndSizes(t *testing.T) {
	c, err := Parse([]byte(`{"version":1,"categories":[{"id":"my.renders","labels":{"en":"Renders"},"safety_class":"S1","verdict":"review","match":{"paths":["~/Movies/Renders/*"],"min_size":"1.5GB"}}]}`), "x.json")
	if err != nil {
		t.Fatal(err)
	}
	if c.Categories[0].Match.MinSizeBytes != 1_500_000_000 || c.Categories[0].Match.Type != "any" {
		t.Fatalf("got %+v", c.Categories[0].Match)
	}
}

func TestConfigLoadOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c, err := Load("")
	if err != nil || c.Source != "embedded:default.yaml" {
		t.Fatalf("want embedded default, got %v %v", c, err)
	}
	os.MkdirAll(filepath.Join(home, ".busboy"), 0o755)
	user := "version: 1\ncategories:\n- {id: mine, safety_class: S1, verdict: review, match: {paths: [/x]}}\n"
	os.WriteFile(filepath.Join(home, ".busboy", "config.yaml"), []byte(user), 0o644)
	c, err = Load("")
	if err != nil || c.Categories[0].ID != "mine" {
		t.Fatalf("want user config, got %v", err)
	}
	flagFile := filepath.Join(home, "flag.yaml")
	os.WriteFile(flagFile, []byte("version: 1\ncategories: []\n"), 0o644)
	c, err = Load(flagFile)
	if err != nil || c.Source != flagFile {
		t.Fatalf("want flag config, got %v", err)
	}
	os.WriteFile(filepath.Join(home, ".busboy", "config.yaml"), []byte("version: 1\nnope: true\n"), 0o644)
	if _, err := Load(""); err == nil {
		t.Fatal("invalid user config must error, not fall back")
	}
}
