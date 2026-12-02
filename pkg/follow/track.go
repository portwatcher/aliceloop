// Package follow repeats a route taught by a walkthrough video: at every
// point of the route it turns the live camera to the view the video's
// author had there, a little ahead, and moves forward (docs/video-route.md
// §6, teach and repeat). In a game where the actor moves where the camera
// looks, repeating the author's view repeats the author's movement: a dive
// is the author's camera pitched down, a turn the author's turn.
//
// The route is the path of the actor, not of the camera that filmed it: the
// camera hangs an arm behind the actor and swings sideways with every turn
// of the view (arm.go).
//
// The follower keeps two estimates. Progress is how far along the route the
// actor is, in map units of path (not video time: an author who stands in
// a menu for half a minute adds no path), from 3D map fixes projected on
// the route and predicted between them. Orientation is where the camera
// looks: the last fix plus the mouse moves sent since its frame, so it
// stays known while the map cannot place a frame. A small correction turns
// the view back toward the route when the actor drifts off it.
//
// Positions are in the route map's frame (+Y up, -Z along the route), yaw
// in degrees to the right of -Z and pitch in degrees above the horizon.
package follow

import (
	"errors"
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// Mode is how the actor moves on a stretch of the route.
type Mode string

const (
	// Ground walks: forward moves along the camera's yaw only.
	Ground Mode = "ground"
	// Swim moves where the camera looks, pitch included, so the view's
	// pitch also steers the depth.
	Swim Mode = "swim"
	// Fly moves the same way in the air: the pitch steers the height. A
	// run that reaches a flown stretch from the ground taps the take-off
	// key once (RunOptions.TakeOff).
	Fly Mode = "fly"
)

// Pitched says the view's pitch steers the actor's height or depth.
func (m Mode) Pitched() bool { return m == Swim || m == Fly }

// Span gives a stretch of the route, by source-video seconds, a mode.
type Span struct {
	From, To float64
	Mode     Mode
}

// Pose is the author at one point of the route, smoothed: L is the path
// length from the route's start, T the video time. Pos is where the actor
// was, the point the camera turned about: Arm map units ahead of the camera
// along its view (Camera is the camera itself).
type Pose struct {
	L, T       float64
	Pos        [3]float64
	Arm        float64
	Yaw, Pitch float64 // Yaw unwrapped along the track
	Mode       Mode
	// Pace is the author's speed here in map units a second while moving:
	// time spent standing does not slow it.
	Pace float64
}

// Track is the route to repeat, ordered by path length.
type Track struct {
	poses []Pose
}

// trackStep is the path length a track sample covers: the author's poses
// within it, standing still or not, average into one view.
const trackStep = 0.25

// NewTrack measures the camera's arm along the route (arm.go), smooths the
// actor's positions, the arm ahead of the camera, over ±smooth seconds,
// measures the path along them and averages the author's views over every
// trackStep of path (yaw unwrapped first). Each sample takes the mode of
// the span its time falls in (Ground outside every span).
func NewTrack(route []map3d.RoutePose, spans []Span, smooth float64) (*Track, error) {
	if len(route) < 2 {
		return nil, errors.New("follow: the route needs at least two poses")
	}
	r := append([]map3d.RoutePose(nil), route...)
	sort.SliceStable(r, func(i, j int) bool { return r[i].T < r[j].T })
	raw := make([]Pose, len(r))
	times := make([]float64, len(r))
	cam, fwd := make([][3]float64, len(r)), make([][3]float64, len(r))
	// within is the mean of v over the poses within smooth seconds of pose i
	within := func(i int, v func(j int) [3]float64) [3]float64 {
		var sum [3]float64
		var n float64
		for j, q := range r {
			if math.Abs(q.T-r[i].T) <= smooth {
				x := v(j)
				n++
				for k := range sum {
					sum[k] += x[k]
				}
			}
		}
		for k := range sum {
			sum[k] /= n
		}
		return sum
	}
	prevYaw := 0.0
	for i, p := range r {
		yaw, pitch := ViewAngles(p.Forward)
		if i > 0 {
			yaw = prevYaw + Wrap(yaw-prevYaw)
		}
		prevYaw = yaw
		raw[i] = Pose{T: p.T, Yaw: yaw, Pitch: pitch, Mode: Ground}
		for _, s := range spans {
			if p.T >= s.From && p.T < s.To {
				raw[i].Mode = s.Mode
			}
		}
		times[i] = p.T
		cam[i] = within(i, func(j int) [3]float64 { return r[j].Position })
		fwd[i] = unit(within(i, func(j int) [3]float64 { return r[j].Forward }))
	}
	// the camera zooms as the actor enters water or takes off: a pair of
	// poses across that says nothing of the arm
	arm := arms(times, cam, fwd, func(i, j int) bool { return raw[i].Mode == raw[j].Mode })
	for i := range r {
		raw[i].Arm = arm[i]
		raw[i].Pos = within(i, func(j int) [3]float64 {
			f := unit(r[j].Forward)
			return [3]float64{r[j].Position[0] + arm[j]*f[0], r[j].Position[1] + arm[j]*f[1], r[j].Position[2] + arm[j]*f[2]}
		})
		if i > 0 {
			raw[i].L = raw[i-1].L + dist(raw[i].Pos, raw[i-1].Pos)
		}
	}
	pace := paces(raw)
	t := &Track{}
	for i := 0; i < len(raw); {
		j := i + 1
		for j < len(raw) && raw[j].L-raw[i].L < trackStep {
			j++
		}
		g := raw[i:j]
		gp := pace[i:j]
		var s Pose
		for _, p := range g {
			s.L, s.T, s.Yaw, s.Pitch, s.Arm = s.L+p.L, s.T+p.T, s.Yaw+p.Yaw, s.Pitch+p.Pitch, s.Arm+p.Arm
			for k := range s.Pos {
				s.Pos[k] += p.Pos[k]
			}
		}
		n := float64(len(g))
		s.L, s.T, s.Yaw, s.Pitch, s.Arm = s.L/n, s.T/n, s.Yaw/n, s.Pitch/n, s.Arm/n
		for k := range s.Pos {
			s.Pos[k] /= n
		}
		s.Mode = g[len(g)/2].Mode
		s.Pace = gp[len(gp)/2]
		t.poses = append(t.poses, s)
		i = j
	}
	if len(t.poses) < 2 {
		return nil, errors.New("follow: the route does not move")
	}
	return t, nil
}

// paceWindow is the path, in map units on each side of a pose, over which
// the author's pace there is measured.
const paceWindow = 1.5

// paces is the author's speed at each raw pose while moving: the path
// covered within paceWindow of it over the time spent on the steps that
// moved (a step slower than a fifth of the route's median speed is the
// author standing, turning or in a menu, and counts for nothing).
func paces(raw []Pose) []float64 {
	n := len(raw)
	speed := make([]float64, 0, n)
	for i := 1; i < n; i++ {
		if dt := raw[i].T - raw[i-1].T; dt > 0 && raw[i].L > raw[i-1].L {
			speed = append(speed, (raw[i].L-raw[i-1].L)/dt)
		}
	}
	out := make([]float64, n)
	if len(speed) == 0 {
		return out
	}
	sort.Float64s(speed)
	median := speed[len(speed)/2]
	for i := range out {
		var path, dur float64
		for j := 1; j < n; j++ {
			if raw[j].L < raw[i].L-paceWindow || raw[j-1].L > raw[i].L+paceWindow {
				continue
			}
			dl, dt := raw[j].L-raw[j-1].L, raw[j].T-raw[j-1].T
			if dt > 0 && dl/dt >= median/5 {
				path, dur = path+dl, dur+dt
			}
		}
		out[i] = median
		if dur > 0 {
			out[i] = path / dur
		}
	}
	return out
}

// Length is the track's path length; Start and End its first and last
// video times.
func (t *Track) Length() float64 { return t.poses[len(t.poses)-1].L }
func (t *Track) Start() float64  { return t.poses[0].T }
func (t *Track) End() float64    { return t.poses[len(t.poses)-1].T }

// LAt is the path length where the track reaches video time s.
func (t *Track) LAt(s float64) float64 {
	for _, p := range t.poses {
		if p.T >= s {
			return p.L
		}
	}
	return t.Length()
}

// At interpolates the author's pose at path length l, clamped to the track.
func (t *Track) At(l float64) Pose {
	p := t.poses
	if l <= p[0].L {
		return p[0]
	}
	if l >= p[len(p)-1].L {
		return p[len(p)-1]
	}
	i := sort.Search(len(p), func(i int) bool { return p[i].L > l }) - 1
	a, b := p[i], p[i+1]
	u := (l - a.L) / (b.L - a.L)
	out := Pose{L: l, T: a.T + u*(b.T-a.T), Yaw: a.Yaw + u*(b.Yaw-a.Yaw), Pitch: a.Pitch + u*(b.Pitch-a.Pitch), Mode: a.Mode,
		Pace: a.Pace + u*(b.Pace-a.Pace), Arm: a.Arm + u*(b.Arm-a.Arm)}
	for k := range out.Pos {
		out.Pos[k] = a.Pos[k] + u*(b.Pos[k]-a.Pos[k])
	}
	return out
}

// Projection is where a position falls on the track.
type Projection struct {
	L, T float64 // the path length and video time of the closest point
	// Offset is the distance to the track; Lateral its horizontal part
	// across the track's direction, positive to the right; Vertical the
	// height above the track.
	Offset, Lateral, Vertical float64
}

// Project finds the closest point of the track between path lengths from
// and to.
func (t *Track) Project(pos [3]float64, from, to float64) (Projection, bool) {
	best := Projection{Offset: math.Inf(1)}
	p := t.poses
	for i := 0; i+1 < len(p); i++ {
		a, b := p[i], p[i+1]
		if b.L < from || a.L > to {
			continue
		}
		var ab, ap [3]float64
		l := 0.0
		for k := range ab {
			ab[k], ap[k] = b.Pos[k]-a.Pos[k], pos[k]-a.Pos[k]
			l += ab[k] * ab[k]
		}
		u := 0.0
		if l > 0 {
			u = math.Max(0, math.Min(1, (ap[0]*ab[0]+ap[1]*ab[1]+ap[2]*ab[2])/l))
		}
		var q [3]float64
		for k := range q {
			q[k] = a.Pos[k] + u*ab[k]
		}
		if d := dist(pos, q); d < best.Offset {
			// across the direction of travel, horizontally
			fx, fz := ab[0], ab[2]
			if h := math.Hypot(fx, fz); h > 1e-9 {
				fx, fz = fx/h, fz/h
			} else {
				yaw := (a.Yaw + u*(b.Yaw-a.Yaw)) * math.Pi / 180
				fx, fz = math.Sin(yaw), -math.Cos(yaw)
			}
			rx, rz := -fz, fx // right of the direction
			best = Projection{L: a.L + u*(b.L-a.L), T: a.T + u*(b.T-a.T), Offset: d,
				Lateral: (pos[0]-q[0])*rx + (pos[2]-q[2])*rz, Vertical: pos[1] - q[1]}
		}
	}
	return best, !math.IsInf(best.Offset, 1)
}

// ViewAngles is the yaw (right of -Z) and pitch of a forward axis.
func ViewAngles(f [3]float64) (yaw, pitch float64) {
	yaw = math.Atan2(f[0], -f[2]) * 180 / math.Pi
	pitch = math.Asin(math.Max(-1, math.Min(1, f[1]))) * 180 / math.Pi
	return yaw, pitch
}

// Wrap brings an angle difference into [-180, 180).
func Wrap(d float64) float64 {
	d = math.Mod(d+180, 360)
	if d < 0 {
		d += 360
	}
	return d - 180
}

// unit is v at length 1 (v itself when it has none).
func unit(v [3]float64) [3]float64 {
	if n := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2]); n > 1e-12 {
		return [3]float64{v[0] / n, v[1] / n, v[2] / n}
	}
	return v
}

func dist(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}
