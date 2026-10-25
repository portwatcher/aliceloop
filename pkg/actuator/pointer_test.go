package actuator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestCompileInputsKeepsPointerClicksAsPositions(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	events := []bridge.InputEvent{
		// A menu click: visible cursor, no travel.
		{At: ms(0), Kind: "down", Key: "LMB", Pointer: true, X: 640, Y: 360},
		{At: ms(90), Kind: "up", Key: "LMB", Pointer: true, X: 642, Y: 361},
		// Cursor travel in a menu is not camera input.
		{At: ms(200), Kind: "move", DX: 30, DY: 0, Pointer: true, X: 700, Y: 360},
		// A drag: travel beyond DragMin becomes a swipe.
		{At: ms(500), Kind: "down", Key: "LMB", Pointer: true, X: 200, Y: 400},
		{At: ms(900), Kind: "up", Key: "LMB", Pointer: true, X: 260, Y: 402},
		// A wheel run with the cursor over a list keeps its position.
		{At: ms(1000), Kind: "wheel", DY: 1, Pointer: true, X: 300, Y: 300},
		{At: ms(1100), Kind: "wheel", DY: 1, Pointer: true, X: 300, Y: 300},
		// A right click in a menu has no positioned primitive; it stays a button.
		{At: ms(1500), Kind: "down", Key: "RMB", Pointer: true, X: 50, Y: 50},
		{At: ms(1600), Kind: "up", Key: "RMB", Pointer: true, X: 50, Y: 50},
		// The application hid the cursor while the button was held: still a
		// click where it was pressed, never a drag to the origin.
		{At: ms(1700), Kind: "down", Key: "LMB", Pointer: true, X: 90, Y: 70},
		{At: ms(1800), Kind: "up", Key: "LMB"},
		// In the world the cursor is hidden: a left click is an attack.
		{At: ms(2000), Kind: "down", Key: "LMB"},
		{At: ms(2030), Kind: "up", Key: "LMB"},
		{At: ms(2100), Kind: "move", DX: 40, DY: 0},
		{At: ms(2120), Kind: "move", DX: 40, DY: 0},
		// A wheel run with a hidden cursor keeps no position.
		{At: ms(2300), Kind: "wheel", DY: -1},
	}
	steps, dropped := CompileInputs(events, RecordOptions{})
	var got []string
	for _, s := range steps {
		got = append(got, describePointer(s))
	}
	want := []string{
		"tap 640,360", "wait 410", "swipe 200,400>260,402 400", "wait 100", "wheel 2 @300,300 i100",
		"wait 400", "mouse_down RMB", "wait 100", "mouse_up RMB", "wait 100", "tap 90,70", "wait 200", "key_tap LMB", "wait 70", "mouse_move_rel 80,0 20", "wait 180", "wheel -1",
	}
	if dropped != 0 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dropped=%d\n got=%v\nwant=%v", dropped, got, want)
	}
	if err := recipe.ValidateTapeSteps(steps); err != nil {
		t.Fatal(err)
	}
	// A pointer press without a release at the end is dropped; a held
	// pointer right button is released.
	steps, _ = CompileInputs([]bridge.InputEvent{{At: 0, Kind: "down", Key: "LMB", Pointer: true, X: 1, Y: 1}, {At: ms(10), Kind: "down", Key: "RMB", Pointer: true, X: 1, Y: 1}}, RecordOptions{})
	if len(steps) != 2 || steps[0].Action != "mouse_down" || steps[1].Action != "mouse_up" {
		t.Fatalf("unfinished pointer presses: %+v", steps)
	}
}

func describePointer(s recipe.Step) string {
	switch s.Action {
	case "tap":
		return fmt.Sprintf("tap %d,%d", s.X, s.Y)
	case "swipe":
		return fmt.Sprintf("swipe %d,%d>%d,%d %d", s.X1, s.Y1, s.X2, s.Y2, s.DurationMS)
	case "wheel":
		if s.WheelAt() {
			return fmt.Sprintf("wheel %d @%d,%d i%d", s.DY, s.X, s.Y, s.IntervalMS)
		}
		return fmt.Sprintf("wheel %d", s.DY)
	}
	return describe(s)
}
