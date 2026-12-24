// Package docker reports Docker disk use through the docker CLI only. It is
// read-only: it never walks or stats Docker's files (Docker's data may live
// on an external volume busboy must not touch) and never runs prune or rm.
// It prints the prune commands for a person to run.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
)

// Schema of the --json report.
const Schema = "busboy.docker.v1"

// States.
const (
	StateOK           = "ok"
	StateNotInstalled = "not_installed"
	StateNotRunning   = "not_running"
	StateNoResponse   = "not_responding"
	StateError        = "error"
)

// Type is one row of docker system df.
type Type struct {
	Type        string `json:"type"` // Images, Containers, Local Volumes, Build Cache
	Total       int    `json:"total"`
	Active      int    `json:"active"`
	Size        int64  `json:"size_bytes"`
	Reclaimable int64  `json:"reclaimable_bytes"`
}

// Image is one image from docker system df -v.
type Image struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	ID         string `json:"id"`
	Size       int64  `json:"size_bytes"`
	Containers int    `json:"containers"`
	Created    string `json:"created,omitempty"`
}

// Container is one container.
type Container struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state,omitempty"`
	Status string `json:"status,omitempty"`
	Size   int64  `json:"size_bytes"`
}

// Volume is one volume.
type Volume struct {
	Name   string `json:"name"`
	Links  int    `json:"links"`
	Size   int64  `json:"size_bytes"`
	Labels string `json:"labels,omitempty"`
}

// Suggestion is a prune command for the user to run. busboy never runs it.
type Suggestion struct {
	Command string `json:"command"`
	Frees   int64  `json:"frees_bytes"`
	What    string `json:"what"`
	Caution string `json:"caution,omitempty"`
}

// Report is what bb docker prints.
type Report struct {
	Schema           string       `json:"schema"`
	State            string       `json:"state"`
	Note             string       `json:"note,omitempty"`
	ServerVersion    string       `json:"server_version,omitempty"`
	DataRoot         string       `json:"data_root,omitempty"`
	OS               string       `json:"os,omitempty"`
	Types            []Type       `json:"types"`
	TotalBytes       int64        `json:"total_bytes"`
	ReclaimableBytes int64        `json:"reclaimable_bytes"` // see ReclaimableMeans
	ReclaimableMeans string       `json:"reclaimable_means"`
	Images           []Image      `json:"images"`
	Containers       []Container  `json:"containers"`
	Volumes          []Volume     `json:"volumes"`
	BuildCacheBytes  int64        `json:"build_cache_bytes"`
	BuildCacheItems  int          `json:"build_cache_items"`
	Suggestions      []Suggestion `json:"suggestions"`
	Projects         []Project    `json:"projects"`
	HostDisk         *HostDisk    `json:"host_disk,omitempty"`
	ReadOnly         string       `json:"read_only"`
	// OK is false, Incomplete true and Error says why after an error or a
	// timeout talking to Docker, a failed docker system df, or missing
	// Compose details. Docker not installed or not running
	// is a complete report.
	OK         bool     `json:"ok"`
	Incomplete bool     `json:"incomplete"`
	Error      string   `json:"error,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

// ReclaimableMeans defines the one "reclaimable" figure busboy shows for
// Docker: the total, each type's row and each prune command's "up to" all use
// Docker's own estimate from docker system df.
const ReclaimableMeans = "Docker's own estimate (docker system df) of what pruning unused images, stopped containers, unused volumes and build cache would free; image layers shared with images in use are not counted"

// ReadOnlyNote is shown with every report.
const ReadOnlyNote = "busboy only reads Docker through the docker CLI. It never runs prune or rm; any prune commands it shows are for you to run."

// Options for Probe.
type Options struct {
	Runner  core.Runner
	Timeout time.Duration // per docker call; default 15s
	Detail  bool          // also run docker system df -v (images, containers, volumes)
}

// LookPath finds the docker CLI; tests swap it.
var LookPath = func() (string, error) {
	if p, err := exec.LookPath("docker"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/local/bin/docker", "/opt/homebrew/bin/docker", "/Applications/Docker.app/Contents/Resources/bin/docker"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("docker not found")
}

// Forbidden reports whether argv would change Docker state. Listing flags
// such as -a (docker ps -a) are read-only and allowed. Probe never
// builds such a command; the audit test checks every recorded call with it.
func Forbidden(argv []string) bool {
	for _, a := range argv {
		switch a {
		case "prune", "rm", "rmi", "kill", "stop", "restart", "pause", "unpause", "start", "create", "run", "pull", "push", "exec", "--force", "-f", "--volumes":
			return true
		}
	}
	return false
}

func empty(state, note string) Report {
	return Report{Schema: Schema, State: state, Note: note, Types: []Type{}, Images: []Image{}, Containers: []Container{},
		Volumes: []Volume{}, Suggestions: []Suggestion{}, Projects: []Project{}, ReadOnly: ReadOnlyNote,
		ReclaimableMeans: ReclaimableMeans}
}

// Probe asks the docker CLI. It always returns a report; docker missing or
// a stopped daemon are states of a complete report, while no answer within
// the timeout, a failed call or missing Compose details mark it incomplete.
func Probe(ctx context.Context, o Options) Report {
	r := probe(ctx, o)
	if r.State == StateError || r.State == StateNoResponse {
		r.Incomplete = true
	}
	r.OK = !r.Incomplete
	if r.Incomplete {
		switch {
		case r.State != StateOK && r.Note != "":
			r.Error = r.Note
		case len(r.Warnings) > 0:
			r.Error = "the Docker report is incomplete: " + strings.Join(r.Warnings, "; ")
		default:
			r.Error = "the Docker report is incomplete"
		}
	}
	return r
}

func probe(ctx context.Context, o Options) Report {
	if o.Timeout == 0 {
		o.Timeout = 15 * time.Second
	}
	bin, err := LookPath()
	if err != nil {
		return empty(StateNotInstalled, "Docker isn't installed (no docker command found), so there's nothing to report.")
	}
	run := func(args ...string) (string, string, error) {
		cctx, cancel := context.WithTimeout(ctx, o.Timeout)
		defer cancel()
		res, err := o.Runner.Run(cctx, "", append([]string{bin}, args...)...)
		if err != nil && cctx.Err() == context.DeadlineExceeded {
			return res.Stdout, res.Stderr, context.DeadlineExceeded
		}
		return res.Stdout, res.Stderr, err
	}
	out, errText, err := run("info", "--format", "{{json .ServerVersion}}|{{json .DockerRootDir}}|{{json .OperatingSystem}}")
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		nr := empty(StateNoResponse, "Docker isn't responding: no answer within "+o.Timeout.String()+". Docker Desktop may be stuck (it can look open while its engine is frozen). Quit and reopen Docker Desktop, then run bb docker again.")
		nr.HostDisk = FindHostDisk()
		return nr
	case err != nil:
		msg := strings.ToLower(errText + " " + err.Error())
		if strings.Contains(msg, "cannot connect") || strings.Contains(msg, "is the docker daemon running") || strings.Contains(msg, "no such file") || strings.Contains(msg, "connection refused") {
			nr := empty(StateNotRunning, "Docker is installed but its daemon isn't running, so there's nothing to report. Start Docker Desktop to see its disk use.")
			nr.HostDisk = FindHostDisk()
			return nr
		}
		r := empty(StateError, "docker info failed: "+firstLine(errText, err))
		return r
	}
	r := empty(StateOK, "")
	r.HostDisk = FindHostDisk()
	parts := strings.SplitN(strings.TrimSpace(out), "|", 3)
	if len(parts) == 3 {
		_ = json.Unmarshal([]byte(parts[0]), &r.ServerVersion)
		_ = json.Unmarshal([]byte(parts[1]), &r.DataRoot)
		_ = json.Unmarshal([]byte(parts[2]), &r.OS)
	}
	out, errText, err = run("system", "df", "--format", "{{json .}}")
	if err != nil {
		r.State = StateError
		if errors.Is(err, context.DeadlineExceeded) {
			r.State = StateNoResponse
		}
		r.Note = "docker system df failed: " + firstLine(errText, err)
		return r
	}
	r.Types = ParseDF(out)
	for _, t := range r.Types {
		r.TotalBytes += t.Size
		r.ReclaimableBytes += t.Reclaimable
	}
	if o.Detail {
		if out, _, err := run("system", "df", "-v", "--format", "{{json .}}"); err == nil {
			ParseDFVerbose(out, &r)
		} else {
			r.Note = "Per-image detail wasn't available (docker system df -v failed); totals are still right."
			r.Warnings = append(r.Warnings, "docker system df -v failed: "+firstLine("", err))
			r.Incomplete = true
		}
	}
	if o.Detail {
		var warn []string
		r.Projects, warn = probeProjects(run, r)
		if len(warn) > 0 {
			// Compose detail failures are warnings and mark the report
			// incomplete.
			r.Warnings = append(r.Warnings, warn...)
			r.Incomplete = true
		}
	}
	r.Suggestions = Suggest(r)
	return r
}

// probeProjects gathers compose-project labels with read-only list and
// inspect calls. Build cache carries no project label, so it stays in the
// totals only.
func probeProjects(run func(...string) (string, string, error), r Report) ([]Project, []string) {
	var warn []string
	containers, errText1, err1 := run("ps", "-a", "--format", "{{json .}}")
	if err1 != nil {
		warn = append(warn, "Compose details: docker ps -a failed: "+firstLine(errText1, err1))
	}
	images, errText2, err2 := run("image", "ls", "--format", "{{json .}}")
	if err2 != nil {
		warn = append(warn, "Compose details: docker image ls failed: "+firstLine(errText2, err2))
	}
	labels := map[string]string{}
	if err2 == nil {
		var ids []string
		for _, line := range strings.Split(images, "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(line)), &m) == nil {
				if id := str(m["ID"]); id != "" {
					ids = append(ids, id)
				}
			}
		}
		if len(ids) > 0 {
			args := append([]string{"image", "inspect", "--format", "{{.Id}}|{{json .Config.Labels}}"}, ids...)
			if out, errText, err := run(args...); err == nil {
				labels = ParseImageLabelsJSON(out)
			} else {
				warn = append(warn, "Compose details: docker image inspect failed: "+firstLine(errText, err))
			}
		}
	}
	if err1 != nil && err2 != nil {
		return []Project{}, warn
	}
	return ParseProjects(containers, images, labels, r), warn
}

func firstLine(s string, err error) string {
	s = strings.TrimSpace(s)
	if s == "" && err != nil {
		s = err.Error()
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

var sizeRe = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)\s*([kKmMgGtTpP]?i?[bB]?)`)

// ParseSize reads docker's human sizes: "1.2GB", "0B", "512kB", "3.4GB (40%)", "0B (virtual 1.2GB)".
// Docker uses 1000-based units.
func ParseSize(s string) int64 {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	u := strings.ToLower(m[2])
	mult := 1.0
	switch {
	case strings.HasPrefix(u, "k"):
		mult = 1e3
	case strings.HasPrefix(u, "m"):
		mult = 1e6
	case strings.HasPrefix(u, "g"):
		mult = 1e9
	case strings.HasPrefix(u, "t"):
		mult = 1e12
	case strings.HasPrefix(u, "p"):
		mult = 1e15
	}
	if strings.Contains(u, "i") { // KiB, MiB…
		switch {
		case strings.HasPrefix(u, "k"):
			mult = 1024
		case strings.HasPrefix(u, "m"):
			mult = 1024 * 1024
		case strings.HasPrefix(u, "g"):
			mult = 1024 * 1024 * 1024
		case strings.HasPrefix(u, "t"):
			mult = 1024 * 1024 * 1024 * 1024
		}
	}
	return int64(f * mult)
}

func atoi(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// ParseDF reads "docker system df --format '{{json .}}'" (one JSON object per line).
func ParseDF(out string) []Type {
	var ts []Type
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		ts = append(ts, Type{Type: str(m["Type"]), Total: atoi(m["TotalCount"]), Active: atoi(m["Active"]),
			Size: ParseSize(str(m["Size"])), Reclaimable: ParseSize(str(m["Reclaimable"]))})
	}
	if ts == nil {
		ts = []Type{}
	}
	return ts
}

// ParseDFVerbose reads "docker system df -v --format '{{json .}}'" into r.
func ParseDFVerbose(out string, r *Report) {
	var m map[string][]map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &m) != nil {
		return
	}
	for _, x := range m["Images"] {
		r.Images = append(r.Images, Image{Repository: str(x["Repository"]), Tag: str(x["Tag"]), ID: str(x["ID"]),
			Size: ParseSize(str(x["Size"])), Containers: atoi(x["Containers"]), Created: str(x["CreatedSince"])})
	}
	for _, x := range m["Containers"] {
		r.Containers = append(r.Containers, Container{Name: str(x["Names"]), Image: str(x["Image"]), State: str(x["State"]),
			Status: str(x["Status"]), Size: ParseSize(str(x["Size"]))})
	}
	for _, x := range m["Volumes"] {
		r.Volumes = append(r.Volumes, Volume{Name: str(x["Name"]), Links: atoi(x["Links"]), Size: ParseSize(str(x["Size"])), Labels: str(x["Labels"])})
	}
	for _, x := range m["BuildCache"] {
		r.BuildCacheItems++
		r.BuildCacheBytes += ParseSize(str(x["Size"]))
	}
	sort.SliceStable(r.Images, func(i, j int) bool { return r.Images[i].Size > r.Images[j].Size })
	sort.SliceStable(r.Containers, func(i, j int) bool { return r.Containers[i].Size > r.Containers[j].Size })
	sort.SliceStable(r.Volumes, func(i, j int) bool { return r.Volumes[i].Size > r.Volumes[j].Size })
}

// Suggest lists prune commands, safest first. It never includes --volumes in
// a combined prune and never -a without saying what it costs.
func Suggest(r Report) []Suggestion {
	out := []Suggestion{}
	get := func(name string) (Type, bool) {
		for _, t := range r.Types {
			if strings.EqualFold(t.Type, name) {
				return t, true
			}
		}
		return Type{}, false
	}
	if t, ok := get("Build Cache"); ok && t.Reclaimable > 0 {
		out = append(out, Suggestion{Command: "docker builder prune", Frees: t.Reclaimable, What: "unused build cache",
			Caution: "the next docker build is slower until the cache refills"})
	}
	if t, ok := get("Containers"); ok && t.Reclaimable > 0 {
		out = append(out, Suggestion{Command: "docker container prune", Frees: t.Reclaimable, What: "stopped containers",
			Caution: "anything written inside a stopped container (not in a volume) is lost"})
	}
	if t, ok := get("Images"); ok && t.Reclaimable > 0 {
		out = append(out, Suggestion{Command: "docker image prune", What: "dangling (untagged) images", Caution: "frees only untagged layers; often small"})
		out = append(out, Suggestion{Command: "docker image prune -a", Frees: t.Reclaimable, What: "every image no container uses",
			Caution: "images are downloaded or rebuilt again the next time you need them"})
	}
	if t, ok := get("Local Volumes"); ok && t.Reclaimable > 0 {
		out = append(out, Suggestion{Command: "docker volume prune", Frees: t.Reclaimable, What: "volumes no container uses",
			Caution: "volumes hold data such as local databases; this deletes it for good. Only if you're sure"})
	}
	return out
}
