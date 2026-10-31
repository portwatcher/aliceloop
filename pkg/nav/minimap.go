package nav

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
)

// LocalizerMinimap names the minimap localizer (AliceNavigate's
// localizer kind "minimap").
const LocalizerMinimap = "minimap"

// FeatureHit is one feature-match result: the template's bounding box in
// scene pixels and the number of matched keypoints inside it.
type FeatureHit struct {
	Box   image.Rectangle
	Count int
}

// FeatureMatcher finds a template inside a scene by local features, best
// result first. Pure green (0,255,0) template pixels must be ignored. The
// Maa extension implements it with FeatureMatch and green_mask.
type FeatureMatcher interface {
	MatchFeatures(template, scene image.Image) ([]FeatureHit, error)
}

// FeatureMatcherFunc adapts a function, such as a closure over a Maa
// recognizer and its context, to FeatureMatcher.
type FeatureMatcherFunc func(template, scene image.Image) ([]FeatureHit, error)

func (f FeatureMatcherFunc) MatchFeatures(template, scene image.Image) ([]FeatureHit, error) {
	return f(template, scene)
}

// Minimap localizes in absolute world-map pixels without opening the map,
// the way BetterGI does: it crops the north-up minimap from every frame and
// feature-matches it against a block of a pre-baked world map around the
// previous fix, falling back to the whole map when the block misses. The
// minimap's center is the player, so the center of the matched box is the
// position. Heading is left to the tracker's displacement probe.
type Minimap struct {
	// Center and Radius describe the minimap circle in frame pixels. Pixels
	// outside Radius and inside Arrow (the player arrow) are masked green.
	Center        image.Point
	Radius, Arrow int
	// Map is the world map; positions are in its pixels.
	Map image.Image
	// Scale is map pixels per minimap pixel, used to reject boxes of the
	// wrong size; zero accepts any size.
	Scale float64
	// Block is the side of the map window searched around Previous; zero
	// searches the whole map every time.
	Block int
	// MinInliers rejects matches with fewer keypoints inside the box.
	MinInliers int
	Matcher    FeatureMatcher
	// Previous is the last fix, updated by Locate; nil means lost.
	Previous *Point
	// Match is the feature match behind the last fix: the minimap's box
	// on the map and its keypoints; nil after a miss.
	Match *FeatureHit
}

func (*Minimap) Name() string { return LocalizerMinimap }

func (m *Minimap) Locate(f Frame) (Fix, bool, error) {
	if f.Image == nil || m.Map == nil || m.Matcher == nil {
		return Fix{}, false, fmt.Errorf("minimap localizer needs a frame, a map and a matcher")
	}
	m.Match = nil
	tmpl := MinimapTemplate(f.Image, m.Center, m.Radius, m.Arrow)
	bounds := m.Map.Bounds()
	if m.Previous != nil && m.Block > 0 {
		at := image.Pt(int(math.Round(m.Previous.X)), int(math.Round(m.Previous.Y)))
		// A box clipped by the window edge is off center; one re-centered
		// retry covers a player who moved farther than half a block.
		for try := 0; try < 2; try++ {
			window := image.Rect(at.X-m.Block/2, at.Y-m.Block/2, at.X+m.Block/2, at.Y+m.Block/2).Intersect(bounds)
			hit, clipped, ok, err := m.search(tmpl, window)
			if err != nil {
				return Fix{}, false, err
			}
			if !ok {
				break
			}
			if !clipped {
				return m.fix(hit), true, nil
			}
			p := m.fixPoint(hit)
			at = image.Pt(int(math.Round(p.X)), int(math.Round(p.Y)))
		}
	}
	hit, clipped, ok, err := m.search(tmpl, bounds)
	if err != nil || !ok || clipped {
		return Fix{}, false, err
	}
	return m.fix(hit), true, nil
}

// fixPoint is the centre of the matched box: the player's map position.
func (*Minimap) fixPoint(hit FeatureHit) Point {
	return Point{X: float64(hit.Box.Min.X+hit.Box.Max.X) / 2, Y: float64(hit.Box.Min.Y+hit.Box.Max.Y) / 2}
}

func (m *Minimap) fix(hit FeatureHit) Fix {
	p := m.fixPoint(hit)
	m.Previous, m.Match = &p, &hit
	return Fix{Position: p, Absolute: true}
}

// search matches the template in one map window and returns the accepted
// hit in map pixels, and whether its box touched a window edge inside the
// map.
func (m *Minimap) search(tmpl image.Image, window image.Rectangle) (FeatureHit, bool, bool, error) {
	if window.Empty() {
		return FeatureHit{}, false, false, nil
	}
	scene := image.NewRGBA(image.Rect(0, 0, window.Dx(), window.Dy()))
	draw.Draw(scene, scene.Bounds(), m.Map, window.Min, draw.Src)
	hits, err := m.Matcher.MatchFeatures(tmpl, scene)
	if err != nil {
		return FeatureHit{}, false, false, err
	}
	side := float64(tmpl.Bounds().Dx())
	for _, h := range hits {
		if h.Count < m.MinInliers || h.Box.Empty() {
			continue
		}
		box := h.Box.Add(window.Min)
		mb := m.Map.Bounds()
		clipped := (box.Min.X <= window.Min.X && window.Min.X > mb.Min.X) || (box.Min.Y <= window.Min.Y && window.Min.Y > mb.Min.Y) ||
			(box.Max.X >= window.Max.X && window.Max.X < mb.Max.X) || (box.Max.Y >= window.Max.Y && window.Max.Y < mb.Max.Y)
		if !clipped && m.Scale > 0 && !sizeFits(box, side*m.Scale) {
			continue
		}
		return FeatureHit{Box: box, Count: h.Count}, clipped, true, nil
	}
	return FeatureHit{}, false, false, nil
}

// sizeFits accepts a square box within 20% of the expected side; RANSAC
// homographies that hit repeated texture come out skewed or mis-sized.
func sizeFits(box image.Rectangle, want float64) bool {
	w, h := float64(box.Dx()), float64(box.Dy())
	return math.Abs(w-want) <= .2*want && math.Abs(h-want) <= .2*want
}

var maskGreen = color.RGBA{G: 255, A: 255}

// MinimapTemplate crops the square around a circular minimap and paints the
// outside of the circle and the player arrow pure green, so FeatureMatch's
// green_mask matches only map texture.
func MinimapTemplate(img image.Image, center image.Point, radius, arrow int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, 2*radius, 2*radius))
	draw.Draw(out, out.Bounds(), img, center.Sub(image.Pt(radius, radius)), draw.Src)
	r2, a2 := radius*radius, arrow*arrow
	for y := 0; y < 2*radius; y++ {
		for x := 0; x < 2*radius; x++ {
			dx, dy := x-radius, y-radius
			if d := dx*dx + dy*dy; d >= r2 || d < a2 {
				out.SetRGBA(x, y, maskGreen)
			}
		}
	}
	return out
}
