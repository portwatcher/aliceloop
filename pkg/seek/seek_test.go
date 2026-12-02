package seek

import (
	"context"
	"errors"
	"image"
	"math"
	"sync"
	"testing"
	"time"
)

// view is a camera turned by the mouse, looking for a marker fixed in the
// world at (yaw, pitch) degrees; it draws the marker where a pinhole
// camera with the given field of view would see it.
type view struct {
	mu                 sync.Mutex
	yaw, pitch         float64 // the camera's
	markYaw, markPitch float64
	yawPx, pitchPx     float64
	fov                float64
	w, h               int
	decoy              bool // a red cloud at the screen's edge
	hide               bool
	forward            bool
	forwardFor         time.Duration
	lastKey            time.Time
	taps               []string
	released           map[string]bool // keys tapped and let go
	maxDX, maxDY       int             // the largest single move
}

func (v *view) marks() []image.Rectangle {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []image.Rectangle
	if v.decoy {
		out = append(out, image.Rect(v.w-60, 40, v.w-44, 56))
	}
	dy, dp := v.markYaw-v.yaw, v.markPitch-v.pitch
	f := float64(v.w) / 2 / math.Tan(v.fov*math.Pi/360)
	if v.hide || math.Abs(dy) >= 89 || math.Abs(dp) >= 89 {
		return out
	}
	x := float64(v.w)/2 + f*math.Tan(dy*math.Pi/180)
	y := float64(v.h)/2 - f*math.Tan(dp*math.Pi/180)
	if x < 0 || x >= float64(v.w) || y < 0 || y >= float64(v.h) {
		return out
	}
	return append(out, image.Rect(int(x)-8, int(y)-8, int(x)+8, int(y)+8))
}

func (v *view) Capture(context.Context) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, v.w, v.h)), nil
}

func (v *view) Move(_ context.Context, dx, dy int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.yaw += float64(dx) / v.yawPx
	v.pitch -= float64(dy) / v.pitchPx
	v.maxDX, v.maxDY = max(v.maxDX, dx, -dx), max(v.maxDY, dy, -dy)
	return nil
}

func (v *view) Key(_ context.Context, key string, down bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	if key == "W" {
		if v.forward {
			v.forwardFor += now.Sub(v.lastKey)
		}
		v.forward, v.lastKey = down, now
	} else if down {
		v.taps = append(v.taps, key)
		if v.released != nil {
			v.released[key] = false
		}
	} else if v.released != nil {
		v.released[key] = true
	}
	return nil
}

func run(t *testing.T, v *view, p Params, arriveAfter time.Duration, takeOff string) (Result, error) {
	t.Helper()
	p.YawPxPerDeg, p.PitchPxPerDeg, p.HFOVDeg = v.yawPx, v.pitchPx, v.fov
	s, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return Run(ctx, s, v, RunOptions{TakeOff: takeOff, Look: func(context.Context, image.Image) ([]image.Rectangle, bool, error) {
		time.Sleep(15 * time.Millisecond) // a recognition's time
		return v.marks(), arriveAfter > 0 && time.Since(start) > arriveAfter, nil
	}})
}

// Off to the side and below, the view turns onto the marker, ignores the
// red cloud at the edge, and flies at it until the frame says it arrived.
func TestSeekerTurnsOntoTheMarkerAndFliesAtIt(t *testing.T) {
	v := &view{markYaw: 30, markPitch: -12, yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, decoy: true}
	res, err := run(t, v, Params{Pitch: true}, 1500*time.Millisecond, "V")
	if err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if math.Abs(v.yaw-30) > 2 || math.Abs(v.pitch+12) > 2 {
		t.Fatalf("view ended at yaw %.1f pitch %.1f, the marker is at 30, -12", v.yaw, v.pitch)
	}
	if v.forward || v.forwardFor < 500*time.Millisecond || len(v.taps) != 1 || v.taps[0] != "V" {
		t.Fatalf("forward still down %v, held %v, taps %v", v.forward, v.forwardFor, v.taps)
	}
	if res.Seen == 0 || res.Frames < res.Seen {
		t.Fatalf("%+v", res)
	}
}

// On the ground only the yaw turns.
func TestSeekerOnTheGroundTurnsTheYawOnly(t *testing.T) {
	v := &view{markYaw: -30, markPitch: -10, yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720}
	if _, err := run(t, v, Params{}, 2*time.Second, ""); err != nil {
		t.Fatal(err)
	}
	if math.Abs(v.yaw+30) > 2 || v.pitch != 0 {
		t.Fatalf("yaw %.1f pitch %.1f", v.yaw, v.pitch)
	}
}

// Behind the camera the marker is searched for by turning, then faced.
func TestSeekerSearchesForAMarkerOffScreen(t *testing.T) {
	v := &view{markYaw: 120, yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720}
	if _, err := run(t, v, Params{SearchDegS: 120}, 2500*time.Millisecond, ""); err != nil {
		t.Fatal(err)
	}
	if math.Abs(v.yaw-120) > 3 {
		t.Fatalf("yaw %.1f", v.yaw)
	}
}

// Lost off the left edge, the search turns left, the way it went.
func TestSeekerSearchesTowardWhereTheMarkerWent(t *testing.T) {
	s, err := New(Params{YawPxPerDeg: 7})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(10, 352, 26, 368))
	s.Tick(t0.Add(2 * time.Second))
	dx := 0
	for ms := 2010; ms <= 2200; ms += 10 {
		d := s.Tick(t0.Add(time.Duration(ms) * time.Millisecond))
		if !d.Status.Searching {
			t.Fatalf("%+v", d)
		}
		dx += d.DX
	}
	if dx >= 0 {
		t.Fatalf("searched %d px, not left", dx)
	}
}

func TestSeekerFailsWhenTheMarkerStaysAway(t *testing.T) {
	v := &view{markYaw: 0, yawPx: 7, pitchPx: 13, fov: 75, w: 1280, h: 720, hide: true}
	_, err := run(t, v, Params{CoastMS: 100, LostMS: 300, SearchDegS: 10}, 0, "")
	if !errors.Is(err, ErrLost) {
		t.Fatalf("err %v", err)
	}
	if v.forward {
		t.Fatal("forward left down")
	}
}

// A flash hides the marker for a moment: the course holds, forward stays down.
func TestSeekerCoastsThroughAShortGap(t *testing.T) {
	s, err := New(Params{YawPxPerDeg: 7, PitchPxPerDeg: 13, Pitch: true})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(632, 352, 648, 368))
	for ms := 10; ms <= 900; ms += 10 {
		if d := s.Tick(t0.Add(time.Duration(ms) * time.Millisecond)); !d.Forward || d.Status.Searching {
			t.Fatalf("at %d ms: %+v", ms, d)
		}
	}
	if d := s.Tick(t0.Add(1600 * time.Millisecond)); d.Forward || !d.Status.Searching {
		t.Fatalf("after coast_ms: %+v", d)
	}
}

func TestParamsSayWhatIsWrong(t *testing.T) {
	for want, p := range map[string]Params{
		"pixels per degree": {},
		"pitch pixels":      {YawPxPerDeg: 7, Pitch: true},
		"face_deg":          {YawPxPerDeg: 7, FaceDeg: -1},
		"search_deg_s":      {YawPxPerDeg: 7, SearchDegS: 400},
		"confirm":           {YawPxPerDeg: 7, ConfirmFrames: 50},
		"stall":             {YawPxPerDeg: 7, StallMS: -1},
		"hfov":              {YawPxPerDeg: 7, HFOVDeg: 10},
		"aim_y":             {YawPxPerDeg: 7, AimY: 1.2},
		"coast_ms":          {YawPxPerDeg: 7, CoastMS: 5000, LostMS: 1000},
	} {
		if _, err := New(p); err == nil || !contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// confirm shows the seeker the marks on as many frames as it needs to
// track one, the last captured at t0.
func confirm(s *Seeker, t0 time.Time, marks ...image.Rectangle) {
	for i := s.p.ConfirmFrames - 1; i >= 0; i-- {
		s.OnFrame(Frame{Marks: marks, W: 1280, H: 720}, t0.Add(-time.Duration(i)*50*time.Millisecond))
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
