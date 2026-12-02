package follow

import (
	"math"
	"sort"
)

// The camera's arm. A third-person camera hangs behind the actor and turns
// about it: a view turned by an angle puts the camera the arm times that
// angle to the other side. A route kept as the camera's path therefore
// takes a turned view for an actor off the route. Steering back by the
// camera's offset then turns the view further, and with an arm above about
// six map units (at ten degrees of correction a unit) the follower weaves
// from one side to the other instead of settling. The camera's path also
// folds on itself wherever the author turned the view without moving.
//
// So the track is the path of the point the camera turns about, the actor:
// the camera's position plus the arm along its view. The arm is not given;
// the route measures it. Between two poses of the author the camera moved
// by the actor's step less the arm times the change of the view's axis.
// An actor that moves where the camera looks steps along the mean of the
// views in between, so sideways of that mean (r, level) the camera's move
// is the arm's swing alone, whatever the actor's speed, and whether it
// climbed, dived or jumped meanwhile. Over many pairs the arm is the
// least-squares answer
//
//	arm = -sum((dC . r)(dF . r)) / sum((dF . r)^2)
//
// taken over the pairs about a second apart near each pose (the camera
// zooms out in water and is pushed in by a cave's walls), drawn toward the
// whole route's arm where the author hardly turned. A route that never
// turns says nothing: the arm is 0 there and the track is the camera's
// path, as it was before 2026-11-11.
//
// A live fix is brought to the same point with the route's arm where the
// actor is, times the ratio of the player's arm to the author's: a player
// zoomed farther out than the author has a longer one. Params.ArmRatio
// gives the ratio; left at 0 the follower measures it as it goes, from its
// own fixes the same way (armLearner), starting at 1. A wrong ratio makes
// the view swing, and the swing is what measures it. aliceloop calibrate
// and follow --replay print the player's arm.

const (
	// armLagS is the time between the two poses of a pair; armWindowS how
	// far in time from a pose the pairs that measure its arm may lie.
	armLagS    = 1.0
	armWindowS = 5.0
	// armMinTurn is the least sideways change of the view's axis a pair
	// needs (about three degrees): below it the pose's noise is all there is.
	armMinTurn = 0.05
	// armPrior is the weight of the whole route's arm in a pose's own, in
	// the units of sum(dF . dF): one turn of fifteen degrees outweighs it.
	// On the Clione route (2026-11-11) weights from 0.02 to 0.3 gave the
	// same arms to a few tenths: 3.2 to 5.2 map units along the route.
	armPrior = 0.05
	// armMinTurns is the least sum(dF . dF) a route, or a recorded run,
	// needs to say anything about the arm.
	armMinTurns = 0.05
	// armRatioPrior is the weight of the ratio a leg starts with, in map
	// units of arm times sum(dF . dF): about ten pairs of fixes ten degrees
	// apart, behind an arm of 4, weigh as much. armRatioMin and armRatioMax
	// bound what a leg may learn.
	armRatioPrior            = 1.0
	armRatioMin, armRatioMax = 0.4, 4.0
)

// armPair is one pair of poses: when it lies, and its terms of the sums.
type armPair struct {
	at, num, den float64
}

// armPairs are the pairs of poses about armLagS apart that same accepts,
// in time order: t in seconds, cam the camera's positions, fwd its unit
// view axes.
func armPairs(t []float64, cam, fwd [][3]float64, minTurn float64, same func(i, j int) bool) []armPair {
	var out []armPair
	k := 0
	for j := range t {
		for k < len(t) && t[k] < t[j]+armLagS {
			k++
		}
		if k >= len(t) {
			break
		}
		if t[k]-t[j] > 2*armLagS || same != nil && !same(j, k) {
			continue
		}
		var mean [3]float64
		for i := j; i <= k; i++ {
			for a := range mean {
				mean[a] += fwd[i][a]
			}
		}
		num, den, ok := swing(cam[j], cam[k], fwd[j], fwd[k], mean)
		if !ok || den < minTurn*minTurn {
			continue
		}
		out = append(out, armPair{at: (t[j] + t[k]) / 2, num: num, den: den})
	}
	return out
}

// swing is a pair's terms of the arm's sums: the camera's move from c0 to
// c1 and the view's change from f0 to f1, both taken sideways of the mean
// view between them (level). ok is false when the mean view has no level
// direction (straight up or down).
func swing(c0, c1, f0, f1, mean [3]float64) (num, den float64, ok bool) {
	h := math.Hypot(mean[0], mean[2])
	if h < 1e-6 {
		return 0, 0, false
	}
	// right of the level direction (x, z)/h, with -Z ahead and +X right
	rx, rz := -mean[2]/h, mean[0]/h
	dc := (c1[0]-c0[0])*rx + (c1[2]-c0[2])*rz
	df := (f1[0]-f0[0])*rx + (f1[2]-f0[2])*rz
	return -dc * df, df * df, true
}

// armOf is the arm the pairs measure, or 0 when they turned too little to
// say (or say the camera is ahead of the actor).
func armOf(pairs []armPair) (arm, turns float64) {
	var num, den float64
	for _, p := range pairs {
		num, den = num+p.num, den+p.den
	}
	if den < armMinTurns {
		return 0, den
	}
	return math.Max(0, num/den), den
}

// arms is the camera's arm at each time of t: the pairs within armWindowS
// of it, with the whole route's arm as the prior.
func arms(t []float64, cam, fwd [][3]float64, same func(i, j int) bool) []float64 {
	out := make([]float64, len(t))
	pairs := armPairs(t, cam, fwd, armMinTurn, same)
	whole, _ := armOf(pairs)
	if len(pairs) == 0 {
		return out
	}
	// prefix sums over the pairs, which are in time order
	num, den := make([]float64, len(pairs)+1), make([]float64, len(pairs)+1)
	for i, p := range pairs {
		num[i+1], den[i+1] = num[i]+p.num, den[i]+p.den
	}
	for i, at := range t {
		a := sort.Search(len(pairs), func(k int) bool { return pairs[k].at >= at-armWindowS })
		z := sort.Search(len(pairs), func(k int) bool { return pairs[k].at > at+armWindowS })
		out[i] = math.Max(0, (num[z]-num[a]+armPrior*whole)/(den[z]-den[a]+armPrior))
	}
	return out
}

// Camera is where the author's camera was at the pose: the arm behind the
// actor along the view.
func (p Pose) Camera() [3]float64 {
	v := viewAxis(p.Yaw, p.Pitch)
	return [3]float64{p.Pos[0] - p.Arm*v[0], p.Pos[1] - p.Arm*v[1], p.Pos[2] - p.Arm*v[2]}
}

// Arm is the author's camera arm between two source-video seconds (to 0:
// the end), at the median over the track's samples.
func (t *Track) Arm(from, to float64) float64 {
	var a []float64
	for _, p := range t.poses {
		if p.T >= from && (to <= 0 || p.T <= to) {
			a = append(a, p.Arm)
		}
	}
	if len(a) == 0 {
		return 0
	}
	return quantile(a, 0.5)
}

// viewAxis is the unit axis of a view (the inverse of ViewAngles).
func viewAxis(yaw, pitch float64) [3]float64 {
	y, p := yaw*math.Pi/180, pitch*math.Pi/180
	return [3]float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
}

// armLearner measures the ratio of the player's arm to the author's from
// the fixes of the leg: over pairs of believed fixes about armLagS apart
// that turned enough, the camera's swing against the swing the route's arm
// there would have made.
type armLearner struct {
	recent    []armFix
	num, wden float64
}

type armFix struct {
	at       float64 // seconds
	cam, fwd [3]float64
	arm      float64 // the route's, where the actor was believed to be
}

// add takes a believed fix.
func (l *armLearner) add(at float64, cam, fwd [3]float64, arm float64) {
	// the newest fix at least armLagS older pairs with this one
	pair := -1
	for i, x := range l.recent {
		if at-x.at >= armLagS {
			pair = i
		}
	}
	if pair >= 0 {
		x := l.recent[pair]
		l.recent = l.recent[pair:] // older ones are of no more use
		if at-x.at <= 2*armLagS {
			mean := fwd
			for _, y := range l.recent {
				for a := range mean {
					mean[a] += y.fwd[a]
				}
			}
			// a live fix is noisier than a map's pose: only the larger turns count
			if num, den, ok := swing(x.cam, cam, x.fwd, fwd, mean); ok && den >= 4*armMinTurn*armMinTurn {
				l.num += num
				l.wden += (arm + x.arm) / 2 * den
			}
		}
	}
	l.recent = append(l.recent, armFix{at: at, cam: cam, fwd: fwd, arm: arm})
}

// reset forgets the recent fixes: the actor was moved by something else.
func (l *armLearner) reset() { l.recent = l.recent[:0] }

// ratio is the player's arm over the author's, drawn toward start while
// the leg has turned little.
func (l *armLearner) ratio(start float64) float64 {
	return math.Max(armRatioMin, math.Min(armRatioMax, (l.num+armRatioPrior*start)/(l.wden+armRatioPrior)))
}

// ArmRatio is the player's camera arm over the author's the follower
// goes by now: Params.ArmRatio when given, else what the leg's fixes have
// measured so far.
func (f *Follower) ArmRatio() float64 {
	if f.p.ArmRatio > 0 {
		return f.p.ArmRatio
	}
	start := f.p.ArmStart
	if start <= 0 {
		start = 1
	}
	return f.armLearn.ratio(math.Max(armRatioMin, math.Min(armRatioMax, start)))
}

// actor is where the actor stands for a fix's camera cam looking along
// fwd: the route's arm, times the player's ratio, ahead of the camera. The
// arm is the route's at the progress at; at < 0 means the progress is not
// known (the first fix, the first after an interruption), and the arm is
// then the route's where the fix falls between from and to.
func (f *Follower) actor(cam, fwd [3]float64, at, from, to float64) [3]float64 {
	ratio := f.ArmRatio()
	ahead := func(arm float64) [3]float64 {
		arm *= ratio
		return [3]float64{cam[0] + arm*fwd[0], cam[1] + arm*fwd[1], cam[2] + arm*fwd[2]}
	}
	if at >= 0 {
		return ahead(f.track.At(at).Arm)
	}
	// the camera is about an arm behind the actor along the route, which
	// is near enough to find the arm there; a second pass settles it
	pos := cam
	for range 2 {
		pr, ok := f.track.Project(pos, from, to)
		if !ok {
			break
		}
		pos = ahead(f.track.At(pr.L).Arm)
	}
	return pos
}

// Arm measures the camera's arm from the run's own fixes, the way a track
// measures the author's: how far the camera swung for the turns the view
// made, over the located fixes about a second apart. turns is the sum the
// measure rests on (sum(dF . dF)); with too few turns the arm is 0.
func (r Record) Arm() (arm, turns float64) {
	var t []float64
	var cam, fwd [][3]float64
	for _, x := range r.Fixes {
		if !x.Fix.Located() || len(x.Fix.Forward) != 3 || len(x.Fix.Position) != 3 {
			continue
		}
		t = append(t, float64(x.At.UnixNano())/1e9)
		cam = append(cam, [3]float64{x.Fix.Position[0], x.Fix.Position[1], x.Fix.Position[2]})
		fwd = append(fwd, [3]float64{x.Fix.Forward[0], x.Fix.Forward[1], x.Fix.Forward[2]})
	}
	// a live fix is noisier than a map's pose: only the larger turns count
	return armOf(armPairs(t, cam, fwd, 2*armMinTurn, nil))
}
