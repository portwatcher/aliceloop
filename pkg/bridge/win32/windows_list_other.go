//go:build !windows

package win32

func ListWindows(string) ([]WindowInfo, error)  { return nil, unavailable() }
func ProcessElevated() bool                     { return false }
func StartProcess(string, bool) (uint32, error) { return 0, unavailable() }
