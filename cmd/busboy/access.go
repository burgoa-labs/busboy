package main

import (
	"fmt"
	"io"
	"os/exec"
	"runtime"

	"github.com/burgoa-labs/busboy/internal/access"
)

// openSettings opens the Full Disk Access pane. Tests replace it.
var openSettings = func() error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("System Settings is only on macOS")
	}
	return exec.Command("open", access.SettingsURL).Run()
}

func runAccess(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("access", stderr)
	check := fs.Bool("check", false, "report whether protected folders can be read, without opening anything")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if !parseCmd(fs, args, stdout, "busboy.access.v1") {
		return 2
	}
	if !noPositionals(fs, stdout, "busboy.access.v1", *asJSON) {
		return 2
	}
	folders := access.Check()
	status := access.Status(folders)
	granted := status == "granted"
	app := access.TerminalApp()
	if *check || *asJSON {
		if *asJSON {
			return writeJSON(stdout, map[string]any{"schema": "busboy.access.v1", "ok": true, "full_disk_access": status,
				"granted": granted, "terminal_app": app, "folders": folders, "settings_url": access.SettingsURL, "opened": false})
		}
		fmt.Fprintf(stdout, "Full Disk Access for %s: %s\n", app, status)
		for _, f := range folders {
			fmt.Fprintf(stdout, "  %-13s %s\n", f.Name, f.Status)
		}
		if status == "unknown" {
			fmt.Fprintln(stdout, "None of the folders busboy checks exists, so it can't tell whether Full Disk Access is on.")
		}
		if !granted {
			fmt.Fprintf(stdout, "Run %s access to open the Full Disk Access setting.\n", prog())
		}
		return 0
	}
	pp := pal{fancy(stdout)}
	fmt.Fprintln(stdout, pp.c(cBold, "🔓 Full Disk Access"))
	fmt.Fprintln(stdout)
	fmt.Fprintf(stdout, "macOS hides Mail, Messages, Safari and a few other folders unless %s has Full Disk Access.\n", app)
	fmt.Fprintf(stdout, "Right now busboy sees them as: %s.\n", status)
	fmt.Fprintln(stdout, "Turn it on in Privacy & Security › Full Disk Access, then restart "+app+" and run "+prog()+" access --check.")
	fmt.Fprintln(stdout, pp.c(cAmber, "⚠️  Full Disk Access applies to everything run in "+app+", not just busboy."))
	if err := openSettings(); err != nil {
		fmt.Fprintln(stderr, prog()+" access: couldn't open System Settings: "+err.Error())
		fmt.Fprintln(stderr, "Open System Settings › Privacy & Security › Full Disk Access yourself.")
		return 1
	}
	fmt.Fprintln(stdout, "Opened System Settings › Privacy & Security › Full Disk Access.")
	return 0
}
