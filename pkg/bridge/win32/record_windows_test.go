//go:build windows

package win32

import (
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func TestRawRecorderExcludesOtherApplicationsAfterFocusLoss(t *testing.T) {
	// Replace only the foreground query; never focus or type into an app.
	focused := true
	var events []bridge.InputEvent
	r := rawRecorder{
		pressed: map[string]bool{}, foreground: func() bool { return focused },
		emit: func(event bridge.InputEvent) { events = append(events, event) },
	}
	if !r.acceptInput(0) {
		t.Fatal("target input excluded")
	}
	r.key("W", true, 0)
	focused = false
	if r.acceptInput(time.Second) {
		t.Fatal("input to another app accepted")
	}
	// The native packet handler drops the other app's key/mouse event here.
	if r.acceptInput(2 * time.Second) {
		t.Fatal("background input accepted")
	}
	focused = true
	if !r.acceptInput(3 * time.Second) {
		t.Fatal("target input not resumed")
	}
	r.key("W", false, 3*time.Second) // unmatched release is suppressed
	want := []bridge.InputEvent{{Kind: "down", Key: "W"}, {At: time.Second, Kind: "up", Key: "W"}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events=%+v", events)
	}
}
