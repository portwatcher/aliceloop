package desktop

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

var (
	kernel32      = windows.NewLazySystemDLL("kernel32.dll")
	attachConsole = kernel32.NewProc("AttachConsole")
	allocConsole  = kernel32.NewProc("AllocConsole")
	freeConsole   = kernel32.NewProc("FreeConsole")
)

// borrowedInput is set when AttachConsole gave stdin the parent's console:
// a shell does not wait for a GUI-subsystem program, so it reads that
// console's input at the same time.
var borrowedInput bool

// attachParentProcess is ATTACH_PARENT_PROCESS, (DWORD)-1.
const attachParentProcess = ^uintptr(0)

// AttachConsole gives a GUI-subsystem build (-H windowsgui, which opens no
// console window on a double-click) the console of the terminal that
// started it, so `aliceloop run …` typed there still prints. Standard
// handles the parent already redirected (a pipe or a file) are kept. It
// does nothing when the process has a console of its own (an ordinary
// console build, where attaching fails) or its parent has none (Explorer).
func AttachConsole() {
	stdin, stdout, stderr := valid(windows.STD_INPUT_HANDLE), valid(windows.STD_OUTPUT_HANDLE), valid(windows.STD_ERROR_HANDLE)
	if stdin && stdout && stderr {
		return
	}
	if r, _, _ := attachConsole.Call(attachParentProcess); r == 0 {
		return
	}
	if !stdin {
		reopen(&os.Stdin, "CONIN$", os.O_RDWR, windows.STD_INPUT_HANDLE)
		borrowedInput = true
	}
	if !stdout {
		reopen(&os.Stdout, "CONOUT$", os.O_RDWR, windows.STD_OUTPUT_HANDLE)
	}
	if !stderr {
		reopen(&os.Stderr, "CONOUT$", os.O_RDWR, windows.STD_ERROR_HANDLE)
		log.SetOutput(os.Stderr)
	}
}

func valid(std uint32) bool {
	h, err := windows.GetStdHandle(std)
	return err == nil && h != 0 && h != windows.InvalidHandle
}

func reopen(f **os.File, name string, flag int, std uint32) {
	c, err := os.OpenFile(name, flag, 0)
	if err != nil {
		return
	}
	windows.SetStdHandle(std, windows.Handle(c.Fd()))
	*f = c
}

// SharedConsole reports whether the process reads a console the shell that
// started it reads too: a GUI-subsystem build typed into cmd or PowerShell,
// which return to their prompt at once.
func SharedConsole() bool { return borrowedInput }

// OwnConsole gives the process a console window of its own (Windows
// Terminal or conhost, as the system's default terminal says), for an
// interactive prompt the shell would otherwise compete for. done asks for
// Enter before the window closes, so its last lines can be read.
func OwnConsole() (done func(), err error) {
	freeConsole.Call()
	if r, _, e := allocConsole.Call(); r == 0 {
		return func() {}, e
	}
	reopen(&os.Stdin, "CONIN$", os.O_RDWR, windows.STD_INPUT_HANDLE)
	reopen(&os.Stdout, "CONOUT$", os.O_RDWR, windows.STD_OUTPUT_HANDLE)
	reopen(&os.Stderr, "CONOUT$", os.O_RDWR, windows.STD_ERROR_HANDLE)
	log.SetOutput(os.Stderr)
	borrowedInput = false
	return func() {
		os.Stdout.WriteString("\nPress Enter to close this window.")
		var b [1]byte
		os.Stdin.Read(b[:])
	}, nil
}
