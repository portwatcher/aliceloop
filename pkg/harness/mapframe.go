package harness

import (
	"fmt"
	"math"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// FramePoint is one landmark of map_frame_fit: a world coordinate (from a
// route or the task) and the world-map pixel it lies at (from a
// feature_match or template_match hit on the map, or a position the user
// typed). Note says where both came from.
type FramePoint struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	PX   float64 `json:"px"`
	PY   float64 `json:"py"`
	Note string  `json:"note"`
}

// FrameFit is a fitted map frame and how well it reproduces its points.
type FrameFit struct {
	Frame node.MapFrame
	// ScaleX and ScaleY are the separate fits' pixels per unit; y's sign
	// chose the y axis.
	ScaleX, ScaleY float64
	// Residuals are each point's distance, in map pixels, from where the
	// frame puts its coordinate.
	Residuals []float64
	RMS, Max  float64
}

// fitMapFrame fits pixel = origin + coordinate × scale (MapFrame.Pixel) to
// two or more landmarks by least squares. The x and y scales are first
// fitted apart: x must grow to the east of the image, y's sign picks
// y_axis (down when pixels grow with y, up otherwise), and the two
// magnitudes must agree within tolerance (relative), since a map frame has
// one scale. The frame is then fitted with that common scale.
func fitMapFrame(points []FramePoint, tolerance float64) (FrameFit, error) {
	if len(points) < 2 {
		return FrameFit{}, fmt.Errorf("a map frame needs at least two landmarks, got %d", len(points))
	}
	for i, p := range points {
		for _, v := range []float64{p.X, p.Y, p.PX, p.PY} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return FrameFit{}, fmt.Errorf("points[%d] has a nonfinite value", i)
			}
		}
	}
	sx, okx := slope(points, func(p FramePoint) (float64, float64) { return p.X, p.PX })
	sy, oky := slope(points, func(p FramePoint) (float64, float64) { return p.Y, p.PY })
	if !okx || !oky {
		return FrameFit{}, fmt.Errorf("the landmarks must differ in x and in y, or the scale of one axis is unknown")
	}
	if !(sx > 0) {
		return FrameFit{}, fmt.Errorf("map pixels decrease as x grows (x scale %.4g): a map frame cannot mirror x", sx)
	}
	if !(sy != 0) {
		return FrameFit{}, fmt.Errorf("map pixels do not change with y: the y scale is zero")
	}
	if d := math.Abs(sx-math.Abs(sy)) / ((sx + math.Abs(sy)) / 2); d > tolerance {
		return FrameFit{}, fmt.Errorf("the x scale %.4g and the y scale %.4g px per unit disagree by %.1f%%, over the %.1f%% tolerance: check the landmarks", sx, math.Abs(sy), 100*d, 100*tolerance)
	}
	sign, axis := 1.0, "down"
	if sy < 0 {
		sign, axis = -1, "up"
	}
	n := float64(len(points))
	var mx, my, mpx, mpy float64
	for _, p := range points {
		mx, my, mpx, mpy = mx+p.X/n, my+sign*p.Y/n, mpx+p.PX/n, mpy+p.PY/n
	}
	var num, den float64
	for _, p := range points {
		dx, dy := p.X-mx, sign*p.Y-my
		num += dx*(p.PX-mpx) + dy*(p.PY-mpy)
		den += dx*dx + dy*dy
	}
	scale := num / den
	fit := FrameFit{Frame: node.MapFrame{OriginX: mpx - scale*mx, OriginY: mpy - scale*my, Scale: scale, YAxis: axis}, ScaleX: sx, ScaleY: sy}
	var sq float64
	for _, p := range points {
		px, py := fit.Frame.Pixel(p.X, p.Y)
		r := math.Hypot(px-p.PX, py-p.PY)
		fit.Residuals = append(fit.Residuals, r)
		sq += r * r
		fit.Max = max(fit.Max, r)
	}
	fit.RMS = math.Sqrt(sq / n)
	return fit, nil
}

// slope is the least-squares slope of v against u, false when u does not
// vary.
func slope(points []FramePoint, uv func(FramePoint) (float64, float64)) (float64, bool) {
	n := float64(len(points))
	var mu, mv float64
	for _, p := range points {
		u, v := uv(p)
		mu, mv = mu+u/n, mv+v/n
	}
	var num, den float64
	for _, p := range points {
		u, v := uv(p)
		num += (u - mu) * (v - mv)
		den += (u - mu) * (u - mu)
	}
	if den < 1e-12 {
		return 0, false
	}
	return num / den, true
}
