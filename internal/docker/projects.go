package docker

import (
	"encoding/json"
	"sort"
	"strings"
)

// Project is Docker disk use for one compose project (com.docker.compose.project label).
type Project struct {
	Name            string `json:"name"`
	Images          int    `json:"images"`
	Containers      int    `json:"containers"`
	Volumes         int    `json:"volumes"`
	ImagesBytes     int64  `json:"images_bytes"`
	ContainersBytes int64  `json:"containers_bytes"`
	VolumesBytes    int64  `json:"volumes_bytes"`
	TotalBytes      int64  `json:"total_bytes"`
	// UnusedBytes adds up the full sizes of unused images, stopped containers
	// and volumes no container uses. It is not reclaimable space: images
	// share layers, so pruning frees what Docker estimates (Report.ReclaimableBytes).
	UnusedBytes int64 `json:"unused_bytes"`
}

// NoProject groups Docker objects without a compose project label.
const NoProject = "(no compose project)"

// labelValue reads key from docker's Labels string ("a=b,c=d").
func labelValue(labels, key string) string {
	for _, kv := range strings.Split(labels, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}

const composeProject = "com.docker.compose.project"

// shortID trims "sha256:" and length so df -v ids and inspect ids match.
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

// ParseProjects groups images, containers and volumes by compose project.
// containerRows and imageRows are '{{json .}}' lines from docker ps -a and
// docker image ls; imageLabels maps a short image id to its compose project
// (from docker image inspect); sizes come from the df -v detail in r.
func ParseProjects(containerRows, imageRows string, imageLabels map[string]string, r Report) []Project {
	byName := map[string]*Project{}
	get := func(name string) *Project {
		if name == "" {
			name = NoProject
		}
		p := byName[name]
		if p == nil {
			p = &Project{Name: name}
			byName[name] = p
		}
		return p
	}
	lines := func(s string) []map[string]any {
		var out []map[string]any
		for _, line := range strings.Split(s, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) == nil {
				out = append(out, m)
			}
		}
		return out
	}
	containerProject := map[string]string{}
	for _, c := range lines(containerRows) {
		proj := labelValue(str(c["Labels"]), composeProject)
		name := str(c["Names"])
		containerProject[name] = proj
		p := get(proj)
		p.Containers++
		var size int64
		for _, dc := range r.Containers {
			if dc.Name == name {
				size = dc.Size
			}
		}
		p.ContainersBytes += size
		if st := strings.ToLower(str(c["State"])); st != "running" {
			p.UnusedBytes += size
		}
	}
	imageSize := map[string]Image{}
	for _, im := range r.Images {
		imageSize[shortID(im.ID)] = im
	}
	for _, im := range lines(imageRows) {
		id := shortID(str(im["ID"]))
		p := get(imageLabels[id])
		p.Images++
		d := imageSize[id]
		p.ImagesBytes += d.Size
		if d.Containers == 0 {
			p.UnusedBytes += d.Size
		}
	}
	for _, v := range r.Volumes {
		p := get(labelValue(v.Labels, composeProject))
		p.Volumes++
		p.VolumesBytes += v.Size
		if v.Links == 0 {
			p.UnusedBytes += v.Size
		}
	}
	var out []Project
	for _, p := range byName {
		p.TotalBytes = p.ImagesBytes + p.ContainersBytes + p.VolumesBytes
		out = append(out, *p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Name == NoProject) != (out[j].Name == NoProject) {
			return out[j].Name == NoProject
		}
		return out[i].TotalBytes > out[j].TotalBytes
	})
	if out == nil {
		out = []Project{}
	}
	return out
}

// ParseImageLabelsJSON reads "docker image inspect --format '{{.Id}}|{{json .Config.Labels}}'":
// one "<id>|<labels json or null>" per line.
func ParseImageLabelsJSON(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		id, rest, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok {
			continue
		}
		var labels map[string]string
		_ = json.Unmarshal([]byte(rest), &labels)
		m[shortID(id)] = labels[composeProject]
	}
	return m
}
