package win32

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// The fixture supplies human events at the OS boundary. These tests never
// focus a real window, request elevation, or inject keyboard/mouse input.
type recordingController struct {
	*sim.Driver
	ready   chan string
	next    chan bridge.InputEvent
	finish  chan struct{}
	stopped chan struct{}
}

func newRecordingController() *recordingController {
	return &recordingController{
		Driver: sim.New(nil, 4), ready: make(chan string, 1),
		next: make(chan bridge.InputEvent), finish: make(chan struct{}), stopped: make(chan struct{}),
	}
}

func (d *recordingController) RecordInput(ctx context.Context, key string, emit func(bridge.InputEvent)) error {
	defer close(d.stopped)
	d.ready <- key
	for {
		select {
		case event := <-d.next:
			emit(event)
		case <-d.finish:
			return nil
		case <-ctx.Done():
			// Like the native sink, release pending holds before returning.
			emit(bridge.InputEvent{Kind: "up", Key: "W"})
			return ctx.Err()
		}
	}
}

func TestElevatedRecordingSharesCaptureAndDrainsFinalEvents(t *testing.T) {
	for _, stop := range []string{"stop_key", "timeout"} {
		t.Run(stop, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			parent, child := net.Pipe()
			driver := newRecordingController()
			if err := driver.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			server := make(chan error, 1)
			go func() { server <- serveController(ctx, child, driver, func() error { return nil }) }()
			remote := &elevatedController{connection: parent}
			defer remote.Close()
			recordCtx, stopRecording := context.WithCancel(ctx)
			defer stopRecording()
			var events []bridge.InputEvent
			result := make(chan error, 1)
			go func() {
				result <- remote.RecordInput(recordCtx, "F12", func(e bridge.InputEvent) { events = append(events, e) })
			}()
			select {
			case key := <-driver.ready:
				if key != "F12" {
					t.Fatalf("stop key=%s", key)
				}
			case <-ctx.Done():
				t.Fatal("recorder did not start")
			}
			want := []bridge.InputEvent{
				{Kind: "down", Key: "W"},
				{Kind: "move", DX: 7, DY: -2},
				{Kind: "down", Key: "LMB", X: 120, Y: 220, Pointer: true},
				{Kind: "up", Key: "LMB", X: 120, Y: 220, Pointer: true},
				{Kind: "wheel", DY: -1, X: 200, Y: 300, Pointer: true},
			}
			for _, event := range want {
				select {
				case driver.next <- event:
				case <-ctx.Done():
					t.Fatal("input delivery blocked")
				}
			}
			if img, _, err := remote.Screencap(ctx); err != nil || img == nil {
				t.Fatalf("capture during recording: %v", err)
			}
			if stop == "timeout" {
				stopRecording()
				want = append(want, bridge.InputEvent{Kind: "up", Key: "W"})
			} else {
				close(driver.finish)
			}
			select {
			case err := <-result:
				if stop == "timeout" && !errors.Is(err, context.Canceled) {
					t.Fatalf("stop error=%v", err)
				}
				if stop == "stop_key" && err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("recording did not stop")
			}
			var previous time.Duration
			for i := range events {
				if events[i].At < previous {
					t.Fatal("events lost their timestamp order")
				}
				previous, events[i].At = events[i].At, 0
			}
			if !reflect.DeepEqual(events, want) {
				t.Fatalf("events=%+v want %+v", events, want)
			}
			if _, _, err := remote.Screencap(ctx); err != nil {
				t.Fatalf("recording stop broke capture: %v", err)
			}
			remote.Close()
			select {
			case <-server:
			case <-ctx.Done():
				t.Fatal("controller did not exit")
			}
		})
	}
}

func TestRecordingDisconnectStopsSinkAndRejectsInvalidStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	parent, child := net.Pipe()
	driver := newRecordingController()
	server := make(chan error, 1)
	go func() { server <- serveController(ctx, child, driver, func() error { return nil }) }()
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	if _, err := remote.call(ctx, controllerRequest{Operation: "record_start", Key: "invalid"}); err == nil {
		t.Fatal("invalid stop key accepted")
	}
	result := make(chan error, 1)
	go func() { result <- remote.RecordInput(ctx, "F12", func(bridge.InputEvent) {}) }()
	select {
	case <-driver.ready:
	case <-ctx.Done():
		t.Fatal("recorder did not start")
	}
	if _, err := remote.call(ctx, controllerRequest{Operation: "record_start", Key: "F12"}); err == nil {
		t.Fatal("duplicate recorder accepted")
	}
	remote.Close()
	select {
	case <-driver.stopped:
	case <-ctx.Done():
		t.Fatal("disconnect left recording active")
	}
	select {
	case <-result:
	case <-ctx.Done():
		t.Fatal("caller did not stop")
	}
	select {
	case <-server:
	case <-ctx.Done():
		t.Fatal("controller did not stop")
	}
}

type overflowingRecorder struct{ *sim.Driver }

func (overflowingRecorder) RecordInput(_ context.Context, _ string, emit func(bridge.InputEvent)) error {
	for i := 0; i <= maxRecordingEvents; i++ {
		emit(bridge.InputEvent{Kind: "move", DX: 1})
	}
	return nil
}

func TestRecordingOverflowIsAnErrorRatherThanSilentLoss(t *testing.T) {
	var recording controllerRecording
	defer recording.stop()
	driver := overflowingRecorder{sim.New(nil, 4)}
	if r := recording.operation(context.Background(), driver, controllerRequest{Operation: "record_start", Key: "F12"}); r.Error != "" {
		t.Fatal(r.Error)
	}
	select {
	case <-recording.done:
	case <-time.After(time.Second):
		t.Fatal("overflow recorder did not finish")
	}
	r := recording.operation(context.Background(), driver, controllerRequest{Operation: "record_poll"})
	if !r.RecordingDone || r.RecordingError == "" || len(r.Events) != maxRecordingEvents {
		t.Fatalf("done=%v error=%q events=%d", r.RecordingDone, r.RecordingError, len(r.Events))
	}
}

func TestFocusLossReleasesHoldsWithoutForeignPointerCoordinates(t *testing.T) {
	pressed := map[string]bool{"W": true, "SHIFT": true, "LMB": true, "C": false}
	var events []bridge.InputEvent
	emit := func(e bridge.InputEvent) { events = append(events, e) }
	releaseRecordedKeys(pressed, time.Second, emit)
	releaseRecordedKeys(pressed, 2*time.Second, emit)
	want := []bridge.InputEvent{
		{At: time.Second, Kind: "up", Key: "LMB"},
		{At: time.Second, Kind: "up", Key: "SHIFT"},
		{At: time.Second, Kind: "up", Key: "W"},
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("releases=%+v", events)
	}
}
