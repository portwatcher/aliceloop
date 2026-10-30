//go:build !windows

package desktop

// AttachConsole matters only to a Windows GUI-subsystem build; elsewhere a
// process keeps its terminal.
func AttachConsole() {}

// SharedConsole is false outside Windows: a terminal waits for its program.
func SharedConsole() bool { return false }

// OwnConsole is needed only on Windows.
func OwnConsole() (done func(), err error) { return func() {}, nil }
