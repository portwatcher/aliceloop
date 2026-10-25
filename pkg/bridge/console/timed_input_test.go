package console_test

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/console"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestTimedPrimitivesPreserveRemoteTimingAndTarget(t *testing.T) {
	fake := &fakeConsole{}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	target := recipe.Target{Driver: "auto", Platform: "windows", WindowTitle: "Example", ScreenWidth: 200, ScreenHeight: 100, InputMethod: 1}
	d := &console.Driver{URL: server.URL, Target: target}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.TimedMouseMove(context.Background(), 91, -37, 180); err != nil {
		t.Fatal(err)
	}
	if err := d.TimedWheel(context.Background(), &image.Point{X: 50, Y: 25}, -3, 40); err != nil {
		t.Fatal(err)
	}
	if err := d.TimedWheel(context.Background(), nil, 2, 50); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 4 {
		t.Fatalf("three inputs and one fresh coordinate calibration expected: %d", len(fake.runs))
	}
	for _, run := range fake.runs {
		if run.Target != target || len(run.Choices) != 1 || len(run.Choices[0].Steps) != 1 || run.Choices[0].Steps[0].Timing != "exact" {
			t.Fatalf("changed target/timing or split operation: %+v", run)
		}
	}
	move := fake.runs[0].Choices[0].Steps[0]
	if move.Action != "mouse_move_rel" || move.DX != 91 || move.DY != -37 || move.DurationMS != 180 {
		t.Fatalf("movement changed: %+v", move)
	}
	if capture := fake.runs[1].Choices[0].Steps[0]; capture.Action != "wait" {
		t.Fatalf("coordinate calibration issued input: %+v", capture)
	}
	wheel := fake.runs[2].Choices[0].Steps[0]
	if wheel.Action != "wheel" || wheel.X != 100 || wheel.Y != 50 || wheel.DY != -3 || wheel.IntervalMS != 40 {
		t.Fatalf("captured position or interval changed: %+v", wheel)
	}
	cursor := fake.runs[3].Choices[0].Steps[0]
	if cursor.WheelAt() || cursor.DY != 2 || cursor.IntervalMS != 50 {
		t.Fatalf("nil cursor position changed: %+v", cursor)
	}
}

func TestTimedCancellationStopsAndJoinsOwnedRun(t *testing.T) {
	for _, action := range []string{"mouse", "wheel"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan struct{})
			fake := &fakeConsole{block: true, started: started}
			server := httptest.NewServer(http.HandlerFunc(fake.handler))
			defer server.Close()
			d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
			if err := d.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				if action == "mouse" {
					done <- d.TimedMouseMove(ctx, 100, -20, 750)
				} else {
					done <- d.TimedWheel(ctx, nil, 4, 250)
				}
			}()
			<-started
			cancel()
			if err := <-done; err == nil {
				t.Fatal("canceled input reported success")
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.running || fake.stops != 1 {
				t.Fatalf("input not released: running=%t stops=%d", fake.running, fake.stops)
			}
		})
	}
}

func TestTimedLimitsRejectBeforeSendingRemoteInput(t *testing.T) {
	fake := &fakeConsole{}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer server.Close()
	d := &console.Driver{URL: server.URL, Target: recipe.Target{Driver: "sim"}}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.TimedMouseMove(context.Background(), 20, 0, 1001); err == nil {
		t.Fatal("accepted movement over one second")
	}
	if err := d.TimedWheel(context.Background(), nil, -3, 501); err == nil {
		t.Fatal("accepted total wheel intervals over one second")
	}
	if err := d.TimedWheel(context.Background(), &image.Point{}, 2, 50); err == nil {
		t.Fatal("silently converted explicit origin into cursor-relative input")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.runs) != 0 {
		t.Fatalf("rejected inputs reached remote controller: %d", len(fake.runs))
	}
}
