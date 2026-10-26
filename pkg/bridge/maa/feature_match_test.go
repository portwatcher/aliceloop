package maa

import (
	"bufio"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	_ "image/png"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// featureRuntime connects controller-free recognition to a bundle that holds
// no images: every template arrives through MaaResourceOverrideImage.
func featureRuntime(t *testing.T) *LocalOCR {
	t.Helper()
	lib := os.Getenv("ALICELOOP_MAA_TEST_LIB")
	if lib == "" {
		t.Skip("set ALICELOOP_MAA_TEST_LIB to exercise Maa FeatureMatch")
	}
	bundle := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bundle, "pipeline"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "pipeline", "default.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := FindLibrary("", lib)
	if err != nil {
		t.Fatal(err)
	}
	d := &Driver{}
	if d.lib, err = openLibrary(path); err != nil {
		t.Fatal(err)
	}
	if d.a, err = loadAPI(d.lib); err != nil {
		t.Fatal(err)
	}
	if err = d.bindResource(context.Background(), bundle); err != nil {
		d.Close()
		t.Fatal(err)
	}
	o := &LocalOCR{d: d}
	t.Cleanup(func() { o.Close() })
	return o
}

// Maa caches templates by name; each call must still see its own template.
func TestInstalledRuntimeFeatureMatchUsesEachTemplate(t *testing.T) {
	o := featureRuntime(t)
	rng := rand.New(rand.NewSource(3))
	scene := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for i := 0; i < 900; i++ {
		c := color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
		x, y := rng.Intn(640), rng.Intn(480)
		draw.Draw(scene, image.Rect(x, y, x+4+rng.Intn(24), y+4+rng.Intn(24)), &image.Uniform{c}, image.Point{}, draw.Src)
	}
	for _, at := range []image.Point{{60, 50}, {400, 260}, {60, 50}} {
		want := image.Rectangle{Min: at, Max: at.Add(image.Pt(160, 160))}
		tmpl := image.NewRGBA(image.Rect(0, 0, 160, 160))
		draw.Draw(tmpl, tmpl.Bounds(), scene, at, draw.Src)
		boxes, err := o.FeatureMatch(context.Background(), tmpl, scene, FeatureParams{})
		if err != nil {
			t.Fatal(err)
		}
		if len(boxes) == 0 || boxes[0].Count < 20 || math.Hypot(float64(boxes[0].Min.X-want.Min.X), float64(boxes[0].Min.Y-want.Min.Y)) > 3 {
			t.Fatalf("template at %v matched %+v", at, boxes)
		}
	}
}

// minimapPair is a world frame and the map frame captured just before it.
// The game centers the opened map on the player, so the map marker is
// where the minimap's center belongs.
type minimapPair struct {
	run, mapPath, worldPath string
	player                  recipe.Point
}

// minimapPairs reads saved navigation runs: each map_fix event followed by a
// tick event at the same instant, before any input.
func minimapPairs(t *testing.T, root string) []minimapPair {
	events, _ := filepath.Glob(filepath.Join(root, "overnight", "*", "events.jsonl"))
	var out []minimapPair
	for _, path := range events {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		var pending *minimapPair
		for sc.Scan() {
			var e struct {
				Kind, Screenshot string
				State            struct {
					Blocks []struct {
						Text       string
						X, Y, W, H int
					} `json:"text_blocks"`
				}
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			dir := filepath.Dir(path)
			if e.Kind == "map_fix" && e.Screenshot != "" {
				pending = nil
				for _, b := range e.State.Blocks {
					if b.Text == "player_marker" {
						pending = &minimapPair{run: filepath.Base(dir), mapPath: filepath.Join(dir, e.Screenshot),
							player: recipe.Point{X: float64(b.X) + float64(b.W)/2, Y: float64(b.Y) + float64(b.H)/2}}
					}
				}
				continue
			}
			if e.Kind == "tick" && pending != nil && e.Screenshot != "" {
				pending.worldPath = filepath.Join(dir, e.Screenshot)
				out = append(out, *pending)
			}
			pending = nil
		}
		f.Close()
	}
	return out
}

func decodeRGBA(t *testing.T, path string) *image.RGBA {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
}

// Reproduces the spike's best configuration on saved Genshin frames
// (1600x900): SIFT, green_mask over the outside of the circle and the
// arrow, a block around the previous fix. Without a pre-baked world map the
// map frame captured at the same position stands in for it.
func TestInstalledRuntimeMinimapLocalizer(t *testing.T) {
	root := os.Getenv("ALICELOOP_MINIMAP_DATA")
	if root == "" {
		t.Skip("set ALICELOOP_MINIMAP_DATA to a folder of saved Genshin navigation runs")
	}
	o := featureRuntime(t)
	pairs := minimapPairs(t, root)
	if len(pairs) == 0 {
		t.Fatal("no map_fix/tick pairs found")
	}
	matcher := nav.FeatureMatcherFunc(func(tmpl, scene image.Image) ([]nav.FeatureHit, error) {
		boxes, err := o.FeatureMatch(context.Background(), tmpl, scene, FeatureParams{GreenMask: true})
		hits := make([]nav.FeatureHit, len(boxes))
		for i, b := range boxes {
			hits[i] = nav.FeatureHit{Box: b.Rectangle, Count: b.Count}
		}
		return hits, err
	})
	var errs []float64
	var total time.Duration
	for _, p := range pairs {
		// Map frames come at two zoom levels: the city (1.3 map px per
		// minimap px) and the domain approach (3.9).
		scale := 1.3
		if strings.HasPrefix(p.run, "stage-d") {
			scale = 3.9
		}
		footprint := int(156 * scale)
		loc := &nav.Minimap{Center: image.Pt(140, 104), Radius: 78, Arrow: 14, Map: decodeRGBA(t, p.mapPath), Scale: scale,
			Block: footprint + 200, MinInliers: 20, Matcher: matcher, Previous: &recipe.Point{X: p.player.X + 40, Y: p.player.Y - 30}}
		start := time.Now()
		fix, ok, err := loc.Locate(nav.Frame{Image: decodeRGBA(t, p.worldPath)})
		total += time.Since(start)
		if err != nil || !ok {
			t.Fatalf("%s %s: no fix (%v)", p.run, filepath.Base(p.worldPath), err)
		}
		e := math.Hypot(fix.Position.X-p.player.X, fix.Position.Y-p.player.Y)
		if e > 5 {
			t.Errorf("%s %s: fix %+v, map marker %+v (%.1f px)", p.run, filepath.Base(p.worldPath), fix.Position, p.player, e)
		}
		errs = append(errs, e)
	}
	sort.Float64s(errs)
	t.Logf("%d fixes: median error %.1f px, max %.1f px, mean %.0f ms per fix", len(errs), errs[len(errs)/2], errs[len(errs)-1], float64(total.Milliseconds())/float64(len(errs)))
}
