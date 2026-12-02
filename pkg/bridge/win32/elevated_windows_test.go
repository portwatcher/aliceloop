//go:build windows

package win32

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	// Each end stays open until release: a client that disconnects before the
	// server connects its instance makes Accept wait for another client forever.
	release := make(chan struct{})
	var peers sync.WaitGroup
	defer func() {
		cancel()
		close(release)
		listener.Close()
		peers.Wait()
	}()
	client, server := make(chan error, 1), make(chan error, 1)
	peers.Add(2)
	go func(result chan<- error) {
		defer peers.Done()
		connection, err := winio.DialPipeContext(ctx, path)
		if err != nil {
			result <- fmt.Errorf("dial: %w", err)
			return
		}
		defer connection.Close()
		pid, err := pipeProcess(connection, true)
		if err == nil && pid != uint32(os.Getpid()) {
			err = fmt.Errorf("server pid=%d: %w", pid, os.ErrPermission)
		}
		result <- err
		<-release
	}(client)
	go func(result chan<- error) {
		defer peers.Done()
		connection, err := listener.Accept()
		if err != nil {
			result <- fmt.Errorf("accept: %w", err)
			return
		}
		defer connection.Close()
		pid, err := pipeProcess(connection, false)
		if err == nil && pid != uint32(os.Getpid()) {
			err = fmt.Errorf("client pid=%d: %w", pid, os.ErrPermission)
		}
		result <- err
		<-release
	}(server)
	timeout := time.After(10 * time.Second)
	for client != nil || server != nil {
		select {
		case err := <-client:
			if err != nil {
				t.Fatalf("client: %v", err)
			}
			client = nil
		case err := <-server:
			if err != nil {
				t.Fatalf("server: %v", err)
			}
			server = nil
		case <-timeout:
			t.Fatalf("pipe identity exchange timed out: client pending=%t server pending=%t", client != nil, server != nil)
		}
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
	}, nil)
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
		}, nil)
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
