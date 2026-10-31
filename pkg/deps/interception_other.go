//go:build !windows

package deps

import (
	"context"
	"fmt"
)

type nativeInputSystem struct{}

func (nativeInputSystem) probe(context.Context) (inputProbe, error) {
	return inputProbe{}, fmt.Errorf("Interception requires Windows")
}
func (nativeInputSystem) install(context.Context, string) error {
	return fmt.Errorf("Interception requires Windows")
}
