//go:build !unix

package core

import "os/exec"

func setKillGroup(cmd *exec.Cmd) {}
