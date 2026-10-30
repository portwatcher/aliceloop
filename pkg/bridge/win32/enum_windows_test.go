//go:build windows

package win32

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// hungWindow creates a 1x1 visible window far off screen, owned by a
// thread of this process that never pumps messages: a message sent to it
// waits for good, as one sent to a busy desktop window of the console
// would. The thread exits when the test ends.
func hungWindow(t *testing.T, title string) {
	t.Helper()
	created, done := make(chan error, 1), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		class, _ := syscall.UTF16PtrFromString("STATIC")
		name, _ := syscall.UTF16PtrFromString(title)
		const wsPopup, wsVisible, wsExToolWindow = 0x80000000, 0x10000000, 0x80
		hwnd, _, err := user.NewProc("CreateWindowExW").Call(wsExToolWindow, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)),
			wsPopup|wsVisible, uintptr(^uint32(32000-1)), uintptr(^uint32(32000-1)), 1, 1, 0, 0, 0, 0)
		if hwnd == 0 {
			created <- fmt.Errorf("CreateWindowExW: %v", err)
			return
		}
		created <- nil
		<-done
		user.NewProc("DestroyWindow").Call(hwnd)
	}()
	if err := <-created; err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { close(done) })
}

func TestWindowSearchDoesNotMessageAHungWindowOfThisProcess(t *testing.T) {
	title := fmt.Sprintf("AliceLoop hung probe %d", os.Getpid())
	hungWindow(t, title)
	needle := strings.ToLower(title[9:])
	type found struct {
		h   uintptr
		ws  []WindowInfo
		err error
	}
	ch := make(chan found, 1)
	go func() {
		h, err := FindWindow(needle)
		ws, _ := ListWindows(needle)
		ch <- found{h, ws, err}
	}()
	select {
	case got := <-ch:
		if got.err != nil || got.h == 0 || len(got.ws) != 1 || got.ws[0].Title != title {
			t.Fatalf("found %#x %v %+v", got.h, got.err, got.ws)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the window search waits on the hung window")
	}
}

// Go's syscall.NewCallback slots are never freed (about 2000 per process),
// so searches must share one callback.
func TestWindowSearchesShareOneCallback(t *testing.T) {
	if testing.Short() {
		t.Skip("2100 window enumerations")
	}
	for i := 0; i < 2100; i++ {
		if _, err := ListWindows("aliceloop no such window"); err != nil {
			t.Fatal(err)
		}
	}
}
