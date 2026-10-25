package win32

import (
	"sort"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Losing focus ends any recorded holds and suppresses input to other apps.
// Releasing without pointer coordinates keeps a click's original target pixel.
func releaseRecordedKeys(pressed map[string]bool, at time.Duration, emit func(bridge.InputEvent)) {
	keys := make([]string, 0, len(pressed))
	for key, down := range pressed {
		if down {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		pressed[key] = false
		emit(bridge.InputEvent{At: at, Kind: "up", Key: key})
	}
}
