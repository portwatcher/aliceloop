// Package launch finds a recipe's game window and starts the game when no
// window is open: the window search by the manifest's window_title (and
// process_name), the start of the executable — as administrator when the
// manifest says the game is elevated — and the bounded wait until the
// window is there and its client area has the recipe's aspect ratio.
//
// The operating system is behind System, so the decisions are tested with
// a fake; Native is the real one (Windows only for the window search).
package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Window is a visible top-level window of the game.
type Window struct {
	Handle uintptr
	Title  string
	PID    uint32
	// Process is the executable's file name, empty when unreadable.
	Process   string
	Width     int
	Height    int
	Minimized bool
}

// System is what launching needs from the operating system.
type System interface {
	// Windows lists the visible windows whose title contains title.
	Windows(title string) ([]Window, error)
	// Start starts executable detached from this process, as administrator
	// when elevate is set, and returns its process id when known.
	Start(executable string, elevate bool) (uint32, error)
	// Elevated reports whether this process runs as administrator.
	Elevated() bool
}

// ErrUnsupported is returned where the platform has no window search.
var ErrUnsupported = errors.New("finding a game window is supported on Windows only")

// Spec is one game to attach to or start.
type Spec struct {
	// Executable is the game's path; empty attaches to a running game only.
	Executable  string
	WindowTitle string
	// ProcessName, when set, must own the window (a browser tab titled like
	// the game does not count).
	ProcessName string
	// Elevated is the manifest's game.elevated: the game is started as
	// administrator.
	Elevated bool
	// ClientSize is the recipe's client size: a window is ready once its
	// client area has that aspect ratio (a splash window has another).
	ClientSize []int
	// Timeout bounds the wait for a started game's window to be ready, or
	// for a found window to reach the aspect ratio (default 3 minutes).
	Timeout time.Duration
	Poll    time.Duration
	Log     func(format string, a ...any)
}

// Result is the window to drive.
type Result struct {
	Window   Window
	Launched bool
	PID      uint32
	// Deadline is when the launch budget ends; the start-screen check may
	// wait until then for a game still loading. Zero when attached.
	Deadline time.Time
}

// DefaultTimeout bounds a launch.
const DefaultTimeout = 3 * time.Minute

// Ensure attaches to the game's window, or starts the game and waits for
// its window to be ready.
func Ensure(ctx context.Context, sys System, s Spec) (Result, error) {
	if strings.TrimSpace(s.WindowTitle) == "" {
		return Result{}, errors.New("the recipe's game.window_title is empty")
	}
	timeout, poll := s.Timeout, s.Poll
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if poll <= 0 {
		poll = time.Second
	}
	deadline := time.Now().Add(timeout)
	w, found, others, err := s.find(sys)
	if err != nil {
		return Result{}, err
	}
	res := Result{}
	if !found {
		if s.Executable == "" {
			return Result{}, fmt.Errorf("no window titled %q is open%s, and no game path was given to start it", s.WindowTitle, others)
		}
		if err := checkExecutable(s.Executable); err != nil {
			return Result{}, err
		}
		if s.ProcessName != "" && !strings.EqualFold(filepath.Base(s.Executable), s.ProcessName) {
			s.logf("note: %s is not the manifest's process %s; waiting for a window of %s", filepath.Base(s.Executable), s.ProcessName, s.ProcessName)
		}
		elevate := s.Elevated && !sys.Elevated()
		if elevate {
			s.logf("starting %s as administrator: approve the Windows permission prompt (Windows declines a prompt nobody answers within about two minutes)", s.Executable)
		} else {
			s.logf("starting %s", s.Executable)
		}
		if res.PID, err = sys.Start(s.Executable, elevate); err != nil {
			return Result{}, err
		}
		res.Launched, res.Deadline = true, deadline
	} else if s.ready(w) {
		res.Window = w
		return res, nil
	}
	for {
		if found && s.ready(w) {
			res.Window = w
			if res.Launched {
				s.logf("window %q is ready (%dx%d)", w.Title, w.Width, w.Height)
			}
			return res, nil
		}
		if !time.Now().Before(deadline) {
			if found {
				return Result{}, fmt.Errorf("window %q has a %dx%d client area, not the recipe's %s aspect ratio, after %s", w.Title, w.Width, w.Height, sizeText(s.ClientSize), timeout)
			}
			return Result{}, fmt.Errorf("no window titled %q appeared within %s of starting %s%s", s.WindowTitle, timeout, s.Executable, others)
		}
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(poll):
		}
		if w, found, others, err = s.find(sys); err != nil {
			return Result{}, err
		}
	}
}

// find picks the first window whose title matches and whose process is the
// manifest's. others names the windows whose process is another.
func (s Spec) find(sys System) (Window, bool, string, error) {
	ws, err := sys.Windows(s.WindowTitle)
	if err != nil {
		return Window{}, false, "", err
	}
	var others []string
	for _, w := range ws {
		if s.ProcessName == "" || w.Process == "" || strings.EqualFold(w.Process, s.ProcessName) {
			return w, true, "", nil
		}
		others = append(others, fmt.Sprintf("%q of %s", w.Title, w.Process))
	}
	if len(others) == 0 {
		return Window{}, false, "", nil
	}
	return Window{}, false, fmt.Sprintf(" (not %s's: %s)", s.ProcessName, strings.Join(others, ", ")), nil
}

// ready: a minimized window counts (the driver restores it and the session's
// first capture checks its size); otherwise the client area must have the
// recipe's aspect ratio within 1%.
func (s Spec) ready(w Window) bool {
	if w.Minimized {
		return true
	}
	if w.Width <= 0 || w.Height <= 0 {
		return false
	}
	if len(s.ClientSize) != 2 || s.ClientSize[0] <= 0 || s.ClientSize[1] <= 0 {
		return true
	}
	got := float64(w.Width) / float64(w.Height)
	want := float64(s.ClientSize[0]) / float64(s.ClientSize[1])
	return got/want > 0.99 && got/want < 1.01
}

func (s Spec) logf(format string, a ...any) {
	if s.Log != nil {
		s.Log(format, a...)
	}
}

func checkExecutable(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("game executable: %w", err)
	}
	if st.IsDir() {
		return fmt.Errorf("game executable %s is a directory", path)
	}
	return nil
}

func sizeText(size []int) string {
	if len(size) != 2 {
		return "(any)"
	}
	return fmt.Sprintf("%dx%d", size[0], size[1])
}
