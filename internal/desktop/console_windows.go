package desktop

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

var attachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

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
