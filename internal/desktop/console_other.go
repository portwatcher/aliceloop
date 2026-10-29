//go:build !windows

package desktop

// AttachConsole matters only to a Windows GUI-subsystem build; elsewhere a
// process keeps its terminal.
func AttachConsole() {}
