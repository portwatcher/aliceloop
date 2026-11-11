package recipe

import (
	"fmt"
	"slices"

	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
)

// checkKeys looks every key name a custom action presses up in the key
// table of the recipe's platform, the one the session's driver resolves
// names with: a typo fails the check, not the run halfway through a leg
// or a fight.
func (b Recipe) checkKeys(what string, keys []string) error {
	lookup, platform := win32.KeyCode, PlatformWindows
	if b.Game.Platform == PlatformAndroid {
		lookup, platform = adb.KeyCode, PlatformAndroid
	}
	for _, k := range keys {
		if _, err := lookup(k); err != nil {
			return fmt.Errorf("%s key %q is not a %s key name: %w", what, k, platform, err)
		}
	}
	return nil
}

// markerRecognitions are the recognition types whose boxes can be a
// hud_marker's candidates: each finds things where they are on the frame.
// The others give one box for the whole frame or for a combination.
var markerRecognitions = []string{TemplateMatch, FeatureMatch, ColorMatch, OCR}

// checkMarkerNode refuses a marker node whose recognition cannot say where
// on the frame the marker is.
func (b Recipe) checkMarkerNode(name string) error {
	for _, n := range b.Nodes {
		if n.Name == name && !slices.Contains(markerRecognitions, n.Recognition.Type) {
			return fmt.Errorf("navigate marker node %s is a %s recognition, which gives no box of its own for the marker: use one of %v", name, n.Recognition.Type, markerRecognitions)
		}
	}
	return nil
}
