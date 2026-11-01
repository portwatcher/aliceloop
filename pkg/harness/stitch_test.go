package harness

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// texture is a map with edges to correlate on: scattered rectangles in
// random colours over a tinted ground.
func texture(w, h int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{120, 110, 90, 255}}, image.Point{}, draw.Src)
	for range w * h / 300 {
		c := color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
		x, y := rng.Intn(w), rng.Intn(h)
		draw.Draw(img, image.Rect(x, y, x+4+rng.Intn(24), y+4+rng.Intn(24)), &image.Uniform{c}, image.Point{}, draw.Src)
	}
	return img
}

func TestMeasureShiftFindsTheTranslationOrRefuses(t *testing.T) {
	world := texture(900, 600, 7)
	at := func(img image.Image, x, y int) plane { return grayPlane(img, image.Rect(x, y, x+400, y+240)) }
	a := at(world, 300, 200)
	for _, want := range [][2]int{{0, 0}, {-170, 0}, {90, -60}, {250, 150}} {
		// The view moved by -want, so content moved by +want.
		s, err := measureShift(a, at(world, 300-want[0], 200-want[1]), .9)
		if err != nil || s.DX != want[0] || s.DY != want[1] || s.Score < .99 {
			t.Fatalf("shift %v: %+v %v", want, s, err)
		}
	}
	// Another place altogether: the best shift is a false peak, refused.
	if s, err := measureShift(a, at(texture(900, 600, 99), 300, 200), .9); err == nil {
		t.Fatalf("a jump without overlap measured %+v", s)
	}
	flat := image.NewRGBA(image.Rect(0, 0, 400, 240))
	draw.Draw(flat, flat.Bounds(), &image.Uniform{color.RGBA{20, 60, 140, 255}}, image.Point{}, draw.Src)
	if _, err := measureShift(grayPlane(flat, flat.Bounds()), grayPlane(flat, flat.Bounds()), .9); err == nil {
		t.Fatal("a flat sea measured a shift")
	}
	// Stripes repeat every 40 px: several shifts correlate alike.
	stripes := image.NewRGBA(image.Rect(0, 0, 800, 240))
	for x := 0; x < 800; x++ {
		c := color.RGBA{30, 30, 30, 255}
		if x%40 < 20 {
			c = color.RGBA{220, 220, 220, 255}
		}
		draw.Draw(stripes, image.Rect(x, 0, x+1, 240), &image.Uniform{c}, image.Point{}, draw.Src)
	}
	if _, err := measureShift(at(stripes, 0, 0), at(stripes, 60, 0), .9); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("stripes: %v", err)
	}
}

// mapFake shows a world map through a 640×360 window: the map area roi
// pans when dragged, clamped at the world's edges as a game's map is, and
// the rest of the frame is HUD. jumpAt teleports the view on that drag.
type mapFake struct {
	*fakeBackend
	world  *image.RGBA
	view   image.Point
	drags  int
	jumpAt int
}

var stitchROI = image.Rect(40, 30, 600, 330)

func (m *mapFake) Capture(context.Context) (image.Image, error) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{16, 23, 35, 255}}, image.Point{}, draw.Src)
	draw.Draw(img, stitchROI, m.world, m.view.Add(stitchROI.Min), draw.Src)
	return img, nil
}

func (m *mapFake) Drag(_ context.Context, x1, y1, x2, y2, _ int) error {
	m.drags++
	m.view = m.view.Sub(image.Pt(x2-x1, y2-y1))
	if m.drags == m.jumpAt {
		m.view = image.Pt(700, 450)
	}
	m.view.X = max(0, min(m.view.X, m.world.Bounds().Dx()-640))
	m.view.Y = max(0, min(m.view.Y, m.world.Bounds().Dy()-360))
	return nil
}

func (m *mapFake) Recognize(context.Context, image.Image, recipe.Recognition) (Recognized, error) {
	return Recognized{}, nil
}

func (m *mapFake) Classify(context.Context, image.Image) (string, error) { return "unknown", nil }

// inputReady is a cook whose start screen was classified, so input tools
// are enabled.
func inputReady(t *testing.T) (*fixture, *Build) {
	f, b := started(t)
	for _, step := range MenuChainScript()[3:6] {
		for _, sc := range step.Calls {
			if c := call(t, b, sc.Name, sc.Args); c.Refused || c.Failed {
				t.Fatalf("%s: %s", sc.Name, c.Result)
			}
		}
	}
	if b.S.StartScreenSeen == "" {
		t.Fatal("start screen not seen")
	}
	return f, b
}

func stitchArgs(id string, pans ...[2]int) StitchArgs {
	return StitchArgs{ID: id, ROI: [4]int{stitchROI.Min.X, stitchROI.Min.Y, stitchROI.Dx(), stitchROI.Dy()}, From: [2]int{320, 180},
		Pans: pans, MS: 300, SettleMS: 0, MinScore: .9}
}

func TestMapStitchComposesMeasuredFrames(t *testing.T) {
	f, b := inputReady(t)
	world := texture(1400, 800, 11)
	m := &mapFake{fakeBackend: f.fake, world: world, view: image.Pt(100, 100)}
	b.backend = m
	inputs := b.S.Counters.Inputs
	// The third pan hits the map's east edge: the view moves 160 px, not
	// the 250 the drag asked for, and the canvas follows the measurement.
	c := call(t, b, "map_stitch", stitchArgs("aion_world", [2]int{-250, 0}, [2]int{-250, 0}, [2]int{-250, 0}, [2]int{0, -140}, [2]int{250, 0}))
	if c.Refused || c.Failed {
		t.Fatalf("map_stitch: %s", c.Result)
	}
	if b.S.Counters.Inputs != inputs+5 {
		t.Fatalf("inputs %d, want %d", b.S.Counters.Inputs, inputs+5)
	}
	if !strings.Contains(c.Result, `"drag":[-250,0],"shift":[-160,0]`) || !strings.Contains(c.Result, `"shift":[0,-140]`) {
		t.Fatalf("result %s", c.Result)
	}
	views := []image.Point{{100, 100}, {350, 100}, {600, 100}, {760, 100}, {760, 240}, {510, 240}}
	l, err := recipe.Load(b.S.RecipeDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.WorldMap("aion_world")
	if err != nil {
		t.Fatal(err)
	}
	// The canvas's top-left is the world pixel of the union's corner.
	corner := image.Pt(100, 100).Add(stitchROI.Min)
	if want := image.Rect(0, 0, 760+stitchROI.Max.X-corner.X, 240+stitchROI.Max.Y-corner.Y); got.Bounds() != want {
		t.Fatalf("canvas %v, want %v", got.Bounds(), want)
	}
	checked := 0
	for _, v := range views {
		r := stitchROI.Add(v)
		for y := r.Min.Y; y < r.Max.Y; y += 3 {
			for x := r.Min.X; x < r.Max.X; x += 3 {
				if got.At(x-corner.X, y-corner.Y) != color.Color(world.RGBAAt(x, y)) {
					t.Fatalf("canvas pixel of world %d,%d differs", x, y)
				}
				checked++
			}
		}
	}
	att := l.Attachments[len(l.Attachments)-1]
	if att.Kind != recipe.KindWorldMap || att.Path != "attachments/aion_world.png" || !strings.Contains(att.Source, "frames img-") {
		t.Fatalf("attachment %+v", att)
	}
	shown := b.S.Images[len(b.S.Images)-1]
	if shown.Live || shown.Source != "stitch:aion_world" || shown.Width != got.Bounds().Dx() {
		t.Fatalf("stored canvas %+v", shown)
	}
	if checked == 0 || m.drags != 5 {
		t.Fatalf("%d pixels checked, %d drags", checked, m.drags)
	}
}

func TestMapStitchRefusesAnUnmeasurablePan(t *testing.T) {
	f, b := inputReady(t)
	m := &mapFake{fakeBackend: f.fake, world: texture(1400, 800, 5), view: image.Pt(100, 100), jumpAt: 2}
	b.backend = m
	c := call(t, b, "map_stitch", stitchArgs("aion_world", [2]int{-200, 0}, [2]int{-200, 0}, [2]int{-200, 0}))
	if !c.Refused || !strings.Contains(c.Result, "pan 1") || !strings.Contains(c.Result, "unmeasurable") || m.drags != 2 {
		t.Fatalf("a jump: %s (%d drags)", c.Result, m.drags)
	}
	if _, err := os.Stat(filepath.Join(b.S.RecipeDir, "attachments", "aion_world.png")); !os.IsNotExist(err) {
		t.Fatalf("a refused stitch wrote the map: %v", err)
	}
	if slices.ContainsFunc(b.recipe.Attachments, func(a recipe.Attachment) bool { return a.ID == "aion_world" }) {
		t.Fatal("a refused stitch registered the map")
	}
	// A pan leaving roi and more pans than inputs left are refused before
	// any input.
	m.drags = 0
	if c = call(t, b, "map_stitch", stitchArgs("aion_world", [2]int{-400, 0})); !c.Refused || m.drags != 0 {
		t.Fatalf("a drag out of roi: %s", c.Result)
	}
	b.S.Counters.Inputs = b.caps.MaxInputs - 1
	if c = call(t, b, "map_stitch", stitchArgs("aion_world", [2]int{-100, 0}, [2]int{-100, 0})); !c.Refused || m.drags != 0 {
		t.Fatalf("over the input cap: %s", c.Result)
	}
}

// menuThenMap shows the menu until the start screen was seen, then the map.
type menuThenMap struct {
	*mapFake
	seen func() bool
}

func (m *menuThenMap) Capture(ctx context.Context) (image.Image, error) {
	if m.seen() {
		return m.mapFake.Capture(ctx)
	}
	return m.fakeBackend.Capture(ctx)
}

func (m *menuThenMap) Recognize(ctx context.Context, img image.Image, r recipe.Recognition) (Recognized, error) {
	if m.seen() {
		return m.mapFake.Recognize(ctx, img, r)
	}
	return m.fakeBackend.Recognize(ctx, img, r)
}

func (m *menuThenMap) Classify(ctx context.Context, img image.Image) (string, error) {
	if m.seen() {
		return m.mapFake.Classify(ctx, img)
	}
	return m.fakeBackend.Classify(ctx, img)
}

// Every tool that counts against --max-inputs ends the cook when it reaches
// the cap, instead of leaving it running with every input refused.
func TestInputCapEndsTheCookWhateverToolReachedIt(t *testing.T) {
	cases := map[string]ScriptCall{
		"click":      {"click", ClickArgs{X: 66, Y: 96}},
		"drag":       {"drag", DragArgs{X: 300, Y: 200, X2: 340, Y2: 260, MS: 300}},
		"map_stitch": {"map_stitch", stitchArgs("aion_world", [2]int{-100, 0})},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			steps := append(MenuChainScript()[:6:6], ScriptStep{Calls: []ScriptCall{input}}, ScriptStep{Calls: []ScriptCall{{"screenshot", Empty{}}}})
			f := newFixture(t, steps)
			caps := DefaultCaps()
			caps.MaxInputs = 1
			b := f.open(caps, 50, "", "responses")
			b.backend = &menuThenMap{mapFake: &mapFake{fakeBackend: f.fake, world: texture(1400, 800, 5), view: image.Pt(100, 100)}, seen: func() bool { return b.S.StartScreenSeen != "" }}
			status, err := b.Run(context.Background())
			if err != nil || status != StatusCapped || b.S.Cap != CapInputs || b.S.Counters.Inputs != 1 {
				t.Fatalf("status %s/%s (%v), inputs %d: %s\n%s", status, b.S.Cap, err, b.S.Counters.Inputs, b.S.Reason, f.log.String())
			}
			if len(b.S.Rounds) != 7 {
				t.Fatalf("%d rounds: the cook went on after the cap", len(b.S.Rounds))
			}
		})
	}
}

func TestDragIsGuardedLikeAClick(t *testing.T) {
	f, b := inputReady(t)
	inputs := b.S.Counters.Inputs
	if c := call(t, b, "drag", DragArgs{X: 300, Y: 200, X2: 510, Y2: 26, MS: 300}); !c.Refused || !strings.Contains(c.Result, "补充树脂") {
		t.Fatalf("a drag ending on the purchase: %s", c.Result)
	}
	if c := call(t, b, "drag", DragArgs{X: 300, Y: 200, X2: 900, Y2: 200, MS: 300}); !c.Refused || !strings.Contains(c.Result, "outside") {
		t.Fatalf("a drag off the frame: %s", c.Result)
	}
	if c := call(t, b, "drag", DragArgs{X: 300, Y: 200, X2: 340, Y2: 260, MS: 300}); c.Refused || c.Failed {
		t.Fatalf("drag: %s", c.Result)
	}
	if !slices.Contains(f.fake.keys, "drag 300,200>340,260") || b.S.Counters.Inputs != inputs+1 {
		t.Fatalf("keys %v, inputs %d", f.fake.keys, b.S.Counters.Inputs)
	}
}
