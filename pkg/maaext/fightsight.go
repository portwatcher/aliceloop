package maaext

import (
	"image"
	"math"
	"slices"

	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/sight"
)

// plateEye turns a detector's boxes on a frame (a combat block's sight)
// into what a fight reads: the enemies in view, and where their plates
// are, under which alone the target's mark is looked for.
type plateEye struct {
	s      fight.Sight
	hfov   float64
	aimY   float64 // the line the camera holds a target's mark at, a share of the height
	client [2]int
}

func newPlateEye(spec fight.Spec, client []int) *plateEye {
	if spec.Sight == nil {
		return nil
	}
	e := &plateEye{s: *spec.Sight, hfov: spec.Sight.HFOVDeg}
	if spec.Marker != nil {
		e.hfov = spec.Marker.HFOVDeg // the calibration's, when there is one
		e.aimY = spec.Marker.AimY
		if len(e.s.Boxes) == 0 {
			e.s.Boxes = spec.Marker.Boxes
		}
	}
	if len(client) == 2 {
		e.client = [2]int{client[0], client[1]}
	}
	return e
}

// see is the enemies among a frame's boxes, the frame w by h: each as the
// engine's Foe, and its plate's rectangle in the frame's pixels. A box of
// another class, or outside the block's boxes (the HUD), is not one.
func (e *plateEye) see(boxes []sight.Box, w, h int) ([]fight.Foe, []image.Rectangle) {
	cw, ch := e.client[0], e.client[1]
	if cw == 0 || ch == 0 {
		cw, ch = w, h
	}
	fx, fy := float64(w)/float64(cw), float64(h)/float64(ch)
	inside := func(x, y float64) bool {
		if len(e.s.Boxes) == 0 {
			return true
		}
		for _, b := range e.s.Boxes {
			if x >= float64(b[0])*fx && x < float64(b[0]+b[2])*fx && y >= float64(b[1])*fy && y < float64(b[1]+b[3])*fy {
				return true
			}
		}
		return false
	}
	focal := float64(w) / 2 / math.Tan(e.hfov*math.Pi/360)
	var foes []fight.Foe
	var plates []image.Rectangle
	for _, b := range boxes {
		x, y := b.Center()
		if !slices.Contains(e.s.Foes, b.Class) || !inside(x, y) {
			continue
		}
		foe := fight.Foe{Yaw: math.Atan((x-float64(w)/2)/focal) * 180 / math.Pi, Size: b.H / float64(h)}
		if e.aimY > 0 {
			// the enemy's bar hangs right under its plate, a quarter of the
			// plate's height below it: held on the mark's line, the
			// crosshair is on the enemy's body
			bar := b.Y + 1.25*b.H
			foe.Pitch, foe.HasPitch = math.Atan((bar-e.aimY*float64(h))/focal)*180/math.Pi, true
		}
		foes = append(foes, foe)
		plates = append(plates, image.Rect(int(b.X), int(b.Y), int(b.X+b.W+0.5), int(b.Y+b.H+0.5)))
	}
	return foes, plates
}

// underPlate says whether a mark sits where a plate's bar does: across
// the plate's width and a little beyond it (a bar is wider than a short
// name), from the plate down three of its heights (the bar hangs right
// under the name; the level and a debuff's icon push it a line lower).
func underPlate(m mark, plates []image.Rectangle) bool {
	for _, p := range plates {
		pad := float64(p.Dx()) * 0.5
		if m.X >= float64(p.Min.X)-pad && m.X <= float64(p.Max.X)+pad &&
			m.Y >= float64(p.Min.Y) && m.Y <= float64(p.Max.Y)+3*float64(p.Dy()) {
			return true
		}
	}
	return false
}
