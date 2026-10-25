package loop

import (
	"context"
	"fmt"
	"image"
	"os"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Observer reads a recipe's ROIs from frames outside a run, so a tape can
// carry the same readings the engine would see. Stage scoping is ignored:
// a recording does not know which stage it is in.
type Observer struct {
	engine    *Engine
	names     []string
	templates map[string]image.Image
}

func NewObserver(r *recipe.Recipe, d bridge.TargetDriver) (*Observer, error) {
	if r == nil || d == nil {
		return nil, fmt.Errorf("observer needs a recipe and a driver")
	}
	o := &Observer{engine: &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation, r.Perception.MaxPlausibleSpeed), motionFrames: map[string]image.Image{}, colorScores: map[string]float64{}}, templates: map[string]image.Image{}}
	for name, roi := range r.Perception.ROIs {
		o.names = append(o.names, name)
		if roi.Type != "template" {
			continue
		}
		f, err := os.Open(roi.Template)
		if err != nil {
			return nil, err
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		o.templates[name] = img
	}
	sort.Strings(o.names)
	return o, nil
}

// Readings recognizes every ROI on one frame. Motion ROIs compare against
// the previous frame this observer saw.
func (o *Observer) Readings(ctx context.Context, img image.Image) (map[string]string, error) {
	out := make(map[string]string, len(o.names))
	for _, name := range o.names {
		roi := o.engine.Recipe.Perception.ROIs[name]
		if roi.Type == "ocr_coords" {
			continue
		}
		text, _, err := o.engine.recognizeROI(ctx, img, name, roi, o.templates)
		if err != nil {
			return nil, err
		}
		if text != "" {
			out[name] = text
		}
	}
	return out, nil
}
