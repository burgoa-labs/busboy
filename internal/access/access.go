// Package access checks whether the app running busboy can read folders that
// macOS privacy settings (TCC) protect. It only tries to list the folders; it
// never reads or edits the TCC database.
package access

import (
	"os"
	"path/filepath"
)

type Folder struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Status string `json:"status"` // readable, locked, missing
}

var probes = []struct{ name, rel string }{
	{"Mail", "Library/Mail"},
	{"Messages", "Library/Messages"},
	{"Safari", "Library/Safari"},
	{"Time Machine", "Library/Application Support/com.apple.TCC"},
}

// Check lists each protected folder and whether it can be read.
func Check() []Folder {
	home, _ := os.UserHomeDir()
	out := []Folder{}
	for _, p := range probes {
		path := filepath.Join(home, p.rel)
		f := Folder{Name: p.name, Path: path, Status: "readable"}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			f.Status = "missing"
		} else if _, err := os.ReadDir(path); err != nil {
			f.Status = "locked"
		}
		out = append(out, f)
	}
	return out
}

// Granted is true when no existing protected folder is locked.
func Granted(fs []Folder) bool {
	for _, f := range fs {
		if f.Status == "locked" {
			return false
		}
	}
	return true
}

// AnyLocked reports whether at least one folder is locked.
// Status is "granted" when a probe folder could be read and none is locked,
// "not granted" when one is locked, and "unknown" when every probe folder is
// missing, so nothing proves either way.
func Status(fs []Folder) string {
	missing := 0
	for _, f := range fs {
		switch f.Status {
		case "locked":
			return "not granted"
		case "missing":
			missing++
		}
	}
	if missing == len(fs) {
		return "unknown"
	}
	return "granted"
}

func AnyLocked(fs []Folder) bool { return !Granted(fs) }

var apps = map[string]string{
	"Apple_Terminal":     "Terminal",
	"iTerm.app":          "iTerm",
	"vscode":             "Visual Studio Code (or Cursor, which uses the same setting)",
	"WarpTerminal":       "Warp",
	"ghostty":            "Ghostty",
	"WezTerm":            "WezTerm",
	"Hyper":              "Hyper",
	"Tabby":              "Tabby",
	"kitty":              "kitty",
	"JetBrains-JediTerm": "the JetBrains IDE terminal",
}

// TerminalApp names the terminal app from TERM_PROGRAM.
func TerminalApp() string {
	tp := os.Getenv("TERM_PROGRAM")
	if tp == "" {
		return "the terminal app running busboy"
	}
	if n, ok := apps[tp]; ok {
		return n
	}
	return tp
}

const SettingsURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"
