package sim

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type vec3 struct{ X, Y, Z float64 }

func (a vec3) add(b vec3) vec3    { return vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a vec3) sub(b vec3) vec3    { return vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a vec3) mul(k float64) vec3 { return vec3{a.X * k, a.Y * k, a.Z * k} }
func (a vec3) dot(b vec3) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a vec3) norm() float64      { return math.Sqrt(a.dot(a)) }
func toVec(p recipe.Point) vec3   { return vec3{p.X, p.Y, p.Z} }
func rotate(a, b vec3, deg float64) (vec3, vec3) {
	s, c := math.Sincos(deg * math.Pi / 180)
	return a.mul(c).add(b.mul(s)), b.mul(c).sub(a.mul(s))
}

// Space is a free-flight game with a navigation marker on the HUD, for the
// hud_marker target and free_6dof steering. The ship keeps an orientation
// basis (forward, right, up). Mouse x yaws, mouse y pitches (up pitches
// up), Q and E roll left and right while held, W thrusts, S reverses and
// D strafes. The station's marker is a magenta square at its projection
// through a 90° field of view, pinned to the screen edge when off screen or
// behind; the distance readout sits under the crosshair, and "[F] DOCK"
// appears within DockRadius. Flying into the debris field snags the ship
// until it reverses once.
type Space struct {
	mu sync.Mutex
	lifecycle
	Pos              vec3
	Station          vec3
	DegreesPerPixel  float64
	RollDegPerSecond float64
	Speed            float64
	DockRadius       float64
	Debris           vec3
	DebrisRadius     float64
	f, r, u          vec3
	snagged, freed   bool
	snags, docked    int
	rolls            int
}

var markerColor = color.RGBA{255, 60, 220, 255}

// MarkerColor is the HUD marker's color for recipes.
func MarkerColor() string { return "#ff3cdc" }

// NewSpace starts at the origin facing +Z with the station off to the side.
func NewSpace(station, debris recipe.Point, debrisRadius float64) *Space {
	return &Space{Station: toVec(station), Debris: toVec(debris), DebrisRadius: debrisRadius, DegreesPerPixel: .25, RollDegPerSecond: 120, Speed: .4, DockRadius: 60, f: vec3{0, 0, 1}, r: vec3{1, 0, 0}, u: vec3{0, 1, 0}}
}

func (s *Space) Name() string { return "sim-space" }
func (s *Space) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected = true
	return nil
}
func (s *Space) Close() error { s.mu.Lock(); defer s.mu.Unlock(); s.connected = false; return nil }

func (s *Space) distance() float64 { return s.Station.sub(s.Pos).norm() }

// project places the station on screen, pinned to the edges when it is off
// screen or behind the ship.
func (s *Space) project() image.Point {
	d := s.Station.sub(s.Pos)
	x, y, z := d.dot(s.r), d.dot(s.u), d.dot(s.f)
	const cx, cy, focal = mapW / 2, mapH / 2, mapW / 2
	if z > 1 {
		px, py := cx+x/z*focal, cy-y/z*focal
		if px >= 6 && px <= mapW-6 && py >= 6 && py <= mapH-6 {
			return image.Pt(int(math.Round(px)), int(math.Round(py)))
		}
		x, y = px-cx, cy-py
	} else if math.Hypot(x, y) < 1e-6 {
		x, y = 0, -1
	}
	// Scale the direction onto the edge rectangle.
	k := math.Min((cx-6)/math.Max(math.Abs(x), 1e-9), (cy-6)/math.Max(math.Abs(y), 1e-9))
	return image.Pt(int(math.Round(cx+x*k)), int(math.Round(cy-y*k)))
}

func (s *Space) Screencap(ctx context.Context) (image.Image, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, nil, err
	}
	f := newTextFrame(mapW, mapH, color.RGBA{6, 8, 20, 255})
	for i := 0; i < 90; i++ {
		x, y := (i*97+int(s.f.X*400))%mapW, (i*61+int(s.f.Y*400))%mapH
		f.Set((x+mapW)%mapW, (y+mapH)%mapH, color.RGBA{180, 180, 200, 255})
	}
	at := s.project()
	f.fill(image.Rect(at.X-4, at.Y-4, at.X+5, at.Y+5), markerColor)
	f.text(fmt.Sprintf("%.0f m", s.distance()), 296, 320, color.RGBA{200, 230, 255, 255})
	if s.distance() <= s.DockRadius {
		f.text("[F] DOCK", 292, 200, color.RGBA{255, 255, 255, 255})
	}
	b, err := f.encode()
	return f, b, err
}

func (s *Space) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return recognizeText(ctx, img, r)
}
func (s *Space) Tap(ctx context.Context, _, _ int) error            { return ctx.Err() }
func (s *Space) Swipe(ctx context.Context, _, _, _, _, _ int) error { return ctx.Err() }
func (s *Space) KeyTap(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return err
	}
	if strings.EqualFold(key, "F") && s.distance() <= s.DockRadius {
		s.docked++
	}
	return nil
}

func (s *Space) KeyHold(ctx context.Context, key string, ms int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return err
	}
	switch strings.ToUpper(key) {
	case "W":
		for step := 0; step < ms; step += 10 {
			if s.snagged {
				return nil
			}
			s.Pos = s.Pos.add(s.f.mul(s.Speed * 10))
			if !s.freed && s.Pos.sub(s.Debris).norm() < s.DebrisRadius {
				s.snagged = true
				s.snags++
			}
		}
	case "S":
		s.Pos = s.Pos.sub(s.f.mul(s.Speed * float64(ms) / 2))
		if s.snagged {
			s.snagged, s.freed = false, true
		}
	case "D":
		s.Pos = s.Pos.add(s.r.mul(s.Speed * float64(ms) / 2))
	case "E", "Q":
		deg := s.RollDegPerSecond * float64(ms) / 1000
		if strings.EqualFold(key, "Q") {
			deg = -deg
		}
		// Rolling right lowers the right wing: right turns toward -up.
		s.r, s.u = rotate(s.r, s.u.mul(-1), deg)
		s.u = s.u.mul(-1)
		s.rolls++
	}
	return nil
}

// MouseMoveRel yaws right for positive dx and pitches up for negative dy.
func (s *Space) MouseMoveRel(ctx context.Context, dx, dy int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return err
	}
	s.f, s.r = rotate(s.f, s.r, float64(dx)*s.DegreesPerPixel)
	s.f, s.u = rotate(s.f, s.u, -float64(dy)*s.DegreesPerPixel)
	return nil
}

// SpaceReport is what a scenario verifies.
type SpaceReport struct {
	Distance float64
	Docked   int
	Snags    int
	Rolls    int
}

func (s *Space) Report() SpaceReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SpaceReport{Distance: s.distance(), Docked: s.docked, Snags: s.snags, Rolls: s.rolls}
}
