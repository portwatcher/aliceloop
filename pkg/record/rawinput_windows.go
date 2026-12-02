//go:build windows

package record

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procGetMessage       = user32.NewProc("GetMessageW")
	procDispatchMessage  = user32.NewProc("DispatchMessageW")
	procPostThreadMsg    = user32.NewProc("PostThreadMessageW")
	procRegisterRawInput = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData  = user32.NewProc("GetRawInputData")
	procGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmInput        = 0x00FF
	wmQuit         = 0x0012
	ridInput       = 0x10000003
	ridevInputSink = 0x00000100
	ridevRemove    = 0x00000001
	hwndMessage    = ^uintptr(2) // HWND_MESSAGE, (HWND)-3
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type rawInputDevice struct {
	usagePage, usage uint16
	flags            uint32
	target           uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// One window procedure for the process (Go callbacks are a limited
// resource); it hands WM_INPUT to the listener running now.
var (
	procOnce sync.Once
	wndProc  uintptr
	current  atomic.Pointer[func(Input)]
	buf      []byte // the window thread's only
)

func windowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if msg == wmInput {
		if emit := current.Load(); emit != nil {
			at := time.Now()
			var size uint32
			procGetRawInputData.Call(lParam, ridInput, 0, uintptr(unsafe.Pointer(&size)), rawHeader)
			if size > 0 {
				if int(size) > len(buf) {
					buf = make([]byte, size)
				}
				n, _, _ := procGetRawInputData.Call(lParam, ridInput, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), rawHeader)
				if int32(n) > 0 {
					ins, absolute, err := parseRaw(buf[:n], at)
					if err == nil {
						for _, in := range ins {
							(*emit)(in)
						}
						if absolute {
							(*emit)(Input{At: at})
						}
					}
				}
			}
		}
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// listen registers for raw keyboard and mouse input on a message-only
// window of its own thread, with RIDEV_INPUTSINK so it arrives while the
// game has the foreground. It arrives from the whole desktop: Run's
// inputRecorder drops what comes while the game does not have the
// foreground. Windows delivers it only to a process at the
// game's integrity level: an elevated game needs an elevated recorder.
// An absolute mouse report (a tablet, a remote session) is emitted as an
// empty Input.
func listen(emit func(Input)) (func(), error) {
	procOnce.Do(func() { wndProc = windows.NewCallback(windowProc) })
	if !current.CompareAndSwap(nil, &emit) {
		return nil, fmt.Errorf("record: one listener at a time")
	}
	ready := make(chan error, 1)
	done := make(chan struct{})
	var tid uint32
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid = windows.GetCurrentThreadId()
		inst, _, _ := procGetModuleHandle.Call(0)
		name, _ := windows.UTF16PtrFromString("AliceLoopRecorder")
		wc := wndClassEx{wndProc: wndProc, instance: inst, className: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))) // already registered by an earlier listen: fine
		hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, inst, 0)
		if hwnd == 0 {
			ready <- fmt.Errorf("CreateWindowEx: %w", err)
			return
		}
		defer procDestroyWindow.Call(hwnd)
		devs := []rawInputDevice{{1, 2, ridevInputSink, hwnd}, {1, 6, ridevInputSink, hwnd}} // mouse, keyboard
		if r, _, err := procRegisterRawInput.Call(uintptr(unsafe.Pointer(&devs[0])), uintptr(len(devs)), unsafe.Sizeof(devs[0])); r == 0 {
			ready <- fmt.Errorf("RegisterRawInputDevices: %w", err)
			return
		}
		defer func() {
			off := []rawInputDevice{{1, 2, ridevRemove, 0}, {1, 6, ridevRemove, 0}}
			procRegisterRawInput.Call(uintptr(unsafe.Pointer(&off[0])), uintptr(len(off)), unsafe.Sizeof(off[0]))
		}()
		ready <- nil
		var m winMsg
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	if err := <-ready; err != nil {
		<-done
		current.Store(nil)
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			procPostThreadMsg.Call(uintptr(tid), wmQuit, 0, 0)
			<-done
			current.Store(nil)
		})
	}, nil
}
