package docker

import "testing"

func TestDockerProjectsByComposeLabel(t *testing.T) {
	r := Report{
		Images:     []Image{{ID: "aaaaaaaaaaaa", Size: 1000, Containers: 1}, {ID: "bbbbbbbbbbbb", Size: 500, Containers: 0}},
		Containers: []Container{{Name: "shop-api-db-1", Size: 40}},
		Volumes:    []Volume{{Name: "shop-api_db", Links: 0, Size: 300, Labels: "com.docker.compose.project=shop-api"}, {Name: "anon", Links: 1, Size: 10}},
	}
	containers := `{"Names":"shop-api-db-1","State":"running","Labels":"com.docker.compose.project=shop-api,com.docker.compose.service=db"}
{"Names":"lonely","State":"exited","Labels":""}
`
	images := `{"ID":"aaaaaaaaaaaa","Repository":"shop-db"}
{"ID":"bbbbbbbbbbbb","Repository":"postgres"}
`
	labels := ParseImageLabelsJSON(`sha256:aaaaaaaaaaaa|{"com.docker.compose.project":"shop-api"}
sha256:bbbbbbbbbbbb|null
`)
	ps := ParseProjects(containers, images, labels, r)
	if len(ps) != 2 {
		t.Fatalf("projects = %+v", ps)
	}
	if ps[0].Name != "shop-api" || ps[0].VolumesBytes != 300 || ps[0].UnusedBytes < 300 || ps[0].Containers != 1 {
		t.Fatalf("shop-api = %+v", ps[0])
	}
	if ps[len(ps)-1].Name != NoProject {
		t.Fatalf("no-project group should be last: %+v", ps)
	}
}

func TestDockerHostDiskAndDockerData(t *testing.T) {
	h := FindHostDisk()
	if h == nil {
		t.Fatal("nil host disk")
	}
	home, _ := HomeDir()
	for _, p := range []string{home + "/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", home + "/.docker/config.json", "/Volumes/Whatever/docker/Docker.raw", home + "/Library/Caches/Docker Desktop"} {
		if !IsDockerData(p) {
			t.Errorf("%s should be Docker data", p)
		}
	}
	for _, p := range []string{home + "/Library/Caches/com.example.browser", home + "/code/app/node_modules", home} {
		if IsDockerData(p) {
			t.Errorf("%s should not be Docker data", p)
		}
	}
}
