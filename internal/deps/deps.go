// Package deps identifies dependency folders that take a reinstall to bring
// back (node_modules, .venv, vendor, Pods, target...). They are removed only
// on purpose, by naming them with "bb rm".
package deps

import (
	"os"
	"path/filepath"
)

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Is reports whether path is a dependency folder (not a cache inside one,
// such as node_modules/.cache).
func Is(path string) bool {
	base := filepath.Base(path)
	parent := filepath.Dir(path)
	switch base {
	case "node_modules", ".venv", "venv", "Pods":
		return true
	case "vendor":
		return exists(filepath.Join(parent, "composer.json")) || exists(filepath.Join(parent, "go.mod"))
	case ".gradle":
		return exists(filepath.Join(parent, "build.gradle")) || exists(filepath.Join(parent, "build.gradle.kts")) ||
			exists(filepath.Join(parent, "settings.gradle")) || exists(filepath.Join(parent, "settings.gradle.kts"))
	case "target":
		return exists(filepath.Join(parent, "Cargo.toml"))
	}
	return false
}

// Reinstall returns the command that brings the folder back, from the lockfile.
func Reinstall(path string) string {
	base := filepath.Base(path)
	p := filepath.Dir(path)
	switch base {
	case "node_modules":
		switch {
		case exists(filepath.Join(p, "pnpm-lock.yaml")):
			return "pnpm i"
		case exists(filepath.Join(p, "yarn.lock")):
			return "yarn"
		case exists(filepath.Join(p, "bun.lockb")), exists(filepath.Join(p, "bun.lock")):
			return "bun i"
		}
		return "npm i"
	case ".venv", "venv":
		switch {
		case exists(filepath.Join(p, "uv.lock")):
			return "uv sync"
		case exists(filepath.Join(p, "requirements.txt")):
			return "pip install -r requirements.txt"
		case exists(filepath.Join(p, "Pipfile")):
			return "pipenv install"
		case exists(filepath.Join(p, "pyproject.toml")):
			return "pip install -e ."
		}
		return "pip install -r requirements.txt"
	case "vendor":
		if exists(filepath.Join(p, "composer.json")) {
			return "composer install"
		}
		return "go mod vendor"
	case "Pods":
		return "pod install"
	case ".gradle":
		if exists(filepath.Join(p, "gradlew")) {
			return "./gradlew build"
		}
		return "gradle build"
	case "target":
		return "cargo build"
	}
	return ""
}
