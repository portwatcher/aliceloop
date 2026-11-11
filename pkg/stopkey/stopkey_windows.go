//go:build windows

package stopkey

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	procRegisterHotKey  = user32.NewProc("RegisterHotKey")
	procUnregisterHotKy = user32.NewProc("UnregisterHotKey")
	procGetMessage      = user32.NewProc("GetMessageW")
	procPostThreadMsg   = user32.NewProc("PostThreadMessageW")
)

const (
	modNoRepeat = 0x4000
	wmHotkey    = 0x0312
	wmQuit      = 0x0012
	hotkeyID    = 0x5A11
)

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// watch registers the hotkey, under each of its combos, on a thread of
// its own, whose message loop a thread hotkey (no window) is posted to,
// and calls pressed on each press. The key itself must register; a combo
// with further modifiers that another program (or Windows: Win+Pause)
// holds is left out. The release posts WM_QUIT to that thread and waits
// for it to unregister.
func watch(k Key, pressed func()) (func(), error) {
	ready := make(chan error, 1)
	done := make(chan struct{})
	var tid uint32
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid = windows.GetCurrentThreadId()
		for i, c := range k.combos() {
			id := uintptr(hotkeyID + i)
			if r, _, err := procRegisterHotKey.Call(0, id, uintptr(c.Modifiers|modNoRepeat), uintptr(c.VK)); r == 0 {
				if i == 0 {
					ready <- fmt.Errorf("RegisterHotKey: %w", err)
					return
				}
				continue
			}
			defer procUnregisterHotKy.Call(0, id)
		}
		ready <- nil
		var m msg
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			if m.message == wmHotkey && m.wParam >= hotkeyID && m.wParam < hotkeyID+32 {
				pressed()
			}
		}
	}()
	if err := <-ready; err != nil {
		<-done
		return func() {}, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			procPostThreadMsg.Call(uintptr(tid), wmQuit, 0, 0)
			<-done
		})
	}, nil
}

var procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

// asyncKey is GetAsyncKeyState: down now, and pressed since the last call.
func asyncKey(vk uint32) state {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return state{down: r&0x8000 != 0, pressed: r&1 != 0}
}

// pollState reads k's keys (each one, so that every "pressed since the
// last read" bit is consumed) and then whether its modifiers are down;
// further modifiers held do not matter.
func pollState(k Key) state {
	var s state
	for _, vk := range k.vks() {
		r := asyncKey(vk)
		s.down = s.down || r.down
		s.pressed = s.pressed || r.pressed
	}
	if !s.down && !s.pressed {
		return s
	}
	for _, m := range []struct {
		bit uint32
		vk  []uint32
	}{{ModControl, []uint32{0x11}}, {ModAlt, []uint32{0x12}}, {ModShift, []uint32{0x10}}, {ModWin, []uint32{0x5B, 0x5C}}} {
		if k.Modifiers&m.bit == 0 {
			continue
		}
		down := false
		for _, vk := range m.vk {
			down = down || asyncKey(vk).down
		}
		if !down {
			return state{}
		}
	}
	return s
}
