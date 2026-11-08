//go:build !windows

package record

func listen(func(Input)) (func(), error) { return nil, ErrUnsupported }
