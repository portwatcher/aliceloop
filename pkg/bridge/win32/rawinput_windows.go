//go:build windows

package win32

import (
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Raw Input delivers keyboard and relative mouse motion even while a game has
// captured and hidden the cursor, which is exactly when GetCursorPos deltas
// become meaningless. A message-only window receives WM_INPUT in the
// background; the capture never injects or blocks input.
const (
	wmDestroy          = 0x0002
	wmClose            = 0x0010
	wmInput            = 0x00FF
	ridInput           = 0x10000003
	ridevInputSink     = 0x00000100
	ridevRemove        = 0x00000001
	rimTypeMouse       = 0
	rimTypeKeyboard    = 1
	riKeyBreak         = 0x0001
	riMouseWheel       = 0x0400
	mouseMoveAbsolute  = 0x0001
	rawInputHeaderSize = 24
	hwndMessage        = ^uintptr(2)
	errClassExists     = 1410
)

type rawInputDevice struct {
	UsagePage, Usage uint16
	Flags            uint32
	Target           uintptr
}

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type windowMessage struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type rawRecorder struct {
	start      time.Time
	stopVK     int
	pressed    map[string]bool
	emit       func(bridge.InputEvent)
	hwnd       uintptr
	target     uintptr
	wheel      wheelNotches
	foreground func() bool
}

// cursorInfo is CURSORINFO; flags bit 0 is CURSOR_SHOWING.
type cursorInfo struct {
	Size   uint32
	Flags  uint32
	Cursor uintptr
	Pt     point
}

// pointer reports whether the cursor is visible and, if so, where it is in
// the target window's client area. A game that captured the mouse hides the
// cursor, so its clicks are combat or camera input rather than menu taps.
func (r *rawRecorder) pointer() (x, y int, visible bool) {
	if r.target == 0 {
		return 0, 0, false
	}
	info := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if ok, _, _ := user.NewProc("GetCursorInfo").Call(uintptr(unsafe.Pointer(&info))); ok == 0 || info.Flags&1 == 0 {
		return 0, 0, false
	}
	pt := info.Pt
	if ok, _, _ := user.NewProc("ScreenToClient").Call(r.target, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

var (
	recorderMu     sync.Mutex
	activeRecorder *rawRecorder
	rawProcOnce    sync.Once
	rawProc        uintptr
	rawKernel      = syscall.NewLazyDLL("kernel32.dll")
)

func rawWindowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmInput:
		recorderMu.Lock()
		rec := activeRecorder
		recorderMu.Unlock()
		if rec != nil {
			rec.handle(lparam)
		}
		return 0
	case wmClose:
		user.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case wmDestroy:
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	ret, _, _ := user.NewProc("DefWindowProcW").Call(hwnd, msg, wparam, lparam)
	return ret
}

func (r *rawRecorder) key(name string, down bool, at time.Duration) {
	if down == r.pressed[name] {
		return // key autorepeat or an unmatched release
	}
	r.pressed[name] = down
	kind := "up"
	if down {
		kind = "down"
	}
	ev := bridge.InputEvent{At: at, Kind: kind, Key: name}
	if IsMouseButtonName(name) {
		ev.X, ev.Y, ev.Pointer = r.pointer()
	}
	r.emit(ev)
}

// IsMouseButtonName reports whether a recipe key name is a mouse button.
func IsMouseButtonName(name string) bool {
	switch name {
	case "LMB", "RMB", "MMB":
		return true
	}
	return false
}

func (r *rawRecorder) handle(handle uintptr) {
	var size uint32
	user.NewProc("GetRawInputData").Call(handle, ridInput, 0, uintptr(unsafe.Pointer(&size)), rawInputHeaderSize)
	if size < rawInputHeaderSize+16 || size > 4096 {
		return
	}
	buf := make([]byte, size)
	n, _, _ := user.NewProc("GetRawInputData").Call(handle, ridInput, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), rawInputHeaderSize)
	if n == ^uintptr(0) || n < rawInputHeaderSize+16 {
		return
	}
	at := time.Since(r.start)
	data := buf[rawInputHeaderSize:]
	switch binary.LittleEndian.Uint32(buf[0:4]) {
	case rimTypeKeyboard:
		flags := binary.LittleEndian.Uint16(data[2:4])
		vk := int(binary.LittleEndian.Uint16(data[6:8]))
		down := flags&riKeyBreak == 0
		if vk == r.stopVK {
			if down {
				user.NewProc("PostMessageW").Call(r.hwnd, wmClose, 0, 0)
			}
			return
		}
		if !r.acceptInput(at) {
			return
		}
		if name, ok := KeyName(vk); ok {
			r.key(name, down, at)
		}
	case rimTypeMouse:
		if !r.acceptInput(at) {
			return
		}
		if len(data) < 20 {
			return
		}
		mflags := binary.LittleEndian.Uint16(data[0:2])
		buttons := binary.LittleEndian.Uint16(data[4:6])
		wheel := int16(binary.LittleEndian.Uint16(data[6:8]))
		dx := int(int32(binary.LittleEndian.Uint32(data[12:16])))
		dy := int(int32(binary.LittleEndian.Uint32(data[16:20])))
		if mflags&mouseMoveAbsolute == 0 && (dx != 0 || dy != 0) {
			ev := bridge.InputEvent{At: at, Kind: "move", DX: dx, DY: dy}
			ev.X, ev.Y, ev.Pointer = r.pointer()
			r.emit(ev)
		}
		for _, b := range []struct {
			down, up uint16
			name     string
		}{{0x0001, 0x0002, "LMB"}, {0x0004, 0x0008, "RMB"}, {0x0010, 0x0020, "MMB"}} {
			if buttons&b.down != 0 {
				r.key(b.name, true, at)
			}
			if buttons&b.up != 0 {
				r.key(b.name, false, at)
			}
		}
		if buttons&riMouseWheel != 0 {
			if notches := r.wheel.add(wheel); notches != 0 {
				ev := bridge.InputEvent{At: at, Kind: "wheel", DY: notches}
				ev.X, ev.Y, ev.Pointer = r.pointer()
				r.emit(ev)
			}
		}
	}
}

func (r *rawRecorder) acceptInput(at time.Duration) bool {
	if r.foreground() {
		return true
	}
	releaseRecordedKeys(r.pressed, at, r.emit)
	return false
}

// RecordInput captures the target's foreground keyboard and mouse input until stopKey is
// pressed, ctx ends, or the window loop fails. Events arrive on the calling
// goroutine in time order. target is the window whose client area positions
// pointer events; zero records no positions. Only one recording may run per
// process.
func RecordInput(ctx context.Context, stopKey string, target uintptr, emit func(bridge.InputEvent)) error {
	stopVK, err := KeyCode(stopKey)
	if err != nil {
		return err
	}
	started := time.Now()
	rec := &rawRecorder{
		stopVK: stopVK, pressed: map[string]bool{}, emit: emit, target: target, start: started,
		foreground: func() bool { return target == 0 || inputWindowForeground(target) },
	}
	recorderMu.Lock()
	if activeRecorder != nil {
		recorderMu.Unlock()
		return fmt.Errorf("an input recording is already running")
	}
	activeRecorder = rec
	recorderMu.Unlock()
	defer func() {
		recorderMu.Lock()
		activeRecorder = nil
		recorderMu.Unlock()
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	rawProcOnce.Do(func() { rawProc = syscall.NewCallback(rawWindowProc) })
	className, _ := syscall.UTF16PtrFromString("AliceLoopRawInput")
	instance, _, _ := rawKernel.NewProc("GetModuleHandleW").Call(0)
	class := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: rawProc, Instance: instance, ClassName: className}
	if atom, _, e := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		if errno, ok := e.(syscall.Errno); !ok || errno != errClassExists {
			return fmt.Errorf("RegisterClassExW: %w", e)
		}
	}
	hwnd, _, e := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, hwndMessage, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", e)
	}
	rec.hwnd = hwnd
	devices := []rawInputDevice{{UsagePage: 1, Usage: 6, Flags: ridevInputSink, Target: hwnd}, {UsagePage: 1, Usage: 2, Flags: ridevInputSink, Target: hwnd}}
	if ok, _, e := user.NewProc("RegisterRawInputDevices").Call(uintptr(unsafe.Pointer(&devices[0])), uintptr(len(devices)), unsafe.Sizeof(devices[0])); ok == 0 {
		user.NewProc("DestroyWindow").Call(hwnd)
		return fmt.Errorf("RegisterRawInputDevices: %w", e)
	}
	defer func() {
		remove := []rawInputDevice{{UsagePage: 1, Usage: 6, Flags: ridevRemove}, {UsagePage: 1, Usage: 2, Flags: ridevRemove}}
		user.NewProc("RegisterRawInputDevices").Call(uintptr(unsafe.Pointer(&remove[0])), uintptr(len(remove)), unsafe.Sizeof(remove[0]))
	}()
	defer func() { releaseRecordedKeys(rec.pressed, time.Since(started), rec.emit) }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			user.NewProc("PostMessageW").Call(hwnd, wmClose, 0, 0)
		case <-done:
		}
	}()
	var m windowMessage
	for {
		ret, _, e := user.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if ret == 0 {
			break
		}
		if ret == ^uintptr(0) {
			return fmt.Errorf("GetMessageW: %w", e)
		}
		user.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	return ctx.Err()
}
