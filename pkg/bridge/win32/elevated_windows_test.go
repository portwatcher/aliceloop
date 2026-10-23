//go:build windows

package win32

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestControllerPipeVerifiesKernelPeerIdentities(t *testing.T) {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	path := controllerPipePrefix + hex.EncodeToString(random[:])
	listener, err := winio.ListenPipe(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		connection, err := winio.DialPipeContext(ctx, path)
		if err == nil {
			defer connection.Close()
			var pid uint32
			pid, err = pipeProcess(connection, true)
			if err == nil && pid != uint32(os.Getpid()) {
				err = os.ErrPermission
			}
		}
		result <- err
	}()
	connection, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	pid, err := pipeProcess(connection, false)
	if err != nil || pid != uint32(os.Getpid()) {
		t.Fatalf("client pid=%d: %v", pid, err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := sameExecutable(windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	if level, err := integrity(windows.GetCurrentProcessToken()); err != nil || level == 0 {
		t.Fatalf("integrity=%d: %v", level, err)
	}
}

func TestControllerHelperRejectsInvalidInvocation(t *testing.T) {
	for _, args := range [][]string{nil, {"not-a-pipe", "1", "2", "3"}, {controllerPipePrefix + "invalid", "1", "2", "3"}} {
		if err := RunElevatedHelper(context.Background(), args); err == nil {
			t.Fatal("invalid helper invocation accepted")
		}
	}
}

func TestPermissionDeclineAndStopDoNotRetryElevation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("AliceLoop UAC test")
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	declined := errors.New("permission declined")
	attempts := 0
	_, err = connectElevatedUsing(context.Background(), hwnd, func([]string) (windows.Handle, error) {
		attempts++
		return 0, declined
	})
	if !errors.Is(err, declined) || attempts != 1 {
		t.Fatalf("decline result=%v attempts=%d", err, attempts)
	}
	ctx, cancel := context.WithCancel(context.Background())
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := connectElevatedUsing(ctx, hwnd, func([]string) (windows.Handle, error) {
			close(entered)
			<-release
			return 0, declined
		})
		finished <- err
	}()
	defer close(release)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("elevation request did not start")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Stop result=%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stop waited for UAC instead of cancelling the run")
	}
}
