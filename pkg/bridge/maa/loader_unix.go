//go:build !windows

package maa

import "github.com/ebitengine/purego"

type library struct{ handle uintptr }

func openNativeLibrary(path string) (*library, error) {
	h, e := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if e != nil {
		return nil, e
	}
	return &library{h}, nil
}
func (l *library) bind(name string, f any) error {
	p, e := purego.Dlsym(l.handle, name)
	if e != nil {
		return e
	}
	purego.RegisterFunc(f, p)
	return nil
}
func (l *library) close() error { return nil }
