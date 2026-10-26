package nav

import (
	"image"
	"image/color"
	"math"
	"math/rand"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Synthetic world: smooth value noise, so a minimap drawn at another scale
// still matches by pixel difference.
func syntheticMap(w, h int, seed int64) *image.RGBA {
	const cell = 10
	rng := rand.New(rand.NewSource(seed))
	gw, gh := w/cell+2, h/cell+2
	grid := make([][3]float64, gw*gh)
	for i := range grid {
		grid[i] = [3]float64{rng.Float64() * 255, rng.Float64() * 255, rng.Float64() * 255}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			gx, gy := float64(x)/cell, float64(y)/cell
			ix, iy := int(gx), int(gy)
			fx, fy := gx-float64(ix), gy-float64(iy)
			var c [3]uint8
			for k := 0; k < 3; k++ {
				a := grid[iy*gw+ix][k]*(1-fx) + grid[iy*gw+ix+1][k]*fx
				b := grid[(iy+1)*gw+ix][k]*(1-fx) + grid[(iy+1)*gw+ix+1][k]*fx
				c[k] = uint8(a*(1-fy) + b*fy)
			}
			img.SetRGBA(x, y, color.RGBA{c[0], c[1], c[2], 255})
		}
	}
	return img
}

// syntheticFrame draws a game frame whose minimap, centered at center with
// the given radius, shows the world map around player at 1/scale.
func syntheticFrame(world *image.RGBA, player [2]float64, center image.Point, radius int, scale float64) *image.RGBA {
	frame := syntheticMap(200, 160, 99)
	for dy := -radius; dy < radius; dy++ {
		for dx := -radius; dx < radius; dx++ {
			if dx*dx+dy*dy >= radius*radius {
				continue
			}
			c := color.RGBA{0, 230, 255, 255} // the player arrow
			if dx*dx+dy*dy >= 16 {
				c = world.RGBAAt(int(math.Round(player[0]+float64(dx)*scale)), int(math.Round(player[1]+float64(dy)*scale)))
			}
			frame.SetRGBA(center.X+dx, center.Y+dy, c)
		}
	}
	return frame
}

// scanMatcher stands in for Maa FeatureMatch: it knows the scale, scans
// every placement (including ones partly outside the scene), and clips the
// best box to the scene the way Maa clips to the ROI.
type scanMatcher struct {
	scale  float64
	calls  []image.Rectangle
	result func([]FeatureHit) []FeatureHit
}

func (s *scanMatcher) MatchFeatures(tmpl, scene image.Image) ([]FeatureHit, error) {
	t, sc := tmpl.(*image.RGBA), scene.(*image.RGBA)
	s.calls = append(s.calls, sc.Bounds())
	side := int(math.Round(float64(t.Bounds().Dx()) * s.scale))
	type px struct{ x, y int }
	var pts []px
	for y := 0; y < t.Bounds().Dy(); y += 2 {
		for x := 0; x < t.Bounds().Dx(); x += 2 {
			if t.RGBAAt(x, y) != maskGreen {
				pts = append(pts, px{x, y})
			}
		}
	}
	best, bestAt := math.Inf(1), image.Point{}
	b := sc.Bounds()
	for oy := -side / 2; oy < b.Dy()-side/2; oy++ {
		for ox := -side / 2; ox < b.Dx()-side/2; ox++ {
			var sum float64
			n := 0
			for _, p := range pts {
				x, y := ox+int(float64(p.x)*s.scale), oy+int(float64(p.y)*s.scale)
				if x < 0 || y < 0 || x >= b.Dx() || y >= b.Dy() {
					continue
				}
				a, c := t.RGBAAt(p.x, p.y), sc.RGBAAt(x, y)
				sum += math.Abs(float64(a.R)-float64(c.R)) + math.Abs(float64(a.G)-float64(c.G)) + math.Abs(float64(a.B)-float64(c.B))
				n++
			}
			if 2*n < len(pts) {
				continue
			}
			if v := sum / float64(n); v < best {
				best, bestAt = v, image.Pt(ox, oy)
			}
		}
	}
	var hits []FeatureHit
	if best < 30 {
		box := image.Rect(bestAt.X, bestAt.Y, bestAt.X+side, bestAt.Y+side).Intersect(b)
		hits = []FeatureHit{{Box: box, Count: 40}}
	}
	if s.result != nil {
		hits = s.result(hits)
	}
	return hits, nil
}

func minimapFixture(player [2]float64) (*image.RGBA, *image.RGBA, *Minimap, *scanMatcher) {
	world := syntheticMap(300, 300, 7)
	center := image.Pt(60, 60)
	frame := syntheticFrame(world, player, center, 20, 1.5)
	matcher := &scanMatcher{scale: 1.5}
	m := &Minimap{Center: center, Radius: 20, Arrow: 5, Map: world, Scale: 1.5, Block: 120, MinInliers: 10, Matcher: matcher}
	return world, frame, m, matcher
}

func near(t *testing.T, got recipe.Point, want [2]float64, tol float64) {
	t.Helper()
	if math.Hypot(got.X-want[0], got.Y-want[1]) > tol {
		t.Fatalf("fix %+v, want %v within %.1f", got, want, tol)
	}
}

func TestMinimapTemplateMasksOutsideAndArrow(t *testing.T) {
	_, frame, m, _ := minimapFixture([2]float64{150, 150})
	tmpl := MinimapTemplate(frame, m.Center, m.Radius, m.Arrow)
	if tmpl.Bounds() != image.Rect(0, 0, 40, 40) {
		t.Fatalf("template bounds %v", tmpl.Bounds())
	}
	for _, p := range []image.Point{{0, 0}, {39, 0}, {20, 20}, {22, 21}} {
		if tmpl.RGBAAt(p.X, p.Y) != maskGreen {
			t.Fatalf("pixel %v should be masked", p)
		}
	}
	if got, want := tmpl.RGBAAt(30, 20), frame.RGBAAt(70, 60); got != want {
		t.Fatalf("map pixel %v, want %v", got, want)
	}
}

func TestMinimapLocatesInBlockAroundPrevious(t *testing.T) {
	player := [2]float64{140, 170}
	_, frame, m, matcher := minimapFixture(player)
	m.Previous = &recipe.Point{X: 120, Y: 185}
	fix, ok, err := m.Locate(Frame{Image: frame})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	near(t, fix.Position, player, 1.5)
	if !fix.Absolute || fix.HeadingKnown {
		t.Fatalf("fix %+v should be absolute with heading left to the tracker", fix)
	}
	if len(matcher.calls) != 1 || matcher.calls[0].Dx() != 120 {
		t.Fatalf("searched %v, want one 120 px block", matcher.calls)
	}
	near(t, *m.Previous, player, 1.5)
}

func TestMinimapSearchesWholeMapWhenLost(t *testing.T) {
	player := [2]float64{230, 80}
	_, frame, m, matcher := minimapFixture(player)
	fix, ok, err := m.Locate(Frame{Image: frame})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	near(t, fix.Position, player, 1.5)
	if len(matcher.calls) != 1 || matcher.calls[0].Dx() != 300 {
		t.Fatalf("searched %v, want the whole map", matcher.calls)
	}
}

func TestMinimapRecentersWhenTheBoxIsClipped(t *testing.T) {
	player := [2]float64{150, 150}
	_, frame, m, matcher := minimapFixture(player)
	// The 60 px footprint pokes out of the 120 px window around (95,150).
	m.Previous = &recipe.Point{X: 95, Y: 150}
	fix, ok, err := m.Locate(Frame{Image: frame})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	near(t, fix.Position, player, 1.5)
	if len(matcher.calls) != 2 {
		t.Fatalf("want a clipped search and a re-centered one, got %v", matcher.calls)
	}
}

func TestMinimapFallsBackToWholeMapWhenTheBlockMisses(t *testing.T) {
	player := [2]float64{60, 240}
	_, frame, m, matcher := minimapFixture(player)
	m.Previous = &recipe.Point{X: 240, Y: 60}
	fix, ok, err := m.Locate(Frame{Image: frame})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	near(t, fix.Position, player, 1.5)
	if n := len(matcher.calls); n != 2 || matcher.calls[n-1].Dx() != 300 {
		t.Fatalf("want block then whole map, got %v", matcher.calls)
	}
}

func TestMinimapRejectsWeakAndMisSizedMatches(t *testing.T) {
	for name, edit := range map[string]func([]FeatureHit) []FeatureHit{
		"few inliers": func(h []FeatureHit) []FeatureHit {
			for i := range h {
				h[i].Count = 9
			}
			return h
		},
		"wrong scale": func(h []FeatureHit) []FeatureHit {
			for i := range h {
				h[i].Box.Max = h[i].Box.Min.Add(image.Pt(90, 90))
			}
			return h
		},
	} {
		player := [2]float64{150, 150}
		_, frame, m, matcher := minimapFixture(player)
		matcher.result = edit
		prev := recipe.Point{X: 140, Y: 145}
		m.Previous = &prev
		if fix, ok, err := m.Locate(Frame{Image: frame}); err != nil || ok {
			t.Fatalf("%s: accepted %+v (%v)", name, fix, err)
		}
		if *m.Previous != prev {
			t.Fatalf("%s: a rejected match moved Previous to %+v", name, *m.Previous)
		}
	}
}
