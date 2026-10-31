//go:build !windows

package win32

import "context"

func ListWindows(string) ([]WindowInfo, error)  { return nil, unavailable() }
func ProcessElevated() bool                     { return false }
func StartProcess(string, bool) (uint32, error) { return 0, unavailable() }

func InstallInputDriver(context.Context, string) error { return unavailable() }
