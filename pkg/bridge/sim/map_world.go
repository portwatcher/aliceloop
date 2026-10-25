package sim

import (
	"context"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// MapPOI is a place in a MapWorld: drawn on the map as an icon or a label,
// and showing Prompt in the world view within Radius.
type MapPOI struct {
	ID     string
	At     recipe.Point
	Label  string
	Prompt string
	// Done replaces the prompt once the POI was interacted with.
	Done   string
	Radius float64
}

// Rock blocks walking unless the actor jumped just before.
type Rock struct {
	At     recipe.Point
	Radius float64
}

// MapWorld is a ground-level game without a coordinate HUD, for the
// map_marker localizer. World coordinates run east (x) and south (y), so
// heading 0 is east and 90 south, as on a north-up map. W walks along the
// camera heading, mouse x turns it clockwise, Space lets the next 1.2 s of
// forward walking climb over rocks, and F interacts. M opens the full map,
// which centers on the player with a pan that changes on every opening;
// wheel notches change its zoom while it is open, and Escape closes it.
// The map draws the player as an opaque ring icon with a view cone and
// each POI as an icon or a text label.
type MapWorld struct {
	mu sync.Mutex
	lifecycle
	Player          recipe.Point
	Heading         float64
	DegreesPerPixel float64
	Speed           float64
	POIs            []MapPOI
	Rocks           []Rock
	// Cone draws the view cone; without it the heading must be probed.
	Cone      bool
	zoom      int
	mapOpen   bool
	opens     int
	airborne  int
	collided  int
	jumps     int
	interacts []string
}

var mapScales = []float64{.6, .8, 1, 1.25, 1.6}

const (
	mapW, mapH   = 640, 360
	coneColorHex = "#5ac8ff"
)

var (
	coneColor = color.RGBA{0x5a, 0xc8, 0xff, 255}
	iconBench = color.RGBA{236, 186, 64, 255}
)

// NewMapWorld places the player at the origin facing east, with the map at
// a zoom the recipe's open macro must reset.
func NewMapWorld(pois []MapPOI, rocks []Rock) *MapWorld {
	return &MapWorld{DegreesPerPixel: .2, Speed: .05, POIs: pois, Rocks: rocks, Cone: true, zoom: 3}
}

// MapPlayerTemplate is the player icon as drawn on the map at zoom 1.
func MapPlayerTemplate() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 11, 11))
	for y := 0; y < 11; y++ {
		for x := 0; x < 11; x++ {
			c := color.RGBA{24, 32, 64, 255}
			if d := math.Hypot(float64(x-5), float64(y-5)); d >= 3 && d <= 5 {
				c = color.RGBA{250, 250, 250, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// MapIconTemplate is the icon drawn for POIs without a label, such as a
// crafting bench.
func MapIconTemplate() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 13, 13))
	for y := 0; y < 13; y++ {
		for x := 0; x < 13; x++ {
			c := iconBench
			if x == 6 || y == 6 || x == 0 || y == 0 || x == 12 || y == 12 {
				c = color.RGBA{60, 40, 20, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func (w *MapWorld) Name() string { return "sim-map" }
func (w *MapWorld) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.connected = true
	return nil
}
func (w *MapWorld) Close() error { w.mu.Lock(); defer w.mu.Unlock(); w.connected = false; return nil }

func (w *MapWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.check(ctx); err != nil {
		return nil, nil, err
	}
	var f *textFrame
	if w.mapOpen {
		f = w.renderMap()
	} else {
		f = w.renderWorld()
	}
	b, err := f.encode()
	return f, b, err
}

// renderWorld draws ground that scrolls with the player and the prompt of
// a POI in range.
func (w *MapWorld) renderWorld() *textFrame {
	f := newTextFrame(mapW, mapH, color.RGBA{70, 104, 64, 255})
	ox, oy := int(w.Player.X*3)%40, int(w.Player.Y*3)%40
	for x := -40 - ox; x < mapW+40; x += 40 {
		f.fill(image.Rect(x, 180, x+3, mapH), color.RGBA{58, 88, 52, 255})
	}
	for y := 180 - oy; y < mapH; y += 40 {
		f.fill(image.Rect(0, y, mapW, y+2), color.RGBA{58, 88, 52, 255})
	}
	f.fill(image.Rect(0, 0, mapW, 180), color.RGBA{132, 178, 220, 255})
	if p := w.nearPOI(); p != nil {
		prompt := p.Prompt
		if w.done(p.ID) && p.Done != "" {
			prompt = p.Done
		}
		f.text(prompt, 280, 200, color.RGBA{255, 255, 255, 255})
	}
	return f
}

func (w *MapWorld) done(id string) bool {
	for _, i := range w.interacts {
		if i == id {
			return true
		}
	}
	return false
}

func (w *MapWorld) nearPOI() *MapPOI {
	for i := range w.POIs {
		if nav.Distance(w.Player, w.POIs[i].At) <= w.POIs[i].Radius {
			return &w.POIs[i]
		}
	}
	return nil
}

// renderMap draws the north-up map around the player at the current zoom.
func (w *MapWorld) renderMap() *textFrame {
	f := newTextFrame(mapW, mapH, color.RGBA{38, 70, 58, 255})
	for x := 0; x < mapW; x += 37 {
		f.fill(image.Rect(x, 0, x+1, mapH), color.RGBA{48, 84, 70, 255})
	}
	for y := 0; y < mapH; y += 29 {
		f.fill(image.Rect(0, y, mapW, y+1), color.RGBA{48, 84, 70, 255})
	}
	f.fill(image.Rect(0, 0, mapW, 30), color.RGBA{20, 26, 40, 255})
	f.text("MAP Mondstadt", 12, 9, color.RGBA{230, 230, 230, 255})
	scale := mapScales[w.zoom]
	cx := float64(mapW/2) + float64(w.opens*37%41-20)
	cy := float64(mapH/2) + float64(w.opens*23%31-15)
	px := func(p recipe.Point) image.Point {
		return image.Pt(int(math.Round(cx+(p.X-w.Player.X)*scale)), int(math.Round(cy+(p.Y-w.Player.Y)*scale)))
	}
	for _, rock := range w.Rocks {
		c, r := px(rock.At), int(rock.Radius*scale)
		f.fill(image.Rect(c.X-r, c.Y-r, c.X+r, c.Y+r), color.RGBA{90, 90, 84, 255})
	}
	// The cone lies under the icons, as on a real map.
	me := px(w.Player)
	if w.Cone {
		for r := 9.0; r <= 26; r += .5 {
			for a := w.Heading - 30; a <= w.Heading+30; a++ {
				s, c := math.Sincos(a * math.Pi / 180)
				f.Set(me.X+int(math.Round(r*c)), me.Y+int(math.Round(r*s)), coneColor)
			}
		}
	}
	for _, p := range w.POIs {
		at := px(p.At)
		if p.Label != "" {
			width := 7 * len([]rune(p.Label))
			f.text(p.Label, at.X-width/2, at.Y-6, color.RGBA{255, 240, 200, 255})
			continue
		}
		drawIcon(f, MapIconTemplate(), at)
	}
	drawIcon(f, MapPlayerTemplate(), me)
	return f
}

func drawIcon(f *textFrame, icon image.Image, center image.Point) {
	b := icon.Bounds()
	at := center.Sub(image.Pt(b.Dx()/2, b.Dy()/2))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			f.Set(at.X+x, at.Y+y, icon.At(b.Min.X+x, b.Min.Y+y))
		}
	}
}

func (w *MapWorld) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return recognizeText(ctx, img, r)
}

func (w *MapWorld) Tap(ctx context.Context, _, _ int) error { return ctx.Err() }
func (w *MapWorld) Swipe(ctx context.Context, _, _, _, _, _ int) error {
	return ctx.Err()
}

func (w *MapWorld) KeyTap(ctx context.Context, key string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.check(ctx); err != nil {
		return err
	}
	switch strings.ToUpper(key) {
	case "M":
		if !w.mapOpen {
			w.mapOpen = true
			w.opens++
		}
	case "ESC":
		w.mapOpen = false
	case "SPACE":
		if !w.mapOpen {
			w.airborne = 1200
			w.jumps++
		}
	case "F":
		if p := w.nearPOI(); p != nil && !w.mapOpen {
			w.interacts = append(w.interacts, p.ID)
		}
	}
	return nil
}

// KeyHold walks; rocks stop the walk at their edge, except for the first
// 1.2 s of forward walking after a jump, which climbs over them.
func (w *MapWorld) KeyHold(ctx context.Context, key string, ms int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.check(ctx); err != nil {
		return err
	}
	if w.mapOpen {
		return nil
	}
	theta, forward := w.Heading, false
	switch strings.ToUpper(key) {
	case "W":
		forward = true
	case "S":
		theta += 180
	case "D":
		theta += 90
	case "A":
		theta -= 90
	default:
		return nil
	}
	s, c := math.Sincos(theta * math.Pi / 180)
	for step := 0; step < ms; step += 10 {
		next := recipe.Point{X: w.Player.X + c*w.Speed*10, Y: w.Player.Y + s*w.Speed*10}
		climbing := forward && w.airborne > 0
		if !climbing && w.blocked(next) {
			w.collided++
			return nil
		}
		if climbing {
			w.airborne -= 10
		}
		w.Player = next
	}
	return nil
}

func (w *MapWorld) blocked(p recipe.Point) bool {
	for _, r := range w.Rocks {
		if nav.Distance(p, r.At) < r.Radius {
			return true
		}
	}
	return false
}

func (w *MapWorld) MouseMoveRel(ctx context.Context, dx, _ int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.check(ctx); err != nil {
		return err
	}
	if !w.mapOpen {
		w.Heading = nav.NormalizeDegrees(w.Heading + float64(dx)*w.DegreesPerPixel)
	}
	return nil
}

// Wheel zooms the open map: positive notches zoom out.
func (w *MapWorld) Wheel(ctx context.Context, _ *image.Point, notches int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.check(ctx); err != nil {
		return err
	}
	if w.mapOpen {
		w.zoom = max(0, min(len(mapScales)-1, w.zoom-notches))
	}
	return nil
}

// MapReport is what a scenario verifies: interactions, collisions, jumps and
// how often the map was opened.
type MapReport struct {
	Interacts  []string
	Collisions int
	Jumps      int
	MapOpens   int
}

func (w *MapWorld) Report() MapReport {
	w.mu.Lock()
	defer w.mu.Unlock()
	return MapReport{Interacts: append([]string(nil), w.interacts...), Collisions: w.collided, Jumps: w.jumps, MapOpens: w.opens}
}

// ConeColor is the view cone's color for recipes.
func ConeColor() string { return coneColorHex }
