package seek

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"
)

func seeker(t *testing.T, p Params) *Seeker {
	t.Helper()
	if p.YawPxPerDeg == 0 {
		p.YawPxPerDeg = 7.2
	}
	s, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func at(t0 time.Time, ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

// A search tick that comes 8 s after the last one (the game was not in
// front and the loop skipped its ticks) turns no more than one short tick
// would: it once sent 2589 px, a whole circle, in one move.
func TestALateSearchTickDoesNotJump(t *testing.T) {
	s := seeker(t, Params{})
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(900, 352, 916, 368))
	s.Tick(at(t0, 10))
	s.Tick(at(t0, 2000)) // coasting over: searching
	d := s.Tick(at(t0, 10000))
	if !d.Status.Searching || math.Abs(float64(d.DX)) > Defaults.SearchDegS*0.05*7.2+1 {
		t.Fatalf("search after an 8 s gap: %+v", d)
	}
}

// A coasting tick after a 1.4 s gap turns as one 50 ms tick may, not the
// whole 29° error at once.
func TestALateCoastTickDoesNotJump(t *testing.T) {
	s := seeker(t, Params{})
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(1100, 352, 1116, 368))
	s.Tick(at(t0, 10))
	d := s.Tick(at(t0, 1400))
	if lim := Defaults.Turn.MaxAccelDeg * 0.05 * 0.05 * 7.2; math.Abs(float64(d.DX)) > lim+1 {
		t.Fatalf("coast after a 1.4 s gap: DX %d (limit %.0f), %+v", d.DX, lim, d.Status)
	}
}

// The marker hidden for one frame while a false box shows elsewhere: the
// false box is not taken, and the marker is tracked again when it shows.
// It once locked onto the false box for good (x 0.50 -> 0.94).
func TestAFalseBoxDoesNotTakeOverTheTrack(t *testing.T) {
	s := seeker(t, Params{})
	t0 := time.Unix(100, 0)
	real, decoy := image.Rect(632, 352, 648, 368), image.Rect(1200, 100, 1216, 116)
	confirm(s, t0, real, decoy)
	if math.Abs(s.mx-0.5) > 0.01 {
		t.Fatalf("first track at x %.2f, the marker is at 0.50", s.mx)
	}
	s.OnFrame(Frame{Marks: []image.Rectangle{decoy}, W: 1280, H: 720}, at(t0, 100))
	for i := 2; i < 8; i++ {
		s.OnFrame(Frame{Marks: []image.Rectangle{real, decoy}, W: 1280, H: 720}, at(t0, i*100))
	}
	if math.Abs(s.mx-0.5) > 0.01 {
		t.Fatalf("tracked x %.2f after the marker hid for a frame", s.mx)
	}
}

// While the course holds, a box elsewhere is ignored however long it
// shows; once the course runs out, a box seen in the same place on
// ConfirmFrames frames becomes the marker.
func TestAnotherBoxIsTakenOnlyAfterTheCourseRunsOut(t *testing.T) {
	s := seeker(t, Params{CoastMS: 1000})
	t0 := time.Unix(100, 0)
	real, other := image.Rect(632, 352, 648, 368), image.Rect(1000, 352, 1016, 368)
	confirm(s, t0, real)
	for ms := 100; ms <= 900; ms += 100 {
		s.OnFrame(Frame{Marks: []image.Rectangle{other}, W: 1280, H: 720}, at(t0, ms))
		if d := s.Tick(at(t0, ms)); math.Abs(s.mx-0.5) > 0.01 || !d.Status.Seen {
			t.Fatalf("at %d ms tracking x %.2f: %+v", ms, s.mx, d.Status)
		}
	}
	for ms := 1100; ms <= 1300; ms += 100 {
		s.OnFrame(Frame{Marks: []image.Rectangle{other}, W: 1280, H: 720}, at(t0, ms))
	}
	if math.Abs(s.mx-1008.0/1280) > 0.01 {
		t.Fatalf("after the course ran out, tracking x %.2f", s.mx)
	}
}

// The seeker's own turns carry the track: a frame captured after a turn
// shows the marker where the turn moved it, and it is still the marker,
// not the box now nearest where it used to be.
func TestTheTrackFollowsTheSeekersOwnTurns(t *testing.T) {
	s := seeker(t, Params{MaxJump: 0.1})
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(1100, 352, 1116, 368)) // about 25° right
	s.Tick(at(t0, 0))
	for ms := 10; ms <= 600; ms += 10 {
		s.Tick(at(t0, ms))
	}
	turned := s.turnedYaw
	if turned < 10 {
		t.Fatalf("turned only %.1f°", turned)
	}
	// where the marker is now, and a box where it was
	w, f := 1280.0, 640/math.Tan(37.5*math.Pi/180)
	x := int(w/2 + f*math.Tan((s.yawErr)*math.Pi/180))
	s.OnFrame(Frame{Marks: []image.Rectangle{image.Rect(1100, 352, 1116, 368), image.Rect(x-8, 352, x+8, 368)}, W: 1280, H: 720}, at(t0, 610))
	if got := s.mx * w; math.Abs(got-float64(x)) > 2 {
		t.Fatalf("after turning %.1f° tracked x %.0f, the marker is at %d", turned, got, x)
	}
}

// One frame that reads arrived (an OCR miss) is no arrival; two in a row
// are.
func TestArrivalNeedsFramesInARow(t *testing.T) {
	s := seeker(t, Params{})
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(632, 352, 648, 368))
	s.OnFrame(Frame{Arrived: true, W: 1280, H: 720}, at(t0, 100))
	s.OnFrame(Frame{Marks: []image.Rectangle{image.Rect(632, 352, 648, 368)}, W: 1280, H: 720}, at(t0, 200))
	if d := s.Tick(at(t0, 210)); d.Done {
		t.Fatalf("one arrived frame ended the leg: %+v", d)
	}
	s.OnFrame(Frame{Arrived: true, W: 1280, H: 720}, at(t0, 300))
	s.OnFrame(Frame{Arrived: true, W: 1280, H: 720}, at(t0, 400))
	if d := s.Tick(at(t0, 410)); !d.Done || d.Err != nil {
		t.Fatalf("two arrived frames: %+v", d)
	}
}

// Forward held while the marker neither grows nor moves (a wall between)
// fails the leg after StallMS; a marker that grows is progress.
func TestAMarkerThatDoesNotComeNearerStallsTheLeg(t *testing.T) {
	run := func(grow bool) Decision {
		s := seeker(t, Params{StallMS: 2000})
		t0 := time.Unix(100, 0)
		h := 16
		var d Decision
		for ms := 0; ms <= 4000; ms += 10 {
			if ms%100 == 0 {
				if grow && ms%500 == 0 {
					h += 3
				}
				s.OnFrame(Frame{Marks: []image.Rectangle{image.Rect(632, 360-h/2, 648, 360+h/2)}, W: 1280, H: 720}, at(t0, ms))
			}
			if d = s.Tick(at(t0, ms)); d.Done {
				return d
			}
		}
		return d
	}
	if d := run(false); !errors.Is(d.Err, ErrStalled) || d.Status.StallS < 1.9 {
		t.Fatalf("a marker standing still: %+v", d)
	}
	if d := run(true); d.Done {
		t.Fatalf("a growing marker: %+v", d)
	}
}

// Lost after it was seen below, the search turns the pitch toward the
// height it was last seen at, not left wherever the coast ended.
func TestTheSearchLooksAtTheHeightTheMarkerWasSeen(t *testing.T) {
	s := seeker(t, Params{PitchPxPerDeg: 13, Pitch: true, CoastMS: 100})
	t0 := time.Unix(100, 0)
	confirm(s, t0, image.Rect(1270, 700, 1279, 715)) // right edge, low
	s.Tick(at(t0, 0))
	dy := 0
	for ms := 200; ms <= 1500; ms += 10 {
		d := s.Tick(at(t0, ms))
		if !d.Status.Searching {
			t.Fatalf("%+v", d)
		}
		dy += d.DY
	}
	if dy <= 0 {
		t.Fatalf("searching moved the mouse %d px vertically, not down toward the marker", dy)
	}
}
