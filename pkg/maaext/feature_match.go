package maaext

import (
	"fmt"
	"image"
	"sort"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// featureTemplate is the one image name every minimap fix overrides. Maa
// caches templates by name for a resource's lifetime and never re-reads a
// file once loaded, so a per-frame template is handed over through
// Context.OverrideImage, never through the recipe's image/ directory.
const featureTemplate = "aliceloop/minimap-template.png"

// featureContext is the part of *maa.Context a feature match uses.
type featureContext interface {
	OverrideImage(name string, img image.Image) error
	RunRecognitionDirect(maa.RecognitionType, maa.RecognitionParam, image.Image) (*maa.RecognitionDetail, error)
}

// featureMatcher is nav.FeatureMatcher over Maa's FeatureMatch with
// green_mask: the minimap template, with the outside of the circle and the
// player pointer painted pure green, against a block of the world map.
type featureMatcher struct {
	ctx      featureContext
	detector string
	count    int
}

func (m featureMatcher) MatchFeatures(template, scene image.Image) ([]nav.FeatureHit, error) {
	if err := m.ctx.OverrideImage(featureTemplate, template); err != nil {
		return nil, fmt.Errorf("minimap template: %w", err)
	}
	b := scene.Bounds()
	d, err := m.ctx.RunRecognitionDirect(maa.RecognitionTypeFeatureMatch, &maa.FeatureMatchParam{
		ROI:       maa.NewTargetRect(maa.Rect{0, 0, b.Dx(), b.Dy()}),
		Template:  maa.StringList{featureTemplate},
		Count:     m.count,
		OrderBy:   maa.FeatureMatchOrderByScore,
		GreenMask: true,
		Detector:  maa.FeatureMatchDetector(m.detector),
	}, scene)
	if err != nil {
		return nil, fmt.Errorf("FeatureMatch: %w", err)
	}
	return featureHits(d), nil
}

// featureHits translates a FeatureMatch detail into scene boxes. Every
// result counts, not only those Maa filtered by count: the localizer
// applies its own min_inliers and size check.
func featureHits(d *maa.RecognitionDetail) []nav.FeatureHit {
	if d == nil || d.Results == nil {
		return nil
	}
	var results []maa.FeatureMatchResult
	for _, r := range d.Results.All {
		if r == nil {
			continue
		}
		if v, ok := r.AsFeatureMatch(); ok {
			results = append(results, *v)
		}
	}
	return featureBoxes(results)
}

// featureBoxes keeps the nonempty boxes, the most matched keypoints first.
func featureBoxes(results []maa.FeatureMatchResult) []nav.FeatureHit {
	hits := make([]nav.FeatureHit, 0, len(results))
	for _, r := range results {
		box := image.Rect(r.Box.X(), r.Box.Y(), r.Box.X()+r.Box.Width(), r.Box.Y()+r.Box.Height())
		if box.Empty() {
			continue
		}
		hits = append(hits, nav.FeatureHit{Box: box, Count: r.Count})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Count > hits[j].Count })
	return hits
}
