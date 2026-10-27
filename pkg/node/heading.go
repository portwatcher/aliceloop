package node

import (
	"fmt"
	"image"
	"math"
)

// HeadingParams is AliceHeading: the facing a game draws as a marker on its
// HUD (a minimap's player arrow) read as whole degrees clockwise from up.
// The marker is the set of pixels inside ROI whose RGB lies within
// Lower..Upper. Its principal axis (the direction of greatest spread) is
// the arrow's axis, and the skew of the pixels along that axis says which
// end is the tip: an arrowhead is wide at its base and tapers to the tip,
// so its mass tails toward the tip. The hit's text is the degree, so a
// reading of kind number can gate a camera turn on it.
//
//	{"roi": [108, 72, 64, 64], "lower": [0, 160, 200], "upper": [110, 255, 255]}
type HeadingParams struct {
	ROI   [4]int `json:"roi"`
	Lower [3]int `json:"lower"`
	Upper [3]int `json:"upper"`
	// MinPixels and MaxPixels bound the marker's size (default 20 and 2000);
	// outside them the frame shows no readable marker and the node misses.
	MinPixels int `json:"min_pixels,omitempty"`
	MaxPixels int `json:"max_pixels,omitempty"`
}

const (
	defaultHeadingMinPixels = 20
	defaultHeadingMaxPixels = 2000
	// headingMinSkew is the least standardized skew along the axis that
	// still tells the tip from the base; a symmetric blob has none.
	headingMinSkew = 0.05
)

func (p HeadingParams) Validate() error {
	if p.ROI[0] < 0 || p.ROI[1] < 0 || p.ROI[2] <= 0 || p.ROI[3] <= 0 {
		return fmt.Errorf("%s roi needs a positive size at a nonnegative origin", Heading)
	}
	for i := range 3 {
		if p.Lower[i] < 0 || p.Upper[i] > 255 || p.Lower[i] > p.Upper[i] {
			return fmt.Errorf("%s colour bounds must satisfy 0 <= lower <= upper <= 255", Heading)
		}
	}
	if p.MinPixels < 0 || p.MaxPixels < 0 || p.maxPixels() < p.minPixels() {
		return fmt.Errorf("%s pixel bounds must be nonnegative with max_pixels >= min_pixels", Heading)
	}
	return nil
}

func (p HeadingParams) minPixels() int {
	if p.MinPixels > 0 {
		return p.MinPixels
	}
	return defaultHeadingMinPixels
}

func (p HeadingParams) maxPixels() int {
	if p.MaxPixels > 0 {
		return p.MaxPixels
	}
	return defaultHeadingMaxPixels
}

// HeadingReading is one read of the marker.
type HeadingReading struct {
	Degrees int `json:"degrees"`
	Pixels  int `json:"pixels"`
	Box     Box `json:"box"`
}

// Read locates the marker on img: the largest 8-connected blob of marker
// colour, so stray pixels of that colour elsewhere in the ROI (an icon, water)
// do not bend the axis. ok is false when the blob's pixel count is outside
// the bounds, or its pixels have no clear axis or tip.
func (p HeadingParams) Read(img image.Image) (HeadingReading, bool) {
	if img == nil {
		return HeadingReading{}, false
	}
	r := image.Rect(p.ROI[0], p.ROI[1], p.ROI[0]+p.ROI[2], p.ROI[1]+p.ROI[3]).Intersect(img.Bounds())
	var pts []headingPoint
	minX, minY, maxX, maxY := r.Max.X, r.Max.Y, r.Min.X-1, r.Min.Y-1
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			rgb := [3]int{int(cr >> 8), int(cg >> 8), int(cb >> 8)}
			inside := true
			for i := range 3 {
				if rgb[i] < p.Lower[i] || rgb[i] > p.Upper[i] {
					inside = false
					break
				}
			}
			if !inside {
				continue
			}
			pts = append(pts, headingPoint{float64(x), float64(y)})
		}
	}
	pts = largestComponent(pts)
	minX, minY, maxX, maxY = r.Max.X, r.Max.Y, r.Min.X-1, r.Min.Y-1
	for _, q := range pts {
		minX, minY, maxX, maxY = min(minX, int(q.x)), min(minY, int(q.y)), max(maxX, int(q.x)), max(maxY, int(q.y))
	}
	out := HeadingReading{Pixels: len(pts)}
	if len(pts) < p.minPixels() || len(pts) > p.maxPixels() {
		return out, false
	}
	out.Box = Box{X: minX, Y: minY, W: maxX - minX + 1, H: maxY - minY + 1}
	n := float64(len(pts))
	var mx, my float64
	for _, q := range pts {
		mx += q.x
		my += q.y
	}
	mx, my = mx/n, my/n
	var cxx, cxy, cyy float64
	for _, q := range pts {
		dx, dy := q.x-mx, q.y-my
		cxx, cxy, cyy = cxx+dx*dx, cxy+dx*dy, cyy+dy*dy
	}
	// The principal axis, then the signed third moment along it.
	theta := 0.5 * math.Atan2(2*cxy, cxx-cyy)
	ux, uy := math.Cos(theta), math.Sin(theta)
	var variance, skew float64
	for _, q := range pts {
		t := (q.x-mx)*ux + (q.y-my)*uy
		variance += t * t
		skew += t * t * t
	}
	variance /= n
	if variance < 1 {
		return out, false
	}
	skew /= n * math.Pow(variance, 1.5)
	if math.Abs(skew) < headingMinSkew {
		return out, false
	}
	if skew < 0 {
		ux, uy = -ux, -uy
	}
	deg := math.Atan2(ux, -uy) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	out.Degrees = int(math.Round(deg)) % 360
	return out, true
}

type headingPoint struct{ x, y float64 }

// largestComponent keeps the biggest 8-connected group of pixels.
func largestComponent(pts []headingPoint) []headingPoint {
	index := make(map[[2]int]int, len(pts))
	for i, q := range pts {
		index[[2]int{int(q.x), int(q.y)}] = i
	}
	seen := make([]bool, len(pts))
	var best []headingPoint
	for i := range pts {
		if seen[i] {
			continue
		}
		var group []headingPoint
		stack := []int{i}
		seen[i] = true
		for len(stack) > 0 {
			j := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			group = append(group, pts[j])
			x, y := int(pts[j].x), int(pts[j].y)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if k, ok := index[[2]int{x + dx, y + dy}]; ok && !seen[k] {
						seen[k] = true
						stack = append(stack, k)
					}
				}
			}
		}
		if len(group) > len(best) {
			best = group
		}
	}
	return best
}
