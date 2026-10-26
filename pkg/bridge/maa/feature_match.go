package maa

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"sort"
	"unsafe"
)

// FeatureParams configures Maa's FeatureMatch recognition. Field meanings
// follow the pipeline protocol; zero values take Maa's defaults.
type FeatureParams struct {
	// Detector is SIFT (Maa's default), KAZE, AKAZE, BRISK or ORB.
	Detector string
	// Count is the minimum number of inliers inside a result box (default 4).
	Count int
	// Ratio is the KNN distance ratio (default 0.6); larger is more lenient.
	Ratio float64
	// GreenMask ignores pure green (0,255,0) template pixels, such as the
	// outside of a circular minimap or the player arrow painted over.
	GreenMask bool
}

// FeatureBox is one FeatureMatch result: the template's corners projected
// into the scene by the RANSAC homography (clipped to the scene), and the
// number of matched scene keypoints inside it.
type FeatureBox struct {
	image.Rectangle
	Count int
}

// featureTemplate is the resource image name every call overrides. Maa caches
// templates by name for the resource's lifetime and never re-reads a file
// once loaded, so a per-frame template must replace the cached image through
// MaaResourceOverrideImage rather than through the bundle's image directory.
const featureTemplate = "aliceloop/feature-template.png"

// FeatureMatch locates template in scene with Maa's FeatureMatch and
// returns every result box, best first. Both images are supplied by the
// caller; nothing is read from or written to the resource bundle.
func (d *Driver) FeatureMatch(ctx context.Context, template, scene image.Image, p FeatureParams) ([]FeatureBox, error) {
	if d.fallback || d.task == 0 {
		return nil, fmt.Errorf("Maa FeatureMatch requires a Maa resource bundle")
	}
	return d.featureMatch(ctx, template, scene, p)
}

func (d *Driver) featureMatch(ctx context.Context, template, scene image.Image, p FeatureParams) ([]FeatureBox, error) {
	a := d.a
	tb, e := d.rawImageBuffer(template)
	if e != nil {
		return nil, e
	}
	defer a.MaaImageBufferDestroy(tb)
	if a.MaaResourceOverrideImage(d.res, featureTemplate, tb) == 0 {
		return nil, fmt.Errorf("Maa template override failed")
	}
	sb, e := d.rawImageBuffer(scene)
	if e != nil {
		return nil, e
	}
	defer a.MaaImageBufferDestroy(sb)
	b := scene.Bounds()
	params := map[string]any{"template": featureTemplate, "roi": []int{0, 0, b.Dx(), b.Dy()}, "order_by": "Score", "green_mask": p.GreenMask}
	if p.Detector != "" {
		params["detector"] = p.Detector
	}
	if p.Count > 0 {
		params["count"] = p.Count
	}
	if p.Ratio > 0 {
		params["ratio"] = p.Ratio
	}
	encoded, _ := json.Marshal(params)
	detail, _, e := d.runRecognition(ctx, "FeatureMatch", string(encoded), sb)
	if e != nil {
		return nil, e
	}
	var data struct {
		All []struct {
			Box   [4]int `json:"box"`
			Count int    `json:"count"`
		} `json:"all"`
	}
	if detail != "" && detail != "null" {
		if e = json.Unmarshal([]byte(detail), &data); e != nil {
			return nil, e
		}
	}
	boxes := make([]FeatureBox, 0, len(data.All))
	for _, r := range data.All {
		box := image.Rect(r.Box[0], r.Box[1], r.Box[0]+r.Box[2], r.Box[1]+r.Box[3]).Add(b.Min)
		boxes = append(boxes, FeatureBox{Rectangle: box, Count: r.Count})
	}
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Count > boxes[j].Count })
	return boxes, nil
}

// rawImageBuffer hands Maa a BGR copy of img. Raw data skips the PNG
// round trip that dominates large map blocks; Maa clones the pixels, so the
// Go slice may be released when the call returns.
func (d *Driver) rawImageBuffer(img image.Image) (uintptr, error) {
	b := img.Bounds()
	if b.Empty() {
		return 0, fmt.Errorf("empty image")
	}
	bgr := make([]byte, 0, b.Dx()*b.Dy()*3)
	if rgba, ok := img.(*image.RGBA); ok {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := rgba.Pix[rgba.PixOffset(b.Min.X, y):rgba.PixOffset(b.Max.X, y)]
			for i := 0; i < len(row); i += 4 {
				bgr = append(bgr, row[i+2], row[i+1], row[i])
			}
		}
	} else {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				bgr = append(bgr, byte(bl>>8), byte(g>>8), byte(r>>8))
			}
		}
	}
	a := d.a
	buf := a.MaaImageBufferCreate()
	if buf == 0 {
		return 0, fmt.Errorf("Maa image allocation failed")
	}
	// 16 is OpenCV's CV_8UC3.
	if a.MaaImageBufferSetRawData(buf, unsafe.Pointer(&bgr[0]), int32(b.Dx()), int32(b.Dy()), 16) == 0 {
		a.MaaImageBufferDestroy(buf)
		return 0, fmt.Errorf("Maa raw image rejected")
	}
	return buf, nil
}

// FeatureMatch runs Maa FeatureMatch on caller-supplied images without a
// target window, like RecognizeROI.
func (o *LocalOCR) FeatureMatch(ctx context.Context, template, scene image.Image, p FeatureParams) ([]FeatureBox, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.d == nil {
		return nil, fmt.Errorf("local recognizer is not connected")
	}
	return o.d.featureMatch(ctx, template, scene, p)
}
