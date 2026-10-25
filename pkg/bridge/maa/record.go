package maa

import (
	"context"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// RecordInput shares the connected Windows controller, including its approved
// elevated helper. OCR remains in this process and recording never actuates.
func (d *Driver) RecordInput(ctx context.Context, stopKey string, emit func(bridge.InputEvent)) error {
	if d.fallback {
		if recorder, ok := d.Fallback.(bridge.InputRecorder); ok {
			return recorder.RecordInput(ctx, stopKey, emit)
		}
	}
	if d.camera != nil {
		return d.camera.RecordInput(ctx, stopKey, emit)
	}
	return fmt.Errorf("input recording requires a connected Windows target")
}
