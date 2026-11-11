//go:build windows

package win32

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/portwatcher/aliceloop/pkg/stopkey"
)

const controllerPipePrefix = `\\.\pipe\aliceloop-controller-`

func pipeProcess(connection net.Conn, server bool) (uint32, error) {
	fd, ok := connection.(interface{ Fd() uintptr })
	if !ok {
		return 0, fmt.Errorf("Windows pipe does not expose its process identity")
	}
	var pid uint32
	var err error
	if server {
		err = windows.GetNamedPipeServerProcessId(windows.Handle(fd.Fd()), &pid)
	} else {
		err = windows.GetNamedPipeClientProcessId(windows.Handle(fd.Fd()), &pid)
	}
	return pid, err
}

// connectElevated starts the elevated helper. onStop is wired before the
// ready handshake, so a stop the helper saw while it started (its first
// response is flagged) reaches the run at once.
func connectElevated(ctx context.Context, hwnd uintptr, stop stopkey.Key, onStop func()) (*elevatedController, error) {
	spec := "off"
	if !stop.Off() {
		spec = stop.Name
		// Read the key once here, so that the helper's first read of
		// "pressed since the last read" starts from now (best effort: see
		// docs/windows-input.md).
		stopkey.Prime(stop)
	}
	return connectElevatedUsing(ctx, hwnd, launchElevated, onStop, spec)
}

// extra are further helper arguments: the stop key's spec.
func connectElevatedUsing(ctx context.Context, hwnd uintptr, launch func([]string) (windows.Handle, error), onStop func(), extra ...string) (*elevatedController, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	targetPID, err := windowProcess(hwnd)
	if err != nil {
		return nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	var random [24]byte
	if _, err = rand.Read(random[:]); err != nil {
		return nil, err
	}
	path := controllerPipePrefix + hex.EncodeToString(random[:])
	// Restrict the local-only pipe to this user, administrators, and SYSTEM.
	// Verify both peer PIDs as well: pipe names are not authentication secrets.
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;BA)(A;;GA;;;SY)",
		InputBufferSize:    65536, OutputBufferSize: 65536,
	})
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	type launchResult struct {
		process windows.Handle
		err     error
	}
	launched := make(chan launchResult, 1)
	go func() {
		p, e := launch(append([]string{"--internal-win32-helper", path, strconv.Itoa(os.Getpid()), strconv.FormatUint(uint64(hwnd), 10), strconv.FormatUint(uint64(targetPID), 10)}, extra...))
		launched <- launchResult{p, e}
	}()
	var process windows.Handle
	select {
	case <-ctx.Done():
		// UAC belongs to Windows and cannot be dismissed programmatically. If
		// approval arrives after Stop, the closed pipe prevents any input.
		go func() {
			r := <-launched
			if r.process != 0 {
				reapController(r.process)
			}
		}()
		return nil, ctx.Err()
	case result := <-launched:
		if result.err != nil {
			return nil, result.err
		}
		process = result.process
	}
	defer func() {
		if process != 0 {
			reapController(process)
		}
	}()
	childPID, err := windows.GetProcessId(process)
	if err != nil {
		return nil, err
	}
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	stop := context.AfterFunc(startup, func() { listener.Close() })
	defer stop()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if startup.Err() != nil {
				return nil, startup.Err()
			}
			return nil, err
		}
		peer, err := pipeProcess(connection, false)
		if err != nil || peer != childPID {
			connection.Close()
			continue
		}
		controller := &elevatedController{connection: connection, onStop: onStop, orphanRelease: releaseThroughInterception}
		if err = controller.Connect(startup); err != nil {
			controller.Close()
			return nil, err
		}
		owned := process
		controller.reap = func() bool { return reapController(owned) }
		watchHelperExit(owned, controller)
		process = 0
		return controller, nil
	}
}

func sameExecutable(process windows.Handle) error {
	path := make([]uint16, 32768)
	length := uint32(len(path))
	if err := windows.QueryFullProcessImageName(process, 0, &path[0], &length); err != nil {
		return err
	}
	parent, err := os.Stat(windows.UTF16ToString(path[:length]))
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	current, err := os.Stat(exe)
	if err != nil {
		return err
	}
	if !os.SameFile(parent, current) {
		return fmt.Errorf("controller parent is not this AliceLoop executable")
	}
	return nil
}

// RunElevatedHelper is an internal entry point for the same executable. The
// privileged worker is bound to one parent process and one target window/PID.
func RunElevatedHelper(ctx context.Context, args []string) error {
	if (len(args) != 4 && len(args) != 5) || !strings.HasPrefix(args[0], controllerPipePrefix) {
		return fmt.Errorf("invalid Windows controller startup")
	}
	name := strings.TrimPrefix(args[0], controllerPipePrefix)
	if b, err := hex.DecodeString(name); err != nil || len(b) != 24 {
		return fmt.Errorf("invalid Windows controller pipe")
	}
	parentID, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil || parentID == 0 || parentID == uint64(os.Getpid()) {
		return fmt.Errorf("invalid controller parent")
	}
	hwnd, err := strconv.ParseUint(args[2], 10, strconv.IntSize)
	if err != nil || hwnd == 0 {
		return fmt.Errorf("invalid target window")
	}
	targetID, err := strconv.ParseUint(args[3], 10, 32)
	if err != nil || targetID == 0 {
		return fmt.Errorf("invalid target process")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return fmt.Errorf("Windows controller requires approved administrator permission")
	}
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(parentID))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	if err = sameExecutable(parent); err != nil {
		return err
	}
	target, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(targetID))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(target)
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	connection, err := winio.DialPipeContext(startup, args[0])
	if err != nil {
		return err
	}
	defer connection.Close()
	peer, err := pipeProcess(connection, true)
	if err != nil || peer != uint32(parentID) {
		return fmt.Errorf("Windows controller parent identity mismatch")
	}
	validate := func() error {
		state, err := windows.WaitForSingleObject(parent, 0)
		if err != nil || state != uint32(windows.WAIT_TIMEOUT) {
			return fmt.Errorf("Windows controller parent exited")
		}
		state, err = windows.WaitForSingleObject(target, 0)
		if err != nil || state != uint32(windows.WAIT_TIMEOUT) {
			return fmt.Errorf("target process exited; start a new run")
		}
		pid, err := windowProcess(uintptr(hwnd))
		if err != nil {
			return err
		}
		if pid != uint32(targetID) {
			return fmt.Errorf("target window changed; start a new run")
		}
		return nil
	}
	input, inputErr := openInterception()
	driver := &Driver{hwnd: uintptr(hwnd), input: input, inputErr: inputErr}
	// A panic on this goroutine (the session's loop) runs the session's
	// own releases while it unwinds; this is the last resort after them:
	// Interception's own record of every key and button it pressed down.
	// A panic in an operation is recovered where it runs (recoveredOperation).
	defer func() {
		if p := recover(); p != nil {
			if input != nil {
				_ = input.Close()
			}
			panic(p)
		}
	}()
	// The stop key, which this elevated process receives while the game is
	// in the foreground. It is polled, not registered: the run's own
	// process may hold the hotkey (for an unelevated game), and a hotkey
	// registers once system-wide.
	if len(args) == 5 {
		if key, err := stopkey.Parse(args[4]); err == nil && !key.Off() {
			stop := make(chan struct{})
			pctx, cancelPoll := context.WithCancel(ctx)
			defer cancelPoll()
			go stopkey.Poll(pctx, key, func() { close(stop) })
			driver.stopSignal = stop
		}
	}
	return serveController(ctx, connection, driver, validate)
}
