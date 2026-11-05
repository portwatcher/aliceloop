package node

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"
)

var anchorMagenta = color.RGBA{255, 0, 255, 255}

// anchorOffset is from the anchor glyph's top-left to the circle's centre.
var anchorOffset = [2]int{32, 32}

// drawAnchor paints the HUD element that moves with the minimap: an 8 px
// magenta square up and left of the circle.
func drawAnchor(img *image.RGBA, center image.Point) {
	at := center.Sub(image.Pt(anchorOffset[0], anchorOffset[1]))
	for y := at.Y; y < at.Y+8; y++ {
		for x := at.X; x < at.X+8; x++ {
			img.SetRGBA(x, y, anchorMagenta)
		}
	}
}

// FindTemplate stands in for Maa's TemplateMatch of the anchor: the box of
// the magenta pixels.
func (m *minimapLeg) FindTemplate(img image.Image, template string, _ float64) (image.Rectangle, bool, error) {
	m.anchors++
	if template != "minimap_frame.png" {
		return image.Rectangle{}, false, nil
	}
	var box image.Rectangle
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if color.RGBAModel.Convert(img.At(x, y)) == anchorMagenta {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box, !box.Empty(), nil
}

func anchoredPatrol(hud func(int) image.Point) (Route, NavigateParams, *minimapLeg) {
	route, p, io := minimapPatrol("down", false)
	spec := *p.Localizer.Minimap
	spec.Anchor = &MinimapAnchor{Template: "minimap_frame.png", Offset: anchorOffset}
	p.Localizer.Minimap = &spec
	io.spec, io.hud = spec, hud
	return route, p, io
}

// The player moved the minimap before the leg: the anchor found at the
// leg's start puts the circle where it is now.
func TestMinimapAnchorFindsAMovedHUDAtTheStart(t *testing.T) {
	route, p, io := anchoredPatrol(func(int) image.Point { return image.Pt(200, 100) })
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil || len(got.Reached) != 3 {
		t.Fatalf("leg: %v, reached %v", err, got.Reached)
	}
	for _, s := range got.Steps {
		if s.Lost {
			t.Fatalf("a lost step with the anchor found at the start: %+v", s)
		}
	}
	if io.anchors != 1 {
		t.Fatalf("anchored %d times, want once at the start", io.anchors)
	}
	// Without the anchor the circle stays at the recipe's pixels and the
	// leg never localizes.
	route, p, io = anchoredPatrol(func(int) image.Point { return image.Pt(200, 100) })
	p.Localizer.Minimap.Anchor, p.MaxSteps = nil, 8
	if _, err := RunLeg(context.Background(), p, route, io, nil); err == nil || io.commands != 0 {
		t.Fatalf("an unanchored leg on a moved HUD: %v after %d inputs", err, io.commands)
	}
}

// The minimap moves mid-leg: after after_lost frames without a fix the leg
// anchors again and walks on.
func TestMinimapAnchorFollowsTheHUDAfterLostFrames(t *testing.T) {
	route, p, io := anchoredPatrol(func(n int) image.Point {
		if n >= 6 {
			return image.Pt(200, 100)
		}
		return image.Pt(250, 60)
	})
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil || len(got.Reached) != 3 {
		t.Fatalf("leg: %v, reached %v", err, got.Reached)
	}
	lost := 0
	for _, s := range got.Steps {
		if s.Lost {
			lost++
		}
	}
	if lost != 3 || io.anchors != 2 {
		t.Fatalf("lost %d frames and anchored %d times, want 3 and 2", lost, io.anchors)
	}
}

func TestMinimapAnchorValidates(t *testing.T) {
	_, p, _ := anchoredPatrol(nil)
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.MaxLost = p.Localizer.Minimap.Anchor.afterLost()
	if err := p.Validate(); err == nil {
		t.Fatal("a leg that gives up before its anchor's turn validated")
	}
	p.MaxLost = 0
	for name, a := range map[string]MinimapAnchor{
		"no template": {Offset: [2]int{1, 1}},
		"a path":      {Template: "image/x.png"},
		"threshold":   {Template: "x.png", Threshold: .2},
		"after_lost":  {Template: "x.png", AfterLost: 500},
		"offset":      {Template: "x.png", Offset: [2]int{9000, 0}},
	} {
		s := *p.Localizer.Minimap
		s.Anchor = &a
		if err := s.Validate(); err == nil {
			t.Errorf("%s validated", name)
		}
	}
	// An io that cannot match templates cannot run an anchored leg.
	route, p, io := anchoredPatrol(nil)
	if _, err := p.localization(context.Background(), route, mapsOnly{io}); err == nil || !strings.Contains(err.Error(), "anchor") {
		t.Fatalf("an io without template matching: %v", err)
	}
}

// mapsOnly supplies maps but no template matching: its FindTemplate hides
// the leg's with another signature.
type mapsOnly struct{ *minimapLeg }

func (mapsOnly) FindTemplate() {}
