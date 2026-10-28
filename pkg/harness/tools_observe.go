package harness

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// ShowArgs is show_image.
type ShowArgs struct {
	Image string  `json:"image"`
	Rect  *[4]int `json:"rect"`
}

// OCRArgs is ocr.
type OCRArgs struct {
	Image    string   `json:"image"`
	ROI      *[4]int  `json:"roi"`
	OnlyRec  bool     `json:"only_rec"`
	Expected []string `json:"expected"`
}

// TemplateArgs is template_match.
type TemplateArgs struct {
	Image     string  `json:"image"`
	Template  string  `json:"template"`
	ROI       *[4]int `json:"roi"`
	Threshold float64 `json:"threshold"`
	Method    int     `json:"method"`
	GreenMask bool    `json:"green_mask"`
}

// ColorArgs is color_match.
type ColorArgs struct {
	Image     string  `json:"image"`
	ROI       *[4]int `json:"roi"`
	Method    int     `json:"method"`
	Lower     [][]int `json:"lower"`
	Upper     [][]int `json:"upper"`
	Count     int     `json:"count"`
	Connected bool    `json:"connected"`
}

// FeatureArgs is feature_match.
type FeatureArgs struct {
	Image    string  `json:"image"`
	Template string  `json:"template"`
	ROI      *[4]int `json:"roi"`
	Count    int     `json:"count"`
	Detector string  `json:"detector"`
}

// CropArgs is crop_template.
type CropArgs struct {
	Image string `json:"image"`
	Rect  [4]int `json:"rect"`
	Name  string `json:"name"`
}

// TestNodeArgs is test_node.
type TestNodeArgs struct {
	Image string   `json:"image"`
	Nodes []string `json:"nodes"`
}

const imageID = `^img-[0-9]{4,}$`

var (
	rectNote     = "[x, y, w, h] in full-frame pixels, or null for the whole frame."
	templateName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

func (b *Build) observeTools() {
	define(b, "screenshot", "Capture a live frame of the game. Returns its image id and size and, when the recipe has a screen catalog, its classification. The image follows this round.",
		nil, true, false, b.screenshot)
	define(b, "show_image", "Show a stored image again, or a crop of it (rect), to look at detail.",
		jsonschema.Annotations{"ShowArgs.image": {Pattern: imageID}, "ShowArgs.rect": {Description: rectNote}}, false, false, b.showTool)
	define(b, "ocr", "Read text on a stored image with the same OCR engine the recipe uses. Returns boxes and texts; expected (regexes) keeps only matching boxes. A hit on a live frame measures the roi and every returned box.",
		jsonschema.Annotations{"OCRArgs.image": {Pattern: imageID}, "OCRArgs.roi": {Description: rectNote}, "OCRArgs.only_rec": {Description: "Recognition only, for a tight single-line roi."}}, false, false, b.ocr)
	define(b, "template_match", "Match a template of the recipe (image/<name>.png, from crop_template) on a stored image. A hit on a live frame measures the roi and the boxes.",
		jsonschema.Annotations{"TemplateArgs.image": {Pattern: imageID}, "TemplateArgs.roi": {Description: rectNote},
			"TemplateArgs.threshold": {Minimum: jsonschema.Float(0.5), Maximum: jsonschema.Float(1)}, "TemplateArgs.method": {Enum: []any{5, 3, 10001}}}, false, false, b.templateMatch)
	define(b, "color_match", "Count pixels within lower..upper on a stored image (method 4 RGB, 40 HSV, 6 GRAY; one row per range). A hit on a live frame measures the roi, the bounds and the box.",
		jsonschema.Annotations{"ColorArgs.image": {Pattern: imageID}, "ColorArgs.roi": {Description: rectNote}, "ColorArgs.method": {Enum: []any{4, 40, 6}},
			"ColorArgs.count": {Minimum: jsonschema.Float(1)}}, false, false, b.colorMatch)
	define(b, "feature_match", "Feature-match a recipe template (scale and rotation invariant) on a stored image.",
		jsonschema.Annotations{"FeatureArgs.image": {Pattern: imageID}, "FeatureArgs.roi": {Description: rectNote},
			"FeatureArgs.detector": {Enum: []any{"SIFT", "KAZE", "AKAZE", "BRISK", "ORB"}}, "FeatureArgs.count": {Minimum: jsonschema.Float(1)}}, false, false, b.featureMatch)
	define(b, "crop_template", "Cut rect out of a live frame into the recipe as image/<name>.png, add it as an image attachment and return its digest. Use the template as \"<name>.png\".",
		jsonschema.Annotations{"CropArgs.image": {Pattern: imageID}, "CropArgs.name": {Pattern: `^[A-Za-z0-9_.-]{1,60}$`}}, false, false, b.cropTemplate)
	define(b, "test_node", "Run recognition nodes of the recipe (any type, AliceScreen included) on a stored image through the pipeline a run uses, and classify the image. A hit on a live frame confirms the node; the classification confirms the screen.",
		jsonschema.Annotations{"TestNodeArgs.image": {Pattern: imageID}, "TestNodeArgs.nodes": {MinItems: jsonschema.Int(1), MaxItems: jsonschema.Int(16)}}, false, false, b.testNode)
}

// addLive stores a live frame, records its size and classifies it.
func (b *Build) addLive(ctx context.Context, img image.Image, source, evidence string) (ImageInfo, string, error) {
	info, err := b.images.add(img, source, true)
	if err != nil {
		return info, "", err
	}
	remember(b.S.Measurements.Sizes, sizeKey(info.Width, info.Height), info.ID)
	screen := ""
	if b.recipe != nil && len(b.recipe.Screens) > 0 {
		if err := b.ensureLoaded(ctx); err != nil {
			return info, "", err
		}
		screen, err = b.backend.Classify(ctx, img)
		if err != nil {
			screen = "error: " + err.Error()
		} else {
			b.confirmScreen(screen, evidence, info.ID)
		}
	}
	return info, screen, nil
}

func (b *Build) screenshot(ctx context.Context, c *Call, _ Empty) (any, string, error) {
	img, err := b.backend.Capture(ctx)
	if err != nil {
		return nil, "", err
	}
	info, screen, err := b.addLive(ctx, img, "screenshot", c.Evidence())
	if err != nil {
		return nil, "", err
	}
	b.showImage(info.ID, nil)
	return map[string]any{"image": info.ID, "width": info.Width, "height": info.Height, "screen": nullable(screen)},
		fmt.Sprintf("%s %dx%d %s", info.ID, info.Width, info.Height, screen), nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (b *Build) showTool(_ context.Context, _ *Call, a ShowArgs) (any, string, error) {
	_, info, err := b.images.get(a.Image)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	if a.Rect != nil {
		if _, err := rectIn(*a.Rect, image.Rect(0, 0, info.Width, info.Height)); err != nil {
			return nil, "", refuse("%v", err)
		}
	}
	b.showImage(a.Image, a.Rect)
	return map[string]any{"image": a.Image, "rect": a.Rect}, a.Image, nil
}

// recognize runs an ad-hoc recognition and records what a hit on a live
// frame measured.
func (b *Build) recognize(ctx context.Context, c *Call, id string, r recipe.Recognition, color string) (Recognized, ImageInfo, error) {
	img, info, err := b.images.get(id)
	if err != nil {
		return Recognized{}, info, refuse("%v", err)
	}
	if r.ROI != nil {
		if _, err := rectIn(*r.ROI, img.Bounds()); err != nil {
			return Recognized{}, info, refuse("roi: %v", err)
		}
	}
	if err := b.ensureLoaded(ctx); err != nil {
		return Recognized{}, info, err
	}
	got, err := b.backend.Recognize(ctx, img, r)
	if err != nil {
		return got, info, err
	}
	if len(got.Hits) > 60 {
		got.Hits = got.Hits[:60]
	}
	if got.Hit && info.Live {
		m := &b.S.Measurements
		if r.ROI != nil {
			remember(m.Rects, rectKey(*r.ROI), c.Evidence())
		}
		for _, h := range got.Hits {
			remember(m.Rects, rectKey(h.Box), c.Evidence())
		}
		if color != "" {
			remember(m.Colors, color, c.Evidence())
		}
	}
	return got, info, nil
}

func hitsSummary(got Recognized) string {
	if !got.Hit {
		return "miss"
	}
	var parts []string
	for i, h := range got.Hits {
		if i == 4 {
			parts = append(parts, fmt.Sprintf("+%d", len(got.Hits)-4))
			break
		}
		label := h.Text
		if label == "" {
			label = fmt.Sprintf("%.2f", h.Score)
		}
		parts = append(parts, fmt.Sprintf("%s@%v", shorten(label, 16), h.Box))
	}
	return fmt.Sprintf("%d hits: %s", len(got.Hits), strings.Join(parts, " "))
}

func (b *Build) ocr(ctx context.Context, c *Call, a OCRArgs) (any, string, error) {
	for _, e := range a.Expected {
		if _, err := regexp.Compile(e); err != nil {
			return nil, "", refuse("expected %q: %v", e, err)
		}
	}
	got, _, err := b.recognize(ctx, c, a.Image, recipe.Recognition{Type: recipe.OCR, ROI: a.ROI, OCR: &recipe.OCRParams{Expected: a.Expected, OnlyRec: a.OnlyRec}}, "")
	if err != nil {
		return nil, "", err
	}
	return got, hitsSummary(got), nil
}

// templatePath checks that a template is a recipe image and returns its
// name relative to image/.
func (b *Build) templatePath(t string) (string, error) {
	name := strings.TrimPrefix(t, "image/")
	if !templateName.MatchString(name) || !isFile(filepath.Join(b.S.RecipeDir, "image", name)) {
		return "", refuse("template %q is not a file under the recipe's image/: make it with crop_template", t)
	}
	return name, nil
}

func (b *Build) templateMatch(ctx context.Context, c *Call, a TemplateArgs) (any, string, error) {
	name, err := b.templatePath(a.Template)
	if err != nil {
		return nil, "", err
	}
	got, _, err := b.recognize(ctx, c, a.Image, recipe.Recognition{Type: recipe.TemplateMatch, ROI: a.ROI,
		Image: &recipe.ImageParams{Templates: []string{name}, Threshold: []float64{a.Threshold}, Method: a.Method, GreenMask: a.GreenMask}}, "")
	if err != nil {
		return nil, "", err
	}
	return got, hitsSummary(got), nil
}

func (b *Build) colorMatch(ctx context.Context, c *Call, a ColorArgs) (any, string, error) {
	channels := map[int]int{4: 3, 40: 3, 6: 1}[a.Method]
	if len(a.Lower) == 0 || len(a.Lower) != len(a.Upper) {
		return nil, "", refuse("lower and upper need the same number of rows")
	}
	for i := range a.Lower {
		if len(a.Lower[i]) != channels || len(a.Upper[i]) != channels {
			return nil, "", refuse("method %d takes %d channels per row", a.Method, channels)
		}
	}
	got, _, err := b.recognize(ctx, c, a.Image, recipe.Recognition{Type: recipe.ColorMatch, ROI: a.ROI,
		Color: &recipe.ColorParams{Method: a.Method, Lower: a.Lower, Upper: a.Upper, Count: a.Count, Connected: a.Connected}}, colorKey(a.Method, a.Lower, a.Upper))
	if err != nil {
		return nil, "", err
	}
	return got, hitsSummary(got), nil
}

func (b *Build) featureMatch(ctx context.Context, c *Call, a FeatureArgs) (any, string, error) {
	name, err := b.templatePath(a.Template)
	if err != nil {
		return nil, "", err
	}
	got, _, err := b.recognize(ctx, c, a.Image, recipe.Recognition{Type: recipe.FeatureMatch, ROI: a.ROI,
		Image: &recipe.ImageParams{Templates: []string{name}, Count: a.Count, Detector: a.Detector}}, "")
	if err != nil {
		return nil, "", err
	}
	return got, hitsSummary(got), nil
}

func (b *Build) cropTemplate(_ context.Context, c *Call, a CropArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("write the recipe's manifest with recipe_patch before adding templates")
	}
	img, info, err := b.images.get(a.Image)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	if !info.Live {
		return nil, "", refuse("%s is not a live frame", a.Image)
	}
	r, err := rectIn(a.Rect, img.Bounds())
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	name := strings.TrimSuffix(a.Name, ".png") + ".png"
	path := filepath.Join(b.S.RecipeDir, "image", name)
	if err := writePNG(path, subImage(img, r)); err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	sum := recipe.Hash(data)
	next, err := clone(b.recipe)
	if err != nil {
		return nil, "", err
	}
	id := "image." + strings.TrimSuffix(name, ".png")
	att := recipe.Attachment{ID: id, Kind: recipe.KindImage, Path: "image/" + name, SHA256: sum, Source: fmt.Sprintf("crop of %s %v (%s)", a.Image, a.Rect, c.Evidence())}
	replaced := false
	for i := range next.Attachments {
		if next.Attachments[i].ID == id {
			next.Attachments[i], replaced = att, true
		}
	}
	if !replaced {
		next.Attachments = append(next.Attachments, att)
	}
	if err := next.Validate(); err != nil {
		return nil, "", refuse("the recipe does not validate with the template: %v", err)
	}
	if err := b.writeRecipe(next); err != nil {
		return nil, "", err
	}
	m := &b.S.Measurements
	m.Templates[name], m.TemplateDigests[name] = c.Evidence(), sum
	remember(m.Rects, rectKey(a.Rect), c.Evidence())
	return map[string]any{"path": "image/" + name, "template": name, "sha256": sum, "attachment": id}, "image/" + name, nil
}

func (b *Build) testNode(ctx context.Context, c *Call, a TestNodeArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("there is no recipe yet")
	}
	idx := index(b.recipe)
	for _, n := range a.Nodes {
		if idx[n] == nil {
			return nil, "", refuse("no node %q in the recipe", n)
		}
	}
	img, info, err := b.images.get(a.Image)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	if err := b.ensureLoaded(ctx); err != nil {
		return nil, "", err
	}
	results, err := b.backend.TestNodes(ctx, img, a.Nodes)
	if err != nil {
		return nil, "", err
	}
	// The frame is classified too, so exploring frames confirm screens.
	frameScreen := ""
	if len(b.recipe.Screens) > 0 {
		if frameScreen, err = b.backend.Classify(ctx, img); err != nil {
			frameScreen = "error: " + err.Error()
		} else if info.Live {
			b.confirmScreen(frameScreen, c.Evidence(), info.ID)
		}
	}
	var parts []string
	for i := range results {
		r := &results[i]
		if len(r.Hits) > 20 {
			r.Hits = r.Hits[:20]
		}
		mark := "miss"
		if r.Hit {
			mark = "hit"
			if info.Live {
				b.confirmNode(r.Node, c.Evidence(), info.ID, false)
				for _, h := range r.Hits {
					remember(b.S.Measurements.Rects, rectKey(h.Box), c.Evidence())
				}
			}
		}
		if r.Screen != "" && info.Live && idx[r.Node].Recognition.Type == node.Screen {
			b.confirmScreen(r.Screen, c.Evidence(), info.ID)
			mark += "(" + r.Screen + ")"
		}
		parts = append(parts, r.Node+" "+mark)
	}
	return map[string]any{"image": a.Image, "live": info.Live, "screen": nullable(frameScreen), "results": results}, frameScreen + ": " + strings.Join(parts, ", "), nil
}
