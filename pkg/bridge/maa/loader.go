package maa

import (
	"path/filepath"
	"sync"
)

var libraryCache = struct {
	sync.Mutex
	handles map[string]*library
}{handles: map[string]*library{}}

// Maa's OpenCV/ONNX dependencies retain process-global workers and TLS destructors.
// Cache one native module per path for the process lifetime; unloading after an OCR
// session can invalidate those workers even after all controller objects are destroyed.
func openLibrary(path string) (*library, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	libraryCache.Lock()
	defer libraryCache.Unlock()
	if l := libraryCache.handles[absolute]; l != nil {
		return l, nil
	}
	l, e := openNativeLibrary(absolute)
	if e != nil {
		return nil, e
	}
	libraryCache.handles[absolute] = l
	return l, nil
}
