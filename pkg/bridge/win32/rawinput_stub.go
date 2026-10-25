//go:build !windows

package win32

import (
	"context"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// RecordInput captures human input through Windows Raw Input only.
func RecordInput(context.Context, string, uintptr, func(bridge.InputEvent)) error {
	return unavailable()
}
