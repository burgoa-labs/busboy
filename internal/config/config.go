// Package config loads Busboy's data-driven categories. Load order:
// --config flag, then ~/.busboy/config.yaml, then the embedded default.
// YAML is preferred; JSON is accepted (JSON is valid YAML).
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/burgoa-labs/busboy/internal/core"
)

//go:embed default.yaml
var DefaultYAML []byte

// Config is the whole file.
type Config struct {
	Version       int        `yaml:"version" json:"version"`
	WorktreeRoots []string   `yaml:"worktree_roots" json:"worktree_roots"`
	Categories    []Category `yaml:"categories" json:"categories"`
	Source        string     `yaml:"-" json:"source"`
	// Remembered are the entries of ~/.busboy/remembered.yaml,
	// read by Load; scans list what they match as review items.
	Remembered []Remembered `yaml:"-" json:"-"`
}

// Category is one data-driven rule.
type Category struct {
	ID             string            `yaml:"id" json:"id"`
	Labels         map[string]string `yaml:"labels" json:"labels"`
	SafetyClass    core.SafetyClass  `yaml:"safety_class" json:"safety_class"`
	Verdict        core.Verdict      `yaml:"verdict" json:"verdict"`
	BlockIfRunning []string          `yaml:"block_if_running" json:"block_if_running,omitempty"`
	Match          Match             `yaml:"match" json:"match"`
	// Enabled defaults to true. Rules whose paths are not confirmed ship with
	// enabled: false (off by default).
	Enabled *bool `yaml:"enabled" json:"enabled,omitempty"`
	// Confirmed records whether every path in the rule is documented upstream:
	// by the tool's vendor (docs, or source code for open source tools), or as a
	// standard folder of the framework the app is built on (Electron, VS Code).
	// Informational only.
	Confirmed *bool `yaml:"confirmed" json:"confirmed,omitempty"`
	// Reason is the plain-English why, shown by bb paths.
	Reason string `yaml:"reason" json:"reason,omitempty"`
	// Group marks items the listings treat apart: "temp" (system temp
	// folders macOS also clears) and "app_data" (app caches and offline
	// data, moved only by an explicit rm pick). Both are review at most.
	Group string `yaml:"group" json:"group,omitempty"`
}

// Groups a category may set.
const (
	GroupTemp    = core.GroupTemp
	GroupAppData = core.GroupAppData
)

// IsEnabled reports whether the category runs (default true).
func (c Category) IsEnabled() bool { return c.Enabled == nil || *c.Enabled }

// IsConfirmed reports whether the rule's paths are documented upstream.
func (c Category) IsConfirmed() bool { return c.Confirmed != nil && *c.Confirmed }

// Tier is the plain name of the category's verdict, as review and quick show it.
func (c Category) Tier() string {
	switch c.Verdict {
	case core.Removable:
		return "safe to clear"
	case core.Review:
		return "review"
	}
	return "just so you know"
}

// Active returns only the enabled categories.
func (c *Config) Active() []Category {
	var out []Category
	for _, cat := range c.Categories {
		if cat.IsEnabled() {
			out = append(out, cat)
		}
	}
	return out
}

// Match says which filesystem entries belong to a category.
type Match struct {
	Paths             []string `yaml:"paths" json:"paths,omitempty"`
	Names             []string `yaml:"names" json:"names,omitempty"`
	Roots             []string `yaml:"roots" json:"roots,omitempty"`
	MaxDepth          int      `yaml:"max_depth" json:"max_depth,omitempty"`
	Exclude           []string `yaml:"exclude" json:"exclude,omitempty"`
	MinAgeDays        int      `yaml:"min_age_days" json:"min_age_days,omitempty"`
	MinSize           string   `yaml:"min_size" json:"min_size,omitempty"`
	Type              string   `yaml:"type" json:"type,omitempty"`
	RequireGitignored bool     `yaml:"require_gitignored" json:"require_gitignored,omitempty"`
	// Fallback: match only paths no other category covers (the path, a
	// folder above it or a folder inside it), so one folder is never listed
	// twice. With min_size, a size walk that stops early counts only when it
	// already reached min_size.
	Fallback     bool  `yaml:"fallback" json:"fallback,omitempty"`
	MinSizeBytes int64 `yaml:"-" json:"-"`
}

// Label returns the label for lang, falling back to English then the id.
func (c Category) Label(lang string) string {
	if l := c.Labels[lang]; l != "" {
		return l
	}
	if l := c.Labels["en"]; l != "" {
		return l
	}
	return c.ID
}

// Error is a validation error with an i18n key and arguments.
type Error struct {
	Key  string
	Args map[string]string
	Err  error // the underlying error, if any (a file that can't be read)
}

// Unwrap lets errors.Is see the cause (fs.ErrPermission, fs.ErrNotExist).
func (e *Error) Unwrap() error { return e.Err }

func (e *Error) Error() string {
	parts := []string{e.Key}
	for k, v := range e.Args {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, " ")
}

// Errors is a list of validation errors.
type Errors []*Error

// Unwrap lets errors.Is and errors.As look at each error in the list.
func (es Errors) Unwrap() []error {
	out := make([]error, len(es))
	for i, e := range es {
		out[i] = e
	}
	return out
}

func (es Errors) Error() string {
	s := make([]string, len(es))
	for i, e := range es {
		s[i] = e.Error()
	}
	return strings.Join(s, "; ")
}

func newErr(key string, kv ...string) *Error {
	args := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		args[kv[i]] = kv[i+1]
	}
	return &Error{Key: key, Args: args}
}

// Parse decodes YAML or JSON strictly (unknown fields are errors) and validates.
func Parse(data []byte, source string) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, Errors{newErr("config.err.parse", "source", source, "detail", err.Error())}
	}
	// A second YAML document is never ignored.
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, Errors{newErr("config.err.parse", "source", source, "detail", "a second YAML document follows the first; put everything in one document")}
	} else if !errors.Is(err, io.EOF) {
		return nil, Errors{newErr("config.err.parse", "source", source, "detail", err.Error())}
	}
	c.Source = source
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Default returns the embedded default config.
func Default() *Config {
	c, err := Parse(DefaultYAML, "embedded:default.yaml")
	if err != nil {
		panic("embedded default config is invalid: " + err.Error())
	}
	return c
}

// Load applies the load order. A file that exists but is invalid is an error
// (never silently fall back to something else).
func Load(flagPath string) (*Config, error) {
	c, err := loadRules(flagPath)
	if err != nil {
		return nil, err
	}
	// A remembered.yaml that can't be parsed is a config error.
	rem, err := LoadRemembered()
	if err != nil {
		return nil, err
	}
	c.Remembered = rem
	return c, nil
}

// ResolvePath is where a --config path really is, through the one path
// checker every command uses: ".." after symlinks, a part that
// can't be followed is an error, and the file must exist.
func ResolvePath(flagPath string) (string, error) {
	u, err := core.ResolveUserPath(flagPath, core.PathMode{MustExist: true})
	if err != nil {
		return "", err
	}
	return u.Path, nil
}

func loadRules(flagPath string) (*Config, error) {
	if flagPath != "" {
		// The one path checker: the file read is the file start
		// saves for check and done, never a lexically cleaned guess.
		rp, err := ResolvePath(flagPath)
		if err != nil {
			e := newErr("config.err.read", "source", flagPath, "detail", core.PathWhy(flagPath, err))
			e.Err = err
			return nil, Errors{e}
		}
		b, err := os.ReadFile(rp)
		if err != nil {
			e := newErr("config.err.read", "source", flagPath, "detail", err.Error())
			e.Err = err
			return nil, Errors{e}
		}
		return Parse(b, flagPath)
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"config.yaml", "config.yml", "config.json"} {
			p := filepath.Join(home, ".busboy", name)
			b, err := os.ReadFile(p)
			if errors.Is(err, os.ErrNotExist) {
				// A symlink whose target is gone is a broken config, not a
				// missing one.
				if fi, lerr := os.Lstat(p); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
					e := newErr("config.err.read", "source", p, "detail", "it is a symlink to a file that does not exist")
					e.Err = err
					return nil, Errors{e}
				}
				continue
			}
			if err != nil {
				e := newErr("config.err.read", "source", p, "detail", err.Error())
				e.Err = err
				return nil, Errors{e}
			}
			return Parse(b, p)
		}
	}
	return Default(), nil
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Validate checks the config and fills derived fields.
func (c *Config) Validate() error {
	var errs Errors
	if c.Version != 1 {
		errs = append(errs, newErr("config.err.version", "version", strconv.Itoa(c.Version)))
	}
	seen := map[string]bool{}
	for i := range c.Categories {
		cat := &c.Categories[i]
		where := cat.ID
		if where == "" {
			where = "#" + strconv.Itoa(i+1)
		}
		if cat.ID == "" {
			errs = append(errs, newErr("config.err.no_id", "index", strconv.Itoa(i+1)))
		} else if !idRe.MatchString(cat.ID) {
			errs = append(errs, newErr("config.err.bad_id", "category", where))
		} else if seen[cat.ID] {
			errs = append(errs, newErr("config.err.dup_id", "category", where))
		}
		seen[cat.ID] = true
		switch cat.SafetyClass {
		case core.S0, core.S1, core.S2, core.S3, core.S4:
		default:
			errs = append(errs, newErr("config.err.bad_class", "category", where, "value", string(cat.SafetyClass)))
		}
		switch cat.Verdict {
		case core.Removable:
			if cat.SafetyClass != core.S1 {
				errs = append(errs, newErr("config.err.removable_needs_s1", "category", where))
			}
		case core.Review, core.ReportOnly:
		default:
			errs = append(errs, newErr("config.err.bad_verdict", "category", where, "value", string(cat.Verdict)))
		}
		m := &cat.Match
		if len(m.Paths) == 0 && len(m.Names) == 0 {
			errs = append(errs, newErr("config.err.no_match", "category", where))
		}
		if len(m.Names) > 0 && len(m.Roots) == 0 {
			errs = append(errs, newErr("config.err.names_need_roots", "category", where))
		}
		for _, g := range append(append(append([]string{}, m.Paths...), m.Exclude...), m.Roots...) {
			if _, err := filepath.Match(strings.ReplaceAll(g, "**", "*"), ""); err != nil {
				errs = append(errs, newErr("config.err.bad_glob", "category", where, "value", g))
			}
		}
		for _, n := range m.Names {
			if n == "" || strings.HasPrefix(n, "/") || strings.Contains(n, "..") {
				errs = append(errs, newErr("config.err.bad_name", "category", where, "value", n))
			}
		}
		switch cat.Group {
		case "", GroupTemp, GroupAppData:
		default:
			errs = append(errs, newErr("config.err.bad_group", "category", where, "value", cat.Group))
		}
		switch m.Type {
		case "":
			m.Type = "any"
		case "dir", "file", "any":
		default:
			errs = append(errs, newErr("config.err.bad_type", "category", where, "value", m.Type))
		}
		if m.MinAgeDays < 0 || m.MaxDepth < 0 {
			errs = append(errs, newErr("config.err.negative", "category", where))
		}
		if m.MaxDepth == 0 {
			m.MaxDepth = 4
		}
		if m.MaxDepth > 8 {
			m.MaxDepth = 8
		}
		if m.MinSize != "" {
			n, err := ParseSize(m.MinSize)
			if err != nil {
				errs = append(errs, newErr("config.err.bad_size", "category", where, "value", m.MinSize))
			}
			m.MinSizeBytes = n
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

var sizeRe = regexp.MustCompile(`^(?i)\s*([0-9]+(?:\.[0-9]+)?)\s*(b|kb|mb|gb|tb|k|m|g|t)?\s*$`)

// ParseSize parses "500MB", "1.5GB", "1024" (bytes, 1000-based units like Finder).
func ParseSize(s string) (int64, error) {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("bad size %q", s)
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	mult := map[string]float64{"": 1, "b": 1, "k": 1e3, "kb": 1e3, "m": 1e6, "mb": 1e6, "g": 1e9, "gb": 1e9, "t": 1e12, "tb": 1e12}[strings.ToLower(m[2])]
	return int64(f * mult), nil
}
