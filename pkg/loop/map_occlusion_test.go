package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type occlusionWorld struct {
	e                    *Engine
	base, player, target *image.RGBA
	goal                 *recipe.NavigateGoal
	at                   time.Time
	box                  image.Rectangle
}

func newOcclusionWorld() occlusionWorld {
	rng := rand.New(rand.NewSource(74))
	base := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			base.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(150)), uint8(rng.Intn(150)), uint8(rng.Intn(150)), 255})
		}
	}
	target, player := image.NewRGBA(image.Rect(0, 0, 24, 24)), image.NewRGBA(image.Rect(0, 0, 36, 36))
	for y := 3; y < 21; y++ {
		for x := 3; x < 21; x++ {
			v := uint8(210 + (x*7+y*3)%40)
			target.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	for y := 2; y < 34; y++ {
		for x := 2; x < 34; x++ {
			player.SetRGBA(x, y, color.RGBA{20, 210, 250, 255})
		}
	}
	box := image.Rect(312, 240, 336, 264)
	draw.Draw(base, box, target, image.Point{}, draw.Over)
	r := &recipe.Recipe{Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"player": {Type: "template", Rect: [4]float64{0, 0, 1, 1}, Threshold: .99},
		"target": {Type: "template", Rect: [4]float64{0, 0, 1, 1}, Threshold: .99},
	}}, Navigation: recipe.Navigation{Map: &recipe.MapView{Player: "player", TargetOcclusion: &recipe.MapTargetOcclusion{MaxFixes: 2, MaxAgeMS: 30000}}}}
	e := &Engine{Recipe: r, templates: map[string]image.Image{"player": player, "target": target}, nav: &navLoop{r: r}}
	return occlusionWorld{e: e, base: base, player: player, target: target, goal: &recipe.NavigateGoal{Target: recipe.TargetMapPOI, POI: "target"}, at: time.Unix(100, 0), box: box}
}

func (w occlusionWorld) frame(delta, playerAt image.Point, direct bool) mapObservation {
	im := image.NewRGBA(w.base.Bounds())
	draw.Draw(im, im.Bounds(), w.base, delta.Mul(-1), draw.Src)
	pb := w.player.Bounds().Add(playerAt)
	draw.Draw(im, pb, w.player, image.Point{}, draw.Over)
	f := mapObservation{Frame: nav.Frame{Image: im, Readings: map[string]string{"player": "match 1.0"}, Blocks: map[string][]bridge.TextBlock{
		"player": {{Text: "player", Confidence: 1, X: pb.Min.X, Y: pb.Min.Y, W: pb.Dx(), H: pb.Dy()}},
	}}}
	if direct {
		b := w.box.Add(delta)
		f.Readings["target"] = "match 1.0"
		f.Blocks["target"] = []bridge.TextBlock{{Text: "target", Confidence: 1, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}}
	}
	return f
}

func TestMapTargetOcclusionTracksAgainstDirectAnchorAndExpires(t *testing.T) {
	w := newOcclusionWorld()
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if problem, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); err != nil || problem != "" {
		t.Fatalf("anchor: %s %v", problem, err)
	}
	anchor := w.e.nav.mapAnchor
	for i, delta := range []image.Point{{-8, -3}, {-13, -5}} {
		current := w.frame(delta, image.Pt(298, 235), false)
		problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Duration(i+1)*time.Second))
		if err != nil || problem != "" {
			t.Fatalf("track %d: %s %v", i, problem, err)
		}
		if got := textBlockBox(current.Blocks["target"][0]); got != w.box.Add(delta) {
			t.Fatalf("drifting target: %v want %v", got, w.box.Add(delta))
		}
		if !strings.HasPrefix(current.Readings["target"], "tracked anchor_capture 1 ") || w.e.nav.mapAnchor != anchor || anchor.image != direct.Image {
			t.Fatalf("inferred frame replaced anchor or hid evidence: %q", current.Readings["target"])
		}
	}
	current := w.frame(image.Pt(-13, -5), image.Pt(298, 235), false)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(3*time.Second))
	if err != nil || !strings.Contains(problem, "expired") || len(current.Blocks["target"]) != 0 {
		t.Fatalf("tracking exceeded fix cap: %s %v", problem, err)
	}
}

func TestMapTargetOcclusionFailsWithoutFreshEvidence(t *testing.T) {
	for _, kind := range []string{"no anchor", "no player", "missing uncovered target", "expired age"} {
		t.Run(kind, func(t *testing.T) {
			w := newOcclusionWorld()
			if kind != "no anchor" {
				direct := w.frame(image.Point{}, image.Pt(250, 240), true)
				if p, e := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); p != "" || e != nil {
					t.Fatal(p, e)
				}
			}
			playerAt := image.Pt(298, 235)
			if kind == "missing uncovered target" {
				playerAt = image.Pt(250, 240)
			}
			current := w.frame(image.Pt(-8, -3), playerAt, false)
			if kind == "missing uncovered target" {
				draw.Draw(current.Image.(draw.Image), w.box.Add(image.Pt(-8, -3)), image.NewUniform(color.Black), image.Point{}, draw.Src)
			}
			if kind == "no player" {
				delete(current.Blocks, "player")
			}
			when := w.at.Add(time.Second)
			if kind == "expired age" {
				when = w.at.Add(31 * time.Second)
			}
			problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, when)
			if err != nil || problem == "" || len(current.Blocks["target"]) != 0 {
				t.Fatalf("unsafe tracking: %s %v", problem, err)
			}
		})
	}
}

func TestMapTargetOcclusionRejectsAmbiguousDirectAnchor(t *testing.T) {
	w := newOcclusionWorld()
	draw.Draw(w.base, w.target.Bounds().Add(image.Pt(420, 350)), w.target, image.Point{}, draw.Over)
	frame := w.frame(image.Point{}, image.Pt(250, 240), true)
	problem, err := w.e.trackMapTarget(context.Background(), &frame, w.goal, w.at)
	if err != nil || !strings.Contains(problem, "unambiguous") || w.e.nav.mapAnchor != nil {
		t.Fatalf("ambiguous anchor accepted: %s %v", problem, err)
	}
}

func TestMapTargetOcclusionIncludesRegistrationTimeInLifetime(t *testing.T) {
	w := newOcclusionWorld()
	w.e.Recipe.Navigation.Map.TargetOcclusion.MaxAgeMS = 1
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if p, e := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); p != "" || e != nil {
		t.Fatal(p, e)
	}
	current := w.frame(image.Pt(-8, -3), image.Pt(298, 235), false)
	problem, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(500*time.Microsecond))
	if err != nil || !strings.Contains(problem, "expired during") || len(current.Blocks["target"]) != 0 || w.e.nav.mapAnchor.tracked != 0 {
		t.Fatalf("registration extended anchor lifetime: %s %v", problem, err)
	}
}

func TestMapTargetOcclusionDoesNotApplyToOtherNavigationTargets(t *testing.T) {
	for _, goal := range []*recipe.NavigateGoal{nil, {Target: recipe.TargetWaypoints}, {Target: recipe.TargetHUDMarker}} {
		w := newOcclusionWorld()
		frame := mapObservation{}
		if problem, err := w.e.trackMapTarget(context.Background(), &frame, goal, w.at); problem != "" || err != nil || w.e.nav.mapSequence != 0 {
			t.Fatalf("POI tracking affected another target: %s %v", problem, err)
		}
	}
}
