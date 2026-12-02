package follow

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// fixAt is a located fix at a track pose, looking yaw degrees right of -Z at the pose's pitch.
func fixAt(p Pose, yaw float64) map3d.Fix {
	y, pt := yaw*math.Pi/180, p.Pitch*math.Pi/180
	f := []float64{math.Sin(y) * math.Cos(pt), math.Sin(pt), -math.Cos(y) * math.Cos(pt)}
	return map3d.Fix{State: map3d.StateLocated, Position: camAt(p, f[0], f[1], f[2]), Forward: f}
}

// camAt is the camera that sees the actor of a track pose along the view
// axis (x, y, z): the pose's arm behind it.
func camAt(p Pose, x, y, z float64) []float64 {
	return []float64{p.Pos[0] - p.Arm*x, p.Pos[1] - p.Arm*y, p.Pos[2] - p.Arm*z}
}

// simTrack is the bending route of the other tests, and a follower maker.
func simTrack(t *testing.T, p Params) (*Track, Gains, func() (*Follower, error)) {
	t.Helper()
	tr, err := NewTrack(teach(false), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	g := Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}
	return tr, g, func() (*Follower, error) { return New(tr, g, p) }
}

func TestSimulationWalksTheRoute(t *testing.T) {
	cases := map[string]struct {
		p Params
		o SimOptions
		// the most the camera may stray from the route
		off float64
	}{
		"as taught":                 {Params{}, SimOptions{Arm: 3}, 3},
		"twice as fast, gains off":  {Params{AdaptGains: true}, SimOptions{Arm: 3, PaceRatio: 2, GainError: 0.25}, 3.5},
		"starting beside the route": {Params{}, SimOptions{Arm: 3, StartOffset: 6, StartYaw: 40}, 8},
		"a wrong fix in six":        {Params{}, SimOptions{Arm: 3, WrongEvery: 6}, 3.5},
		"a fix a second":            {Params{}, SimOptions{Arm: 3, FixEvery: time.Second}, 3.5},
		"a blind stretch declared":  {Params{Blind: [][2]float64{{1909, 1921}}}, SimOptions{Arm: 3, Blind: [][2]float64{{1910, 1920}}}, 5},
	}
	for name, c := range cases {
		tr, g, mk := simTrack(t, c.p)
		f, _ := mk()
		res, err := Simulate(tr, f, g, c.o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: arrived %v in %.1f s, off the route %.1f at the median and %.1f at most, %d fixes, %d set aside, pace x%.2f",
			name, res.Arrived, res.Seconds, res.OffsetP50, res.OffsetMax, res.Fixes, res.Gated, res.Pace)
		if !res.Arrived || res.OffsetMax > c.off || res.EndGap > 2 {
			t.Errorf("%s: %+v", name, res)
		}
		if c.o.WrongEvery > 0 && (res.Wrong < 5 || res.Gated < res.Wrong/2) {
			t.Errorf("%s: %d wrong fixes, %d set aside", name, res.Wrong, res.Gated)
		}
	}
	// a blind stretch that is not declared, longer than the follower waits, ends the run
	tr, g, mk := simTrack(t, Params{StopS: 3})
	f, _ := mk()
	res, _ := Simulate(tr, f, g, SimOptions{Arm: 3, Blind: [][2]float64{{1910, 1925}}})
	if res.Arrived || !strings.Contains(res.Err, "no fix") {
		t.Fatalf("an undeclared blind stretch: %+v", res)
	}
}

// record is a simulated run recorded as a live run's timeline is.
func record(t *testing.T, o SimOptions) (*Track, func() (*Follower, error), Record) {
	t.Helper()
	tr, g, mk := simTrack(t, Params{})
	f, _ := mk()
	var rec Record
	o.Arm, o.Record = 3, &rec
	if res, err := Simulate(tr, f, g, o); err != nil || !res.Arrived {
		t.Fatalf("the run to record: %+v, %v", res, err)
	}
	return tr, mk, rec
}

func TestReplayScoresTheEstimateAgainstTheRecordedFixes(t *testing.T) {
	tr, mk, rec := record(t, SimOptions{PaceRatio: 1.6})
	// as recorded: the estimate is where the fixes are
	base, err := rec.Replay(mk, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := base.Summarize(nil)
	t.Logf("as recorded: %d samples, progress error %.2f / %.2f / %.2f map units, view %.1f / %.1f degrees, %d fixes fed",
		s.N, s.ProgressP50, s.ProgressP90, s.ProgressMax, s.ViewP50, s.ViewP90, s.Fed)
	if s.N < 50 || s.ProgressP90 > 1.2 || s.ViewP90 > 6 || base.Err != nil {
		t.Fatalf("as recorded: %+v, %v", s, base.Err)
	}
	// a fix a second: the author's pace carries the progress between them
	thin, _ := rec.Replay(mk, Thin(time.Second))
	st := thin.Summarize(nil)
	t.Logf("a fix a second: fed %d of %d, progress error %.2f / %.2f / %.2f", st.Fed, s.Fed, st.ProgressP50, st.ProgressP90, st.ProgressMax)
	if st.Fed > s.Fed/3 || st.ProgressP90 > 2 {
		t.Fatalf("a fix a second: %+v", st)
	}
	// wrong fixes among them: none is believed, and the estimate stays where it was
	wrong, _ := rec.Replay(mk, WrongFixes(tr, 5, 1))
	sw := wrong.Summarize(nil)
	t.Logf("a wrong fix in five: %d wrong, %d believed, %d set aside, progress error %.2f / %.2f", sw.Wrong, sw.Fooled, sw.Gated, sw.ProgressP50, sw.ProgressP90)
	if sw.Wrong < 10 || sw.Fooled != 0 || sw.ProgressP90 > 1.5 {
		t.Fatalf("a wrong fix in five: %+v", sw)
	}
	// no fixes for three seconds, tried every second along the run
	blind, err := rec.Blind(mk, 3*time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("3 s without fixes at %d places: progress error at the end %.2f / %.2f / %.2f", blind.Places, blind.P50, blind.P90, blind.Worst)
	if blind.Places < 5 || blind.P90 > 3 {
		t.Fatalf("3 s blind: %+v", blind)
	}
	// the samples inside a withheld stretch are scored though not fed
	start := rec.Fixes[len(rec.Fixes)/2].At
	one, _ := rec.Replay(mk, Withhold(start, 3*time.Second))
	withheld := 0
	for _, x := range one.Samples {
		if !x.Fed {
			withheld++
			if x.At.Before(start) || !x.At.Before(start.Add(3*time.Second)) {
				t.Fatalf("a fix outside the stretch was withheld: %v", x.At.Sub(start))
			}
		}
	}
	if withheld < 8 {
		t.Fatalf("%d samples withheld over 3 s", withheld)
	}
}

func TestSentCountsRecordedInputLikeTick(t *testing.T) {
	_, _, mk := simTrack(t, Params{Hold: true})
	f, _ := mk()
	at := time.Unix(0, 0)
	p0 := f.track.At(f.track.LAt(1905))
	if err := f.OnFix(fixAt(p0, p0.Yaw), at); err != nil {
		t.Fatal(err)
	}
	st := f.Sent(at.Add(50*time.Millisecond), 50, -12, false, false) // 10 degrees right, 2 up at 5 and 6 px a degree
	if math.Abs(Wrap(st.YawEst-p0.Yaw-10)) > 1e-6 || math.Abs(st.PitchEst-p0.Pitch-2) > 1e-6 {
		t.Fatalf("after 50 px right and 12 up: yaw %.2f pitch %.2f from %.2f %.2f", st.YawEst, st.PitchEst, p0.Yaw, p0.Pitch)
	}
}
