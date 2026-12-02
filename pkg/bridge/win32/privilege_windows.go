//go:build windows

package win32

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func windowProcess(hwnd uintptr) (uint32, error) {
	var pid uint32
	n, _, err := user.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if n == 0 || pid == 0 {
		return 0, fmt.Errorf("target window is unavailable: %w", err)
	}
	return pid, nil
}

func integrity(token windows.Token) (uint32, error) {
	var size uint32
	err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &size)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return 0, err
	}
	if size == 0 || size > 65536 {
		return 0, fmt.Errorf("invalid Windows token information")
	}
	b := make([]byte, size)
	if err = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &b[0], size, &size); err != nil {
		return 0, err
	}
	if len(b) < int(unsafe.Sizeof(windows.Tokenmandatorylabel{})) {
		return 0, fmt.Errorf("truncated Windows integrity label")
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&b[0]))
	// TOKEN_MANDATORY_LABEL points to a SID within this same buffer. Read the
	// bounded SID bytes directly, preserving Go pointer provenance under -race.
	offset := uintptr(unsafe.Pointer(label.Label.Sid)) - uintptr(unsafe.Pointer(&b[0]))
	if offset > uintptr(len(b)-8) {
		return 0, fmt.Errorf("invalid Windows integrity SID")
	}
	count := int(b[int(offset)+1])
	end := int(offset) + 8 + 4*count
	if count < 1 || count > 15 || end > len(b) {
		return 0, fmt.Errorf("Windows token has no integrity level")
	}
	return binary.LittleEndian.Uint32(b[end-4 : end]), nil
}

func needsElevation(hwnd uintptr) (bool, error) {
	self := windows.GetCurrentProcessToken()
	if self.IsElevated() {
		return false, nil
	}
	pid, err := windowProcess(hwnd)
	if err != nil {
		return false, err
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(p)
	var target windows.Token
	err = windows.OpenProcessToken(p, windows.TOKEN_QUERY, &target)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer target.Close()
	currentLevel, err := integrity(self)
	if err != nil {
		return false, err
	}
	targetLevel, err := integrity(target)
	return targetLevel > currentLevel, err
}

// ShellExecuteEx is used directly, with a quoted executable argument vector;
// no command interpreter or Administrator terminal is involved.
type shellExecuteInfo struct {
	Size, Mask                        uint32
	Window                            uintptr
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance, IDList                  uintptr
	Class                             *uint16
	ClassKey                          uintptr
	HotKey                            uint32
	Icon                              uintptr
	Process                           windows.Handle
}

func launchElevated(args []string) (windows.Handle, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	directory, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	return launchShell(executable, directory, args, "runas", 0)
}

func launchShell(executable, directory string, args []string, verbName string, show int32) (windows.Handle, error) {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = syscall.EscapeArg(arg)
	}
	verb, _ := windows.UTF16PtrFromString(verbName)
	file, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return 0, err
	}
	parameters, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return 0, err
	}
	cwd, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2|4)
	if int32(hr) < 0 {
		return 0, fmt.Errorf("initialize Windows elevation: HRESULT %#x", hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	info := shellExecuteInfo{Mask: 0x40 | 0x100 | 0x400, Verb: verb, File: file, Parameters: parameters, Directory: cwd, Show: show}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, fmt.Errorf("Windows administrator permission was declined")
		}
		return 0, fmt.Errorf("request Windows administrator permission: %w", err)
	}
	if info.Process == 0 {
		return 0, fmt.Errorf("Windows did not return a process handle")
	}
	return info.Process, nil
}

// reapController reports whether it had to terminate the helper, whose
// releases then never ran.
func reapController(process windows.Handle) (terminated bool) {
	defer windows.CloseHandle(process)
	// Pipe closure is the graceful shutdown signal. Only terminate our exact
	// child process if a stalled Windows call prevents its exit.
	state, _ := windows.WaitForSingleObject(process, 3000)
	if state == uint32(windows.WAIT_TIMEOUT) {
		windows.TerminateProcess(process, 1)
		windows.WaitForSingleObject(process, 3000)
		return true
	}
	return false
}
