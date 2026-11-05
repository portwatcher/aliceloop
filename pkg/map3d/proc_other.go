//go:build !windows

package map3d

import "os/exec"

func hideWindow(*exec.Cmd) {}
