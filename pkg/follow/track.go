// Package follow repeats a route taught by a walkthrough video: at every
// point of the route it turns the live camera to the view the video's
// author had there, a little ahead, and moves forward (docs/video-route.md
// §6, teach and repeat). In a game where the actor moves where the camera
// looks, repeating the author's view repeats the author's movement: a dive
// is the author's camera pitched down, a turn the author's turn.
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
)

// Span gives a stretch of the route, by source-video seconds, a mode.
type Span struct {
	From, To float64
	Mode     Mode
}

// Pose is the author's camera at one point of the route, smoothed: L is the
// path length from the route's start, T the video time.
type Pose struct {
	L, T       float64
	Pos        [3]float64
	Yaw, Pitch float64 // Yaw unwrapped along the track
	Mode       Mode
}

// Track is the route to repeat, ordered by path length.
type Track struct {
	poses []Pose
}

// trackStep is the path length a track sample covers: the author's poses
// within it, standing still or not, average into one view.
const trackStep = 0.25

// NewTrack smooths the route's camera positions over ±smooth seconds,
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
		var n float64
		for _, q := range r {
			if math.Abs(q.T-p.T) <= smooth {
				n++
				for k := range raw[i].Pos {
					raw[i].Pos[k] += q.Position[k]
				}
			}
		}
		for k := range raw[i].Pos {
			raw[i].Pos[k] /= n
		}
		if i > 0 {
			raw[i].L = raw[i-1].L + dist(raw[i].Pos, raw[i-1].Pos)
		}
	}
	t := &Track{}
	for i := 0; i < len(raw); {
		j := i + 1
		for j < len(raw) && raw[j].L-raw[i].L < trackStep {
			j++
		}
		g := raw[i:j]
		var s Pose
		for _, p := range g {
			s.L, s.T, s.Yaw, s.Pitch = s.L+p.L, s.T+p.T, s.Yaw+p.Yaw, s.Pitch+p.Pitch
			for k := range s.Pos {
				s.Pos[k] += p.Pos[k]
			}
		}
		n := float64(len(g))
		s.L, s.T, s.Yaw, s.Pitch = s.L/n, s.T/n, s.Yaw/n, s.Pitch/n
		for k := range s.Pos {
			s.Pos[k] /= n
		}
		s.Mode = g[len(g)/2].Mode
		t.poses = append(t.poses, s)
		i = j
	}
	if len(t.poses) < 2 {
		return nil, errors.New("follow: the route does not move")
	}
	return t, nil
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
	out := Pose{L: l, T: a.T + u*(b.T-a.T), Yaw: a.Yaw + u*(b.Yaw-a.Yaw), Pitch: a.Pitch + u*(b.Pitch-a.Pitch), Mode: a.Mode}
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

func dist(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}
