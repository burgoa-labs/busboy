package main

import "strings"

// globalFlagsBeforeCommand are flags that may be written before the command,
// as in "bb --json now". They are moved behind the command so every command's
// own flag parsing sees them.
var globalFlagsBeforeCommand = map[string]bool{
	"--json": true, "-json": true, "--json=true": true, "--json=false": true,
}

// normalizeArgs accepts two spellings that used to fail with
// "busboy doesn't have a ... command":
//   - flags before the command: bb --json now
//   - the whole command line as one argument: bb "now --json" (what happens in
//     zsh when a variable holding "now --json" is expanded unquoted, because
//     zsh does not split words). Only done when the first word is a known
//     command and every later word starts with "-", so a real path or label
//     with spaces is never split.
func normalizeArgs(args []string) []string {
	if len(args) == 1 && strings.Contains(strings.TrimSpace(args[0]), " ") {
		words := strings.Fields(args[0])
		if len(words) > 1 && isCommand(words[0]) {
			// Accept only flags and the values of flags that take one, so a
			// label or path that happens to start with a command name and
			// contains spaces is never split.
			ok := strings.HasPrefix(words[1], "-")
			for i := 1; ok && i < len(words); i++ {
				w := words[i]
				if strings.HasPrefix(w, "-") {
					if flagsWithValue[strings.TrimLeft(w, "-")] && i+1 < len(words) && !strings.HasPrefix(words[i+1], "-") {
						i++
					}
					continue
				}
				ok = false
			}
			if ok {
				args = words
			}
		}
	}
	i := 0
	for i < len(args) && globalFlagsBeforeCommand[args[i]] {
		i++
	}
	if i > 0 && i < len(args) && isCommand(args[i]) {
		out := []string{args[i]}
		out = append(out, args[:i]...)
		out = append(out, args[i+1:]...)
		return out
	}
	return args
}

// flagsWithValue are flags whose value is a separate word.
var flagsWithValue = map[string]bool{
	"config": true, "roots": true, "budget": true, "lang": true, "limit": true, "tier": true,
	"category": true, "older": true, "project": true, "depth": true, "out": true, "html": true,
	"png": true, "price-per-gb": true, "frame": true, "keys": true, "rows": true, "id": true,
}

func isCommand(s string) bool {
	if _, ok := cmdHelp[s]; ok {
		return true
	}
	switch s {
	case "hooks", "standby", "help", "version":
		return true
	}
	return false
}
