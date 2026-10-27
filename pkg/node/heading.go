package node

import (
	"fmt"
	"image"
	"math"
	"sort"
)

// HeadingParams is AliceHeading: the facing a game draws as a marker on its
// HUD (a minimap's player arrow) read as whole degrees clockwise from up.
// The marker is the set of pixels inside ROI whose RGB lies within
// Lower..Upper; its centroid and its apex (the pixels farthest from the
// centroid) give the direction. The hit's text is the degree, so a reading
// of kind number can gate a camera turn on it.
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
	// headingApexPixels is how many of the farthest pixels form the apex.
	headingApexPixels = 6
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

// Read locates the marker on img. ok is false when the marker's pixel count
// is outside the bounds or the apex is not distinct from the centroid.
func (p HeadingParams) Read(img image.Image) (HeadingReading, bool) {
	if img == nil {
		return HeadingReading{}, false
	}
	r := image.Rect(p.ROI[0], p.ROI[1], p.ROI[0]+p.ROI[2], p.ROI[1]+p.ROI[3]).Intersect(img.Bounds())
	type pt struct{ x, y int }
	var pts []pt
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
			pts = append(pts, pt{x, y})
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
		}
	}
	out := HeadingReading{Pixels: len(pts)}
	if len(pts) < p.minPixels() || len(pts) > p.maxPixels() {
		return out, false
	}
	out.Box = Box{X: minX, Y: minY, W: maxX - minX + 1, H: maxY - minY + 1}
	var sx, sy float64
	for _, q := range pts {
		sx += float64(q.x)
		sy += float64(q.y)
	}
	mx, my := sx/float64(len(pts)), sy/float64(len(pts))
	sort.Slice(pts, func(i, j int) bool {
		return math.Hypot(float64(pts[i].x)-mx, float64(pts[i].y)-my) > math.Hypot(float64(pts[j].x)-mx, float64(pts[j].y)-my)
	})
	n := min(headingApexPixels, len(pts))
	var ax, ay float64
	for _, q := range pts[:n] {
		ax += float64(q.x)
		ay += float64(q.y)
	}
	ax, ay = ax/float64(n)-mx, ay/float64(n)-my
	if math.Hypot(ax, ay) < 1 {
		return out, false
	}
	deg := math.Atan2(ax, -ay) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	out.Degrees = int(math.Round(deg)) % 360
	return out, true
}
