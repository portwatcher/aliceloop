// Package sim provides a deterministic physical world with independently tracked collections.
package sim

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type Driver struct {
	mu           sync.Mutex
	Position     nav.Point
	Heading      float64
	Waypoints    []nav.Waypoint
	Radius       float64
	ObstacleTick int
	ReverseTurns bool
	tick         int
	blocked      bool
	connected    bool
	collected    map[string]bool
	taps         []image.Point
	wheel        int
	jumps        int
	collisions   int
	gauge        int
	// obstacles stand on the path instead of the timed one (ObstacleTick);
	// blocking is 1 + the index of the one walked into, which a jump
	// clears, or 0.
	obstacles []obstacle
	blocking  int
	// slip is the fraction lost from the nth move; nil loses nothing.
	slip  func(move int) float64
	moves int
}

type obstacle struct {
	at      nav.Point
	radius  float64
	cleared bool
}
type hudFrame struct {
	*image.RGBA
	coords, prompt, gauge string
}

func New(ws []nav.Waypoint, radius float64) *Driver {
	return &Driver{Waypoints: append([]nav.Waypoint(nil), ws...), Radius: radius, ObstacleTick: 3, collected: map[string]bool{}, gauge: 80}
}
func (d *Driver) Name() string { return "sim" }
func (d *Driver) Connect(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.connected = true
	return nil
}
func (d *Driver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, nil, e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.advance(); err != nil {
		return nil, nil, err
	}
	prompt := ""
	for _, w := range d.Waypoints {
		if !d.collected[w.ID] && nav.Distance(d.Position, w.Point()) <= d.Radius {
			prompt = "[F] Open " + w.ID
			break
		}
	}
	f := &hudFrame{RGBA: image.NewRGBA(image.Rect(0, 0, 640, 360)), coords: fmt.Sprintf("(%.2f, %.2f, %.2f)", d.Position.X, d.Position.Y, d.Position.Z), prompt: prompt, gauge: fmt.Sprint(d.gauge)}
	draw.Draw(f, f.Bounds(), &image.Uniform{color.RGBA{16, 23, 35, 255}}, image.Point{}, draw.Src)
	drawer := font.Drawer{Dst: f, Src: image.NewUniform(color.RGBA{220, 235, 250, 255}), Face: basicfont.Face7x13}
	for i, text := range []string{f.coords, "AliceLoop deterministic 3D simulator", f.prompt, "Flight " + f.gauge + "%"} {
		drawer.Dot = fixed.P(12, 24+i*80)
		drawer.DrawString(text)
	}
	for _, w := range d.Waypoints {
		c := color.RGBA{241, 182, 66, 255}
		if d.collected[w.ID] {
			c = color.RGBA{65, 190, 135, 255}
		}
		x, y := int(w.X*7)+20, 330-int(w.Y*4)
		draw.Draw(f, image.Rect(x, y, x+6, y+6).Intersect(f.Bounds()), &image.Uniform{c}, image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	e := png.Encode(&b, f)
	return f, b.Bytes(), e
}

// advance moves the world clock by one capture; the timed obstacle
// appears at ObstacleTick.
func (d *Driver) advance() error {
	if !d.connected {
		return fmt.Errorf("simulator is disconnected")
	}
	d.tick++
	if d.tick == d.ObstacleTick {
		d.blocked = true
	}
	return nil
}

// Synthetic OCR returns the text rendered into this immutable frame, never live driver state.
func (d *Driver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if e := ctx.Err(); e != nil {
		return "", nil, e
	}
	f, ok := img.(*hudFrame)
	if !ok {
		return "", nil, fmt.Errorf("SimOCR requires a simulator HUD frame")
	}
	rect, e := bridge.PixelRect(img, r)
	if e != nil {
		return "", nil, e
	}
	text := f.prompt
	switch kind {
	case "ocr_coords":
		text = f.coords
	case "ocr_number":
		text = f.gauge
	case "yolo":
		text = f.prompt
	}
	return text, []bridge.TextBlock{{Text: text, Confidence: 1, X: rect.Min.X, Y: rect.Min.Y, W: rect.Dx(), H: rect.Dy()}}, nil
}
func (d *Driver) Tap(ctx context.Context, x, y int) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.taps = append(d.taps, image.Pt(x, y))
	for _, w := range d.Waypoints {
		if nav.Distance(d.Position, w.Point()) <= d.Radius {
			d.collected[w.ID] = true
		}
	}
	return nil
}
func (d *Driver) Taps() []image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]image.Point(nil), d.taps...)
}
func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	return d.MouseMoveRel(ctx, x2-x1, y2-y1)
}
func (d *Driver) KeyTap(ctx context.Context, key string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch strings.ToUpper(key) {
	case "SPACE":
		d.blocked = false
		d.jumps++
		if d.blocking > 0 {
			d.obstacles[d.blocking-1].cleared = true
			d.blocking = 0
		}
	case "5":
		d.gauge = 100
	case "F":
		for _, w := range d.Waypoints {
			if nav.Distance(d.Position, w.Point()) <= d.Radius {
				d.collected[w.ID] = true
			}
		}
	}
	return nil
}
func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.blocked {
		d.collisions++
		return nil
	}
	theta := d.Heading * math.Pi / 180
	scale := .02
	switch strings.ToUpper(key) {
	case "W":
	case "S":
		theta += math.Pi
	case "D":
		theta -= math.Pi / 2
		scale = .004
	case "A":
		theta += math.Pi / 2
		scale = .004
	default:
		return nil
	}
	dist := float64(ms) * scale
	if d.slip != nil {
		dist *= 1 - d.slip(d.moves)
	}
	d.moves++
	if len(d.obstacles) == 0 {
		d.moveTo(d.Position.X+math.Cos(theta)*dist, d.Position.Y+math.Sin(theta)*dist)
		return nil
	}
	// Walk in short steps and stop at the first obstacle in the way.
	from, n := d.Position, max(1, int(math.Ceil(dist/0.25)))
	for i := 1; i <= n; i++ {
		x, y := from.X+math.Cos(theta)*dist*float64(i)/float64(n), from.Y+math.Sin(theta)*dist*float64(i)/float64(n)
		if k := d.obstacleAt(x, y); k >= 0 {
			d.blocked, d.blocking = true, k+1
			return nil
		}
		d.moveTo(x, y)
	}
	return nil
}

func (d *Driver) moveTo(x, y float64) {
	d.Position.X, d.Position.Y = x, y
	d.Position.Z = math.Min(4, math.Max(0, (d.Position.X-24)/4))
}

// obstacleAt is the uncleared obstacle covering a ground point, or -1.
func (d *Driver) obstacleAt(x, y float64) int {
	for i, o := range d.obstacles {
		if !o.cleared && math.Hypot(x-o.at.X, y-o.at.Y) <= o.radius {
			return i
		}
	}
	return -1
}
func (d *Driver) KeyDown(ctx context.Context, key string) error {
	return d.KeyHold(ctx, key, 100)
}
func (d *Driver) KeyUp(ctx context.Context, _ string) error {
	return ctx.Err()
}
func (d *Driver) MouseMoveRel(ctx context.Context, dx, dy int) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	sign := 1.0
	if d.ReverseTurns {
		sign = -1
	}
	d.Heading = nav.NormalizeDegrees(d.Heading + float64(dx)/6*sign)
	return nil
}

// Wheel has no effect on the simulated world; Scrolled reports the net
// notches for tests.
func (d *Driver) Wheel(ctx context.Context, _ *image.Point, notches int) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wheel += notches
	return nil
}
func (d *Driver) Scrolled() int { d.mu.Lock(); defer d.mu.Unlock(); return d.wheel }
func (d *Driver) Close() error  { d.mu.Lock(); defer d.mu.Unlock(); d.connected = false; return nil }
func (d *Driver) Report() (collected, jumps, collisions int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.collected), d.jumps, d.collisions
}
