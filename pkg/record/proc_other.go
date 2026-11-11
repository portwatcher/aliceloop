//go:build !unix && !windows

package record

import "os/exec"

func ownProcessGroup(*exec.Cmd) {}
