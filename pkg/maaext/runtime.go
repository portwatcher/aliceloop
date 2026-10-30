// Package maaext runs AliceLoop as an extension of MaaFramework: Maa's
// Tasker executes the per-game pipeline, and AliceLoop supplies the custom
// recognitions, custom actions and controllers Maa lacks.
//
// Everything here goes through the official Go binding
// (github.com/MaaXYZ/maa-framework-go), which loads the native libraries at
// runtime with purego. Importing this package loads nothing: Load must
// succeed before a Session can be opened or a component registered, so
// CGO-free builds and tests work on machines without Maa.
package maaext

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

// ErrUnavailable reports that the MaaFramework runtime is not installed or
// cannot be loaded. Callers fall back or skip; nothing is registered.
var ErrUnavailable = errors.New("MaaFramework runtime unavailable")

// Runtime locates an installed official release. RuntimeDir defaults to
// ~/.aliceloop/runtime (where `aliceloop runtime install` writes);
// LibraryPath, like ALICELOOP_MAA_LIB_PATH, may name the library or its
// directory. ResourcePath, like ALICELOOP_MAA_RESOURCE_PATH, names the OCR
// model directory and defaults to RuntimeDir/resource.
type Runtime struct {
	RuntimeDir, LibraryPath, ResourcePath string
	// LogDir receives Maa's own log (maa.log) and, with SaveDraw, its
	// recognition drawings. Empty leaves Maa's default.
	LogDir   string
	SaveDraw bool
}

var loaded struct {
	sync.Mutex
	dir string
}

// DefaultRuntime reads the same locations and environment overrides as
// `aliceloop doctor`.
func DefaultRuntime() Runtime {
	r := Runtime{RuntimeDir: os.Getenv("ALICELOOP_RUNTIME_DIR"), LibraryPath: os.Getenv("ALICELOOP_MAA_LIB_PATH"), ResourcePath: os.Getenv("ALICELOOP_MAA_RESOURCE_PATH")}
	if r.RuntimeDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			r.RuntimeDir = filepath.Join(home, ".aliceloop", "runtime")
		}
	}
	return r
}

// Library returns the native library directory Load would use.
func (r Runtime) Library() (string, error) {
	path, err := FindLibrary(r.RuntimeDir, r.LibraryPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return filepath.Dir(path), nil
}

// Resource returns the OCR model directory directory, or "" when absent.
func (r Runtime) Resource() string {
	return FindResource(r.RuntimeDir, r.ResourcePath)
}

// Load initializes the binding once per process. A second call with another
// library directory is refused instead of silently using the first one.
//
// On Windows the binding calls SetDllDirectoryW with the library directory;
// that search path is process-wide and is not restored on Release.
func (r Runtime) Load() error {
	dir, err := r.Library()
	if err != nil {
		return err
	}
	loaded.Lock()
	defer loaded.Unlock()
	if loaded.dir != "" {
		if !sameDir(loaded.dir, dir) {
			return fmt.Errorf("MaaFramework already loaded from %s", loaded.dir)
		}
		return r.applyLogging()
	}
	opts := []maa.InitOption{maa.WithLibDir(dir), maa.WithStdoutLevel(maa.LoggingLevelOff)}
	if err := maa.Init(opts...); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	loaded.dir = dir
	if r.LogDir == "" {
		// Maa writes no log until it is given a directory; without
		// one, a cook's workbench, which names none before its first
		// run_entry, would leave nothing to read after a hang.
		if err := releaseLogDir(); err != nil {
			return err
		}
	}
	return r.applyLogging()
}

func (r Runtime) applyLogging() error {
	if r.LogDir != "" {
		if err := os.MkdirAll(r.LogDir, 0o700); err != nil {
			return err
		}
		if err := maa.SetLogDir(r.LogDir); err != nil {
			return err
		}
	}
	return maa.SetSaveDraw(r.SaveDraw)
}

// IdleLogDir receives Maa's log between runs, and from the start when the
// first Load names no LogDir.
func IdleLogDir() string { return filepath.Join(os.TempDir(), "aliceloop-maa-log") }

func releaseLogDir() error {
	if err := os.MkdirAll(IdleLogDir(), 0o700); err != nil {
		return err
	}
	return maa.SetLogDir(IdleLogDir())
}

// Version is the loaded MaaFramework version.
func Version() string {
	loaded.Lock()
	defer loaded.Unlock()
	if loaded.dir == "" {
		return ""
	}
	return maa.Version()
}

func sameDir(a, b string) bool {
	a, errA := filepath.Abs(a)
	b, errB := filepath.Abs(b)
	return errA == nil && errB == nil && filepath.Clean(a) == filepath.Clean(b)
}
