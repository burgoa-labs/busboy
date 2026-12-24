// Package chosen handles paths the user names on purpose with bb rm even
// though no cleanup rule flagged them: it resolves
// the path safely, refuses the places busboy never moves, and describes the
// item so the shared move engine can check and move it like any other.
package chosen

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/scan/categories"
	"github.com/burgoa-labs/busboy/internal/scan/worktrees"
)

// Kinds of items this package makes.
const (
	Kind           = "chosen"     // named with bb rm, not flagged by a rule
	KindRemembered = "remembered" // listed because of ~/.busboy/remembered.yaml
	Label          = "chosen by you"
	RememberLabel  = "you asked busboy to remember this"
)

// Is reports an item this package describes.
func Is(it core.Item) bool { return it.Kind == Kind || it.Kind == KindRemembered }

// RealHome is $HOME with every symlink resolved.
func RealHome() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(h); err == nil {
		return r
	}
	return filepath.Clean(h)
}

// Resolve turns an rm operand into the path to move, through the
// one resolver every command uses (core.ResolveUserPath): parent folders are
// resolved to their real location (so ".." applies after symlinks), and the
// last part is kept as named, so a symlink operand is the link itself. A
// path ending in "/" or "/." names the folder it reaches and must reach an
// existing folder: a file, a dangling link or nothing there is an error,
// never the link or the file. ~ is $HOME written in full. Each part takes
// the spelling stored on disk where the volume ignores case. A missing last
// part (or missing folders before it, with no ".." in the way) is not an
// error: path is returned and exists is false. isLink is set when the named
// path is a symlink.
func Resolve(arg string) (path string, isLink bool, err error) {
	u, err := core.ResolveUserPath(arg, core.PathMode{KeepLink: true, MissingParents: true, TrueCase: true})
	if err != nil {
		return "", false, err
	}
	return u.Path, u.IsLink, nil
}

// libraryRefused are the folders under ~/Library busboy never moves,
// nor anything inside them.
var libraryRefused = []string{
	"Keychains", "Preferences", "LaunchAgents", "LaunchDaemons", "PrivilegedHelperTools",
	"Application Scripts", "Mobile Documents", "CloudStorage", "Mail", "Messages", "Calendars",
	"Reminders", "Contacts", "Accounts", "IdentityServices", "Sharing", "Passes", "HomeKit",
	"Shortcuts", "Suggestions", "IntelligencePlatform", "Biome", "Metadata", "Cookies",
	"HTTPStorages", "WebKit", "Safari", "Finance", "Photos",
	"Application Support/com.apple.TCC", "Application Support/FilesystemMetadata",
}

// homeRefused are dot folders in home busboy never moves, nor anything in them.
var homeRefused = []string{".busboy", ".ssh", ".gnupg", ".aws"}

// Refusal says why path (already resolved by Resolve) can never be a chosen
// item, or "" if it can. home is the real home folder. It looks only at the
// path: existence, protections and processes are checked elsewhere. On a
// volume that ignores case (the macOS default) every comparison ignores
// case too, so ~/.SSH or ~/Library/keychains is refused like ~/.ssh and
// ~/Library/Keychains. A folder that holds a refused location is refused
// too, because moving it would move what it holds.
func Refusal(path, home string) string { return refusal(path, home, true) }

// SensitiveRefusal says why path (resolved, symlinks included) is a place
// busboy never moves anything from, whichever rule or fallback picked it:
// $HOME itself, ~/.busboy, ~/.ssh, ~/.gnupg, ~/.aws, the system and
// app-critical folders under ~/Library, and an app's own folder in
// ~/Library/Containers. It is the hard gate that runs before scan matches,
// the dependency fallback (--reinstall-ok) and the chosen fallback, and
// again in the engine right before a move; so a node_modules inside ~/.ssh
// never moves. ~/Library/Developer is in it too (only DerivedData and what
// is inside it may move, by their rules), so a custom rule can't reach it.
// Each place is checked as spelled and at its real location: a reserved
// folder that is a symlink reserves its target. It leaves out the checks
// that only apply to paths no rule flagged (outside $HOME, the top-level
// folders, which rm and clean PATH refuse on their own).
func SensitiveRefusal(path, home string) string { return refusal(path, home, false) }

// refusal checks path as given, then where it really is, then against the
// real location of each reserved place: a reserved folder that is a symlink
// (or sits under one) makes its target and everything in it reserved too,
// so ~/.ssh pointing to ~/private/keys refuses ~/private/keys/x.
func refusal(path, home string, all bool) string {
	if why := placeRefusal(path, home, all); why != "" {
		return why
	}
	real := realOf(path)
	if real != path {
		if why := placeRefusal(real, home, all); why != "" {
			return why
		}
	}
	return relocatedRefusal(real, home, all)
}

// realOf is path with its folders resolved through symlinks; the last part
// is kept (a symlink there is the link, which is what moves).
func realOf(path string) string {
	if !filepath.IsAbs(path) || path == "/" {
		return path
	}
	d, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return path
	}
	return filepath.Join(d, filepath.Base(path))
}

// reservedPlaces are the reserved locations in home that a symlink may
// relocate: the credential and busboy folders, ~/Library, and each refused
// location in it (with Developer/Xcode/DerivedData, the allowed exception,
// so a relocated one keeps its own rules).
func reservedPlaces(home string, all bool) []string {
	var out []string
	for _, d := range homeRefused {
		out = append(out, filepath.Join(home, d))
	}
	lib := filepath.Join(home, "Library")
	out = append(out, lib)
	for _, d := range libraryRefused {
		out = append(out, filepath.Join(lib, d))
	}
	out = append(out, filepath.Join(lib, "Containers"), filepath.Join(lib, "Group Containers"),
		filepath.Join(lib, "Developer"), filepath.Join(lib, "Developer/Xcode/DerivedData"))
	if all {
		// A top-level folder that is a symlink: its target is that folder.
		if ents, err := os.ReadDir(home); err == nil {
			for _, e := range ents {
				if e.Type()&os.ModeSymlink != 0 {
					out = append(out, filepath.Join(home, e.Name()))
				}
			}
		}
	}
	return out
}

// relocatedRefusal refuses a real path that is at or inside the real
// location of a reserved place reached through a symlink: it is checked as
// if it were spelled through that place.
func relocatedRefusal(real, home string, all bool) string {
	if home == "" || !filepath.IsAbs(real) {
		return ""
	}
	fold := core.CaseInsensitive(home)
	within := func(p, root string) bool {
		if fold {
			return core.Within(strings.ToLower(p), strings.ToLower(root))
		}
		return core.Within(p, root)
	}
	// Every relocated place that holds real is checked, and any refusal
	// wins: a relocated ~/Library never masks a ~/.aws that points into the
	// same tree. The DerivedData exception holds through either spelling.
	places := reservedPlaces(home, all)
	sort.Strings(places)
	for _, place := range places {
		r, err := filepath.EvalSymlinks(place)
		if err != nil || r == place || (fold && strings.EqualFold(r, place)) {
			continue
		}
		if r == "/" || !within(real, r) {
			continue
		}
		spelled := place + real[len(r):]
		if why := placeRefusal(spelled, home, all); why != "" {
			return why + " (" + shortHome(r, home) + " is where " + shortHome(place, home) + " really is)"
		}
	}
	return ""
}

// placeRefusal checks the path as spelled against the reserved places.
func placeRefusal(path, home string, all bool) string {
	fold := home != "" && core.CaseInsensitive(home)
	key := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	kp, kh := key(path), key(home)
	short := shortHome(path, home)
	if fold && home != "" && len(path) > len(home) && strings.EqualFold(path[:len(home)], home) {
		short = shortHome(home+path[len(home):], home)
	}
	if kp == "/" || kp == kh {
		return short + " is your home folder; busboy never moves it"
	}
	if home == "" || !core.Within(kp, kh) {
		if !all {
			return ""
		}
		return short + " is outside your home folder; busboy moves only paths inside it that you name, or ones its rules flag (" + "bb paths" + ")"
	}
	rel, _ := filepath.Rel(kh, kp)
	for _, d := range homeRefused {
		if rel == d || strings.HasPrefix(rel, d+"/") {
			if d == ".busboy" {
				return short + " is busboy's own folder (holding, rescue and rules); busboy never moves it"
			}
			return short + " holds keys or credentials; busboy never moves it"
		}
	}
	if !strings.Contains(rel, "/") && all {
		// Directly inside home: files are fine, folders are not.
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			return short + " is a top-level folder in your home folder; busboy never moves those (name something inside it)"
		}
		return ""
	}
	if lib, ok := strings.CutPrefix(rel, key("Library")+"/"); ok {
		for _, d := range libraryRefused {
			if kd := key(d); lib == kd || strings.HasPrefix(lib, kd+"/") {
				return shortHome(filepath.Join(home, "Library", d), home) + " is protected system data; busboy never moves it"
			}
		}
		for _, d := range libraryRefused {
			if strings.HasPrefix(key(d), lib+"/") {
				return short + " holds " + shortHome(filepath.Join(home, "Library", d), home) + " (protected system data); busboy never moves it or a folder that holds it"
			}
		}
		for _, c := range []string{"Containers", "Group Containers"} {
			kc := key(c)
			if lib == kc {
				return short + " is protected system data; busboy never moves it"
			}
			if rest, ok := strings.CutPrefix(lib, kc+"/"); ok && !strings.Contains(rest, "/") {
				return short + " is an app's own data folder; busboy never moves it (folders inside it are allowed)"
			}
		}
		dev, dd := key("Developer"), key("Developer/Xcode/DerivedData")
		if lib == dev || strings.HasPrefix(lib, dev+"/") {
			if lib == dd {
				return short + " is protected developer data; busboy never moves it (folders inside it are allowed)"
			}
			if !strings.HasPrefix(lib, dd+"/") {
				return short + " is protected developer data; busboy never moves it"
			}
		}
	}
	return ""
}

// TopLevelRefusal says why path (resolved) is $HOME itself or a folder
// directly inside $HOME, which bb rm never moves whatever rule matches it, or "" otherwise. Case is ignored where the volume ignores it.
// Files directly inside $HOME are allowed.
func TopLevelRefusal(path, home string) string {
	if home == "" {
		return ""
	}
	fold := core.CaseInsensitive(home)
	eq := func(a, b string) bool {
		if fold {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	if !eq(path, home) && path != "/" && !eq(filepath.Dir(path), home) {
		return ""
	}
	// The same reason the full refusal list gives (for example ~/.ssh
	// "holds keys or credentials"); files directly inside $HOME pass.
	return Refusal(path, home)
}

// InLibrary reports a path inside ~/Library (for the app data warning).
func InLibrary(path, home string) bool {
	return core.Within(path, filepath.Join(home, "Library")) && path != filepath.Join(home, "Library")
}

// GitRepos lists the git repos and worktrees at or inside path (a folder or
// file with a .git entry), never descending into .git itself.
func GitRepos(ctx context.Context, path string) []string {
	var out []string
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
				out = append(out, p)
			}
		}
		return nil
	})
	return out
}

// Item describes path as a chosen item: identity, size, newest content
// time and running processes, so the engine can re-check it right before
// the move. path is used exactly as given (a symlink stays a link).
func Item(ctx context.Context, path string, wo worktrees.Options) core.Item {
	fi, _ := os.Lstat(path)
	sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	si := core.Measure(sctx, path)
	cancel()
	it := core.Item{ID: worktrees.ID("ch_", path), Rule: Kind, Kind: Kind, Label: Label, SafetyClass: core.S1,
		Path: path, Verdict: core.Review, SizeBytes: si.Bytes, SizeComplete: si.Complete, NewestMTime: si.NewestMTime,
		UniqueCommits: []string{}, Reasons: []core.Reason{}}
	it.Fingerprint.SizeBytes = si.Bytes
	if fi != nil {
		it.Fingerprint.DirMTimeNs = fi.ModTime().UnixNano()
		it.Fingerprint.Dev, it.Fingerprint.Ino = core.StatID(fi)
	}
	if si.Complete {
		it.Fingerprint.ContentNs = si.ContentNs
	}
	if !si.Complete || si.Errors != 0 {
		it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "the item's contents (permission denied or unreadable)"}))
	}
	if fi == nil || fi.Mode()&os.ModeSymlink == 0 {
		if r, ok := worktrees.SelfReason(wo, path); ok {
			it.Reasons = append(it.Reasons, r)
		}
		if wo.ProcErr != nil {
			it.Reasons = append(it.Reasons, core.NewReason(core.ProbeFailed, core.Block, map[string]string{"what": "processes"}, wo.ProcErr.Error()))
		} else {
			if live := core.ProcsUnder(wo.Procs, path); len(live) > 0 {
				it.Reasons = append(it.Reasons, worktrees.LiveReason(live))
				for _, p := range live {
					it.Fingerprint.LiveProcs = append(it.Fingerprint.LiveProcs, p.PID)
				}
			}
			if r, ok := categories.ProjectInUseReason(wo.Procs, path, nil); ok {
				it.Reasons = append(it.Reasons, r)
			}
		}
	}
	for _, r := range it.Reasons {
		if r.Severity == core.Block {
			it.Verdict = core.Keep
			break
		}
	}
	return it
}

// BlockReason is the first blocking reason's code and evidence, for a refusal.
func BlockReason(it core.Item) (core.Reason, bool) {
	for _, r := range it.Reasons {
		if r.Severity == core.Block {
			return r, true
		}
	}
	return core.Reason{}, false
}

// ErrNotExist is returned for a path that does not exist.
var ErrNotExist = errors.New("does not exist")

func shortHome(p, home string) string {
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~/" + strings.TrimPrefix(p, home+"/")
	}
	if p == home && home != "" {
		return "~"
	}
	return p
}
