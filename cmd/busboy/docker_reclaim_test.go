package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/docker"
)

// bb docker shows one reclaimable figure: Reclaimable always means Docker's
// own estimate (what "docker image prune -a" would free), and the compose
// table's sum of unused object sizes is called Unused, so the two never
// disagree on the same data.
func TestDockerOneReclaimableFigure(t *testing.T) {
	r := fakeDocker(docker.StateOK)
	r.Types = []docker.Type{
		{Type: "Images", Total: 4, Active: 1, Size: 5_800_000_000, Reclaimable: 12_500},
		{Type: "Build Cache", Total: 3, Size: 96_300_000, Reclaimable: 96_287_500},
	}
	r.TotalBytes, r.ReclaimableBytes = 5_896_300_000, 96_300_000
	r.Images = []docker.Image{
		{Repository: "app", Tag: "dev", ID: "a", Size: 2_000_000_000},
		{Repository: "app", Tag: "old1", ID: "b", Size: 1_900_000_000},
		{Repository: "app", Tag: "old2", ID: "c", Size: 1_800_000_000},
		{Repository: "app", Tag: "live", ID: "d", Size: 100_000_000, Containers: 1},
	}
	r.Projects = []docker.Project{{Name: "shop", Images: 4, ImagesBytes: 5_800_000_000, TotalBytes: 5_800_000_000, UnusedBytes: 5_700_000_000}}
	r.Suggestions = docker.Suggest(r)

	var b bytes.Buffer
	printDocker(&b, r, false)
	out := b.String()
	for _, want := range []string{
		"Reclaimable  96.3 MB (Docker's estimate for unused data)",
		"Reclaimable everywhere here is Docker's own estimate",
		"Unused images total 5.7 GB including shared layers. Docker estimates removing them frees 12.5 KB.",
		"Unused\n",
		"up to 12.5 KB · every image no container uses",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	// The compose table no longer calls its unused total "reclaimable".
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Project") && strings.Contains(line, "Reclaimable") {
			t.Fatalf("compose header still says Reclaimable: %q", line)
		}
	}
	js, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Projects []map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Projects) != 1 || string(doc.Projects[0]["unused_bytes"]) != "5700000000" || doc.Projects[0]["reclaimable_bytes"] != nil {
		t.Fatalf("project JSON: %s", js)
	}
}
