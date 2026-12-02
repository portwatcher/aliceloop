package seek

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"testing"
	"time"
)

// failingKeys is a view whose key-downs reach the game and then report an
// error (a pipe that broke after the write).
type failingKeys struct {
	*view
	fail string
}

func (f *failingKeys) Key(ctx context.Context, key string, down bool) error {
	err := f.view.Key(ctx, key, down)
	if down && key == f.fail {
		return errors.New("the pipe broke after the key went down")
	}
	return err
}

func (f *failingKeys) down(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if key == "W" {
		return f.forward
	}
	n := 0
	for _, k := range f.taps {
		if k == key {
			n++
		}
	}
	return n > 0 && !f.released[key]
}

func seekWith(t *testing.T, io IO, v *view, takeOff string, arrived func() bool) (Result, error) {
	t.Helper()
	s, err := New(Params{YawPxPerDeg: v.yawPx, PitchPxPerDeg: v.pitchPx, HFOVDeg: v.fov, Pitch: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return Run(ctx, s, io, RunOptions{TakeOff: takeOff, Look: func(context.Context, image.Image) ([]image.Rectangle, bool, error) {
		time.Sleep(10 * time.Millisecond)
		return v.marks(), arrived(), nil
	}})
}

// A forward press that reached the game but reported an error is still
// released when the seek ends on that error; it once stayed down.
func TestAFailedForwardPressIsReleased(t *testing.T) {
	v := &view{yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, released: map[string]bool{}}
	io := &failingKeys{view: v, fail: "W"}
	_, err := seekWith(t, io, v, "", func() bool { return false })
	if err == nil {
		t.Fatal("the failed press did not end the seek")
	}
	if io.down("W") {
		t.Fatal("forward left down")
	}
}

// The same for the take-off key.
func TestAFailedTakeOffIsReleased(t *testing.T) {
	v := &view{yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, released: map[string]bool{}}
	io := &failingKeys{view: v, fail: "V"}
	if _, err := seekWith(t, io, v, "V", func() bool { return false }); err == nil {
		t.Fatal("the failed take-off did not end the seek")
	}
	if io.down("V") {
		t.Fatal("the take-off key left down")
	}
}

// Take-off waits for a frame; frames that say the leg is over already
// end it without taking off (V in flight would end the flight).
func TestTakeOffOnlyWhenTheLegIsNotOver(t *testing.T) {
	v := &view{yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, released: map[string]bool{}}
	res, err := seekWith(t, v, v, "V", func() bool { return true })
	if err != nil || res.TookOff || len(v.taps) != 0 {
		t.Fatalf("arrived from the start: %v, %+v, taps %v", err, res, v.taps)
	}
}

// awayView is a view the game leaves for a while (another window in
// front).
type awayView struct {
	*view
	away atomic.Bool
}

func (a *awayView) Foreground() bool { return !a.away.Load() }

// A second with the game behind another window: nothing is sent then, and
// no move after it is larger than smooth turning sends.
func TestTimeAwayIsNotTurnedInOneMove(t *testing.T) {
	v := &view{markYaw: 60, yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, released: map[string]bool{}}
	a := &awayView{view: v}
	go func() {
		time.Sleep(300 * time.Millisecond)
		a.away.Store(true)
		time.Sleep(time.Second)
		a.away.Store(false)
	}()
	start := time.Now()
	seekWith(t, a, v, "", func() bool { return time.Since(start) > 2500*time.Millisecond })
	v.mu.Lock()
	defer v.mu.Unlock()
	if lim := int(Defaults.Turn.MaxRateDeg*0.05*7) + 1; v.maxDX > lim {
		t.Fatalf("largest move %d px (limit %d)", v.maxDX, lim)
	}
	if v.yaw < 30 {
		t.Fatalf("turned %.1f° toward a marker at 60°", v.yaw)
	}
}
