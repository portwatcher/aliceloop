package sim

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"golang.org/x/image/font"
)

// PatrolRoute is the patrol's three pickups in world units, the last two
// up the slope that starts at X 24.
func PatrolRoute() []nav.Waypoint {
	return []nav.Waypoint{{ID: "cube_altamia_01", X: 24}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4}, {ID: "ore_mithril_01", X: 58, Z: 4}}
}

// HUDUnit is a world coordinate as the patrol HUD prints it: tenths,
// offset by 1000, so OCR reads plain digits.
func HUDUnit(v float64) int { return int(math.Round(v*10)) + 1000 }

// PatrolWorld is the Driver's patrol as Maa sees a real HUD: the position
// printed with a real font in HUD units, and key holds that move for the
// time a key was actually down, as a game does.
type PatrolWorld struct {
	*Driver
	mu       sync.Mutex
	face     font.Face
	contrast float64
	seed     uint64
	dropouts *Dropouts
	repeat   repeater
	down     map[string]time.Time
	rec      Record
}

// NewPatrolWorld builds the patrol under p drawn from seed. Without
// obstacles the world keeps the Driver's timed one.
func NewPatrolWorld(p Perturbations, seed uint64, face FaceFunc) (*PatrolWorld, error) {
	if err := p.Validate(WorldPatrol); err != nil {
		return nil, err
	}
	d := New(PatrolRoute(), 4)
	w := &PatrolWorld{Driver: d, seed: seed, dropouts: p.Dropouts, down: map[string]time.Time{}}
	if o := p.Obstacles; o != nil {
		d.ObstacleTick = 0
		radius := o.Radius
		if radius == 0 {
			radius = 1.5
		}
		r := stream(seed, "obstacles")
		legs := append([]nav.Waypoint{{}}, d.Waypoints...)
		for range o.Count {
			k := r.IntN(len(legs) - 1)
			a, b, t := legs[k], legs[k+1], 0.25+r.Float64()/2
			at := nav.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
			d.obstacles = append(d.obstacles, obstacle{at: at, radius: radius})
			w.rec.Obstacles = append(w.rec.Obstacles, fmt.Sprintf("(%.1f, %.1f) r%.1f", at.X, at.Y, radius))
		}
	}
	if s := p.Slip; s != nil {
		d.slip = func(move int) float64 { return s.Max * unit(seed, "slip", move) }
	}
	if p.Latency != nil {
		w.repeat.every = p.Latency.Frames
	}
	size := float64(HUDFontSize)
	if r := p.Render; r != nil {
		if r.FontSize > 0 {
			size = r.FontSize
		}
		w.contrast = r.Contrast
	}
	if face != nil {
		f, err := face(size)
		if err != nil {
			return nil, err
		}
		w.face = f
	}
	return w, nil
}

var hudBackground = color.RGBA{16, 23, 35, 255}

// Screencap advances the world one capture and prints the position, unless
// the frame is a dropout or the latency serves the last one again.
func (w *PatrolWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	w.rec.Frames++
	if img, b, ok := w.repeat.cached(); ok {
		w.rec.StaleFrames++
		return img, b, nil
	}
	d := w.Driver
	d.mu.Lock()
	err := d.advance()
	p := d.Position
	d.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	f := newTextFrameFace(640, 360, hudBackground, w.face)
	if w.dropouts != nil && unit(w.seed, "dropouts", w.rec.Frames) < w.dropouts.Rate {
		w.rec.Dropouts++
	} else {
		// The baseline sits at y 32 whatever the face, as on a fixed HUD.
		top := 32 - f.face.Metrics().Ascent.Ceil()
		f.text(fmt.Sprintf("X %d  Y %d  Z %d", HUDUnit(p.X), HUDUnit(p.Y), HUDUnit(p.Z)), 16, top, fade(color.RGBA{230, 240, 250, 255}, hudBackground, w.contrast))
	}
	b, err := f.encode()
	if err == nil {
		w.repeat.store(f, b)
	}
	return f, b, err
}

// RecognizeROI reads the HUD text inside the ROI.
func (w *PatrolWorld) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return recognizeText(ctx, img, r)
}

func (w *PatrolWorld) KeyDown(ctx context.Context, key string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down[key] = time.Now()
	return ctx.Err()
}

func (w *PatrolWorld) KeyUp(ctx context.Context, key string) error {
	w.mu.Lock()
	at, ok := w.down[key]
	delete(w.down, key)
	w.mu.Unlock()
	if !ok {
		return nil
	}
	return w.Driver.KeyHold(ctx, key, int(time.Since(at).Milliseconds()))
}

// Record is what the patrol did.
func (w *PatrolWorld) Record() Record {
	w.mu.Lock()
	r := w.rec
	w.mu.Unlock()
	r.Obstacles = append([]string(nil), r.Obstacles...)
	r.Collected, r.Jumps, r.Collisions = w.Driver.Report()
	r.Waypoints = len(w.Driver.Waypoints)
	r.Taps = len(w.Driver.Taps())
	return r
}

// Reached is every waypoint collected.
func (w *PatrolWorld) Reached() bool {
	collected, _, _ := w.Driver.Report()
	return collected == len(w.Driver.Waypoints)
}
