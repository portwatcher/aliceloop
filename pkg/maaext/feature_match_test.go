package maaext

import (
	"errors"
	"image"
	"testing"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// fakeFeatureContext records what a feature match hands to Maa.
type fakeFeatureContext struct {
	overrides []string
	template  image.Image
	param     *maa.FeatureMatchParam
	scene     image.Image
	detail    *maa.RecognitionDetail
	err       error
}

func (f *fakeFeatureContext) OverrideImage(name string, img image.Image) error {
	f.overrides = append(f.overrides, name)
	f.template = img
	return nil
}

func (f *fakeFeatureContext) RunRecognitionDirect(tp maa.RecognitionType, p maa.RecognitionParam, img image.Image) (*maa.RecognitionDetail, error) {
	if tp != maa.RecognitionTypeFeatureMatch {
		return nil, errors.New("not a feature match")
	}
	f.param, f.scene = p.(*maa.FeatureMatchParam), img
	return f.detail, f.err
}

func TestFeatureMatcherOverridesOneTemplateName(t *testing.T) {
	ctx := &fakeFeatureContext{detail: &maa.RecognitionDetail{}}
	m := featureMatcher{ctx: ctx, detector: "ORB", count: 25}
	tmpl, scene := image.NewRGBA(image.Rect(0, 0, 40, 40)), image.NewRGBA(image.Rect(0, 0, 300, 200))
	for range 2 {
		hits, err := m.MatchFeatures(tmpl, scene)
		if err != nil || len(hits) != 0 {
			t.Fatalf("hits %v (%v) from an empty detail", hits, err)
		}
	}
	if len(ctx.overrides) != 2 || ctx.overrides[0] != featureTemplate || ctx.overrides[1] != featureTemplate || ctx.template != tmpl || ctx.scene != scene {
		t.Fatalf("overrides %v", ctx.overrides)
	}
	p := ctx.param
	if len(p.Template) != 1 || p.Template[0] != featureTemplate || !p.GreenMask || p.Detector != "ORB" || p.Count != 25 || p.OrderBy != maa.FeatureMatchOrderByScore {
		t.Fatalf("param %+v", p)
	}
	if roi, err := p.ROI.MarshalJSON(); err != nil || string(roi) != "[0,0,300,200]" {
		t.Fatalf("roi %s (%v), want the whole scene", roi, err)
	}
	ctx.err = errors.New("native failure")
	if _, err := m.MatchFeatures(tmpl, scene); err == nil {
		t.Fatal("a recognition error was swallowed")
	}
	if featureHits(nil) != nil {
		t.Fatal("a nil detail has hits")
	}
}

func TestFeatureBoxesSortsByMatchedKeypoints(t *testing.T) {
	got := featureBoxes([]maa.FeatureMatchResult{
		{Box: maa.Rect{10, 20, 90, 90}, Count: 12},
		{Box: maa.Rect{0, 0, 0, 0}, Count: 99},
		{Box: maa.Rect{100, 40, 88, 92}, Count: 47},
	})
	want := []nav.FeatureHit{{Box: image.Rect(100, 40, 188, 132), Count: 47}, {Box: image.Rect(10, 20, 100, 110), Count: 12}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("hits %v, want %v", got, want)
	}
}
