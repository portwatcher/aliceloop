//go:build windows

package maa

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

type library struct{ dll *syscall.LazyDLL }

func openNativeLibrary(path string) (*library, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name, err := syscall.UTF16PtrFromString(absolute)
	if err != nil {
		return nil, err
	}
	// Include the release's own bin directory when resolving its dependent DLLs,
	// without changing the process-wide DLL search path.
	handle, _, loadErr := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW").Call(uintptr(unsafe.Pointer(name)), 0, 8)
	if handle == 0 {
		return nil, fmt.Errorf("load MaaFramework: %w", loadErr)
	}
	dll := syscall.NewLazyDLL(absolute)
	err = dll.Load()
	syscall.FreeLibrary(syscall.Handle(handle))
	if err != nil {
		return nil, err
	}
	return &library{dll}, nil
}
func (l *library) bind(name string, f any) error {
	p := l.dll.NewProc(name)
	if e := p.Find(); e != nil {
		return e
	}
	purego.RegisterFunc(f, p.Addr())
	return nil
}

// LazyDLL owns its module for process lifetime; do not free it behind LazyProc caches.
func (l *library) close() error { return nil }
