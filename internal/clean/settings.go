package clean

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/burgoa-labs/busboy/internal/core"
)

// ErrSettingsJSON means the existing settings file is not a JSON object.
var ErrSettingsJSON = errors.New("settings.json must contain a valid JSON object; fix it first")

func settingsPath() string { return filepath.Join(Dir(), "settings.json") }

// readSettings reads settings.json as UpdateSettings would edit it. Only an
// absent file reads as empty; a dangling symlink or a file that isn't one
// JSON object is an error.
func readSettings(path string) (map[string]any, error) {
	m := map[string]any{}
	b, err := os.ReadFile(path)
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if dec.Decode(&m) != nil || m == nil || dec.Decode(new(any)) != io.EOF {
			return nil, ErrSettingsJSON
		}
		return m, nil
	}
	// Lstat distinguishes an absent file from a dangling settings symlink.
	if _, statErr := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) || !errors.Is(statErr, fs.ErrNotExist) {
		return nil, fmt.Errorf("can't read settings.json: %w", err)
	}
	return m, nil
}

// CheckSettings reports whether UpdateSettings could save to settings.json
// now: nil when it is absent or one JSON object. A question whose answer
// would be saved there isn't worth asking while this fails.
func CheckSettings() error {
	_, err := readSettings(settingsPath())
	return err
}

// UpdateSettings edits settings.json under the state lock, preserving the
// values of unrelated keys. Only an absent settings file starts as empty.
// A symlinked settings.json (a dotfiles setup) stays a symlink: the new
// contents replace the file it points to.
func UpdateSettings(edit func(map[string]any)) error {
	return WithStateLock(func() error { return UpdateSettingsLocked(edit) })
}

// UpdateSettingsLocked is UpdateSettings for a caller that already holds the
// state lock (WithStateLock), so several writes can share one lock.
func UpdateSettingsLocked(edit func(map[string]any)) error {
	path := settingsPath()
	return func() error {
		m, err := readSettings(path)
		if err != nil {
			return err
		}
		target := path
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if target, err = filepath.EvalSymlinks(path); err != nil {
				return fmt.Errorf("can't resolve settings.json: %w", err)
			}
		}
		edit(m)
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return fmt.Errorf("can't encode settings.json: %w", err)
		}
		return core.WriteFileAtomic(target, append(b, '\n'), 0o600)
	}()
}
