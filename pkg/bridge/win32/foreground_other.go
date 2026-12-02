//go:build !windows

package win32

func (d *Driver) Foreground() bool { return false }

func KeyPressed(string) bool { return false }
