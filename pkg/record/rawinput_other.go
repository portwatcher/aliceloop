//go:build !windows

package record

func listen(func(Input)) (func(), error) { return nil, ErrUnsupported }

// keysDown has no key state to read off Windows (nor any raw input).
func keysDown() []Input { return nil }
