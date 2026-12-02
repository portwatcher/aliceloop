package fight

import (
	"math"
	"time"
)

// A target the character walks past, or one that moves, drifts across the
// view. Aimed at where each frame showed it, the camera was always behind:
// every frame found it 1-2 degrees further than expected, in the turn's
// direction, three times in four (live, 2026-11-20, with the camera's lag
// guessed at 40 ms and at 80 alike), and the turn sped up a frame apart.
// The tracker follows the target's bearing in the camera's commanded frame
// with an alpha-beta filter, its place and its rate; the aim turns ahead
// at that rate and the frames only correct it, a little each, which also
// takes the detector's jitter out.
//
// In the simulated world, an enemy circling the character at 3 m/s 10 m
// off sat 10.1 degrees from the crosshair on average without the track,
// 2.0 with it (alpha 0.35, beta 0.08), the moves as smooth (0.50 px of
// change a tick against 0.49); alpha 0.5, beta 0.15 sat 3.7 and jerked
// more (0.68).

const (
	trackAlpha = 0.35
	trackBeta  = 0.08
	// trackMaxRate bounds the rate a target is taken to drift at, degrees
	// a second; trackJump is a frame so far off the track that it is
	// another mark, followed afresh.
	trackMaxRate = 90
	trackJump    = 8
	// trackGap is how long without a frame before the track starts again.
	trackGap = 500 * time.Millisecond
)

// tracker is the target's bearing in the commanded frame (where the
// camera would look with every move sent shown), as of at, and its rate.
type tracker struct {
	ok       bool
	at       time.Time // the moment the last frame's bearing stands for
	frame    time.Time // that frame's capture
	th, rate float64
}

// see takes a frame's bearing th (commanded frame) as of at, the frame
// captured at frame.
func (k *tracker) see(frame, at time.Time, th float64) {
	if k.ok && frame.Equal(k.frame) {
		return // the same frame again
	}
	dt := at.Sub(k.at).Seconds()
	if !k.ok || dt <= 0 || at.Sub(k.at) > trackGap || math.Abs(th-k.th-k.rate*dt) > trackJump {
		k.ok, k.at, k.frame, k.th, k.rate = true, at, frame, th, 0
		return
	}
	pred := k.th + k.rate*dt
	r := th - pred
	k.th = pred + trackAlpha*r
	k.rate = math.Max(-trackMaxRate, math.Min(trackMaxRate, k.rate+trackBeta*r/dt))
	k.at, k.frame = at, frame
}

// where is the bearing at now, in the commanded frame.
func (k *tracker) where(now time.Time) float64 {
	return k.th + k.rate*now.Sub(k.at).Seconds()
}

func (k *tracker) reset() { k.ok = false }
