package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// observation is one tick's perception: the frame, every ROI's reading and
// boxes, and the HUD coordinates when the recipe reads them.
type observation struct {
	img           image.Image
	png           []byte
	readings      map[string]string
	blocks        map[string][]bridge.TextBlock
	capturedAt    time.Time
	navigationErr error
}

// loadTemplates decodes the recipe's template images. Engine.Templates may
// supply images by ROI name instead of files, as the simulator does.
func (e *Engine) loadTemplates() (map[string]image.Image, error) {
	templates := map[string]image.Image{}
	for name, roi := range e.Recipe.Perception.ROIs {
		if roi.Type != "template" {
			continue
		}
		if img, ok := e.Templates[name]; ok {
			templates[name] = img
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
		templates[name] = img
	}
	return templates, nil
}

func (e *Engine) recognizeROI(ctx context.Context, img image.Image, name string, roi recipe.ROI, templates map[string]image.Image) (string, []bridge.TextBlock, error) {
	switch roi.Type {
	case "template":
		if roi.Sampling == "half_pixel" {
			matches, err := e.halfPixelMatches(ctx, img, name, roi, templates[name])
			if err != nil {
				return "", nil, err
			}
			text, blocks := halfPixelReading(name, roi, matches)
			return text, blocks, nil
		}
		if roi.MaxMatches > 1 {
			return e.recognizeMatches(ctx, img, name, roi, templates[name])
		}
		rect, err := bridge.PixelRect(img, roi.Rect)
		if err != nil {
			return "", nil, err
		}
		tmpl := e.scaledTemplate(name, templates[name], img.Bounds())
		var score, angle float64
		var box image.Rectangle
		threshold := roi.Threshold
		if threshold == 0 {
			threshold = .9
		}
		if roi.Rotations > 0 {
			score, box, angle, err = ocr.MatchTemplateRotatedAboveContext(ctx, img, tmpl, rect, roi.Rotations, threshold)
		} else {
			score, box, err = ocr.MatchTemplateAboveContext(ctx, img, tmpl, rect, threshold)
		}
		if err != nil {
			return "", nil, err
		}
		if score >= threshold {
			text := fmt.Sprintf("match %.3f at %d,%d", score, box.Min.X, box.Min.Y)
			if roi.Rotations > 0 {
				text += fmt.Sprintf(" rot %.0f", angle)
			}
			return text, []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
		}
		return "", nil, nil
	case "color_component":
		return colorComponentReading(ctx, img, name, roi)
	case "color":
		rect, err := bridge.PixelRect(img, roi.Rect)
		if err != nil {
			return "", nil, err
		}
		score, box, err := ocr.MatchColor(img, rect, roi.Color, roi.Tolerance)
		if err != nil {
			return "", nil, err
		}
		if roi.MinIncrease > 0 {
			if e.colorScores == nil {
				e.colorScores = map[string]float64{}
			}
			previous, seen := e.colorScores[name]
			e.colorScores[name] = score
			if !seen || score-previous < roi.MinIncrease {
				return "", nil, nil
			}
		}
		threshold := roi.Threshold
		if threshold == 0 {
			threshold = .02
		}
		if score >= threshold {
			text := fmt.Sprintf("color %.3f at %d,%d", score, box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2)
			return text, []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
		}
		return "", nil, nil
	case "motion":
		return e.motionReading(img, name, roi)
	case "color_fraction", "color_rank":
		return colorMeasurement(img, name, roi)
	case "screen_text":
		// Every text block on the frame, with its box, for UI navigation.
		text, blocks, err := e.Driver.RecognizeROI(ctx, img, roi.Rect, "ocr_text")
		if err != nil {
			return "", nil, fmt.Errorf("ROI %s: %w", name, err)
		}
		return text, blocks, nil
	default:
		text, blocks, err := e.Driver.RecognizeROI(ctx, img, roi.Rect, roi.Type)
		if err != nil {
			return "", nil, fmt.Errorf("ROI %s: %w", name, err)
		}
		if roi.AnchorText != "" {
			text, blocks = anchoredColumn(blocks, roi.AnchorText, roi.AnchorTolerance, img.Bounds().Dx())
		}
		if roi.TextPattern != "" {
			text, err = extractOCRText(text, roi.TextPattern, roi.TextGroup)
			if err != nil {
				return "", nil, err
			}
			if text == "" {
				blocks = nil
			}
		}
		return text, blocks, nil
	}
}

// perceive captures a frame and recognizes every ROI active in the current
// stage. ROIs matched only on map frames are left to the map view.
func (e *Engine) perceive(ctx context.Context) (observation, error) {
	return e.perceiveFrame(ctx, false)
}

// perceiveTick can retain an ambiguous navigation-only marker until the same
// frame's independent arrival and safety predicates have been checked. Other
// capture callers remain strict, including captures made before an input.
func (e *Engine) perceiveTick(ctx context.Context) (observation, error) {
	obs, err := e.perceiveFrame(ctx, true)
	if err == nil {
		err = e.annotateUIFocus(ctx, &obs)
	}
	return obs, err
}

func (e *Engine) perceiveFrame(ctx context.Context, allowArrival bool) (observation, error) {
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return observation{}, err
	}
	r := e.Recipe
	if e.Runner != nil {
		e.Runner.FrameSize = img.Bounds().Size()
	}
	obs := observation{img: img, png: png, capturedAt: time.Now(), readings: make(map[string]string, len(e.names)), blocks: make(map[string][]bridge.TextBlock, len(e.names))}
	for _, name := range e.names {
		roi := r.Perception.ROIs[name]
		if e.mapOnly[name] || !roiInStage(roi, r.Stages, e.stageIndex) {
			obs.readings[name] = ""
			continue
		}
		text, blocks, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		if err != nil {
			if allowArrival && ctx.Err() == nil && errors.Is(err, ocr.ErrAmbiguousColorComponent) && e.independentHUDMarker(name) {
				obs.navigationErr = fmt.Errorf("ROI %s: %w", name, err)
				obs.readings[name] = ""
				continue
			}
			return observation{}, err
		}
		obs.readings[name] = text
		obs.blocks[name] = blocks
	}
	e.Blackboard.SetBlocks(obs.blocks)
	return obs, nil
}

func sortedROINames(r *recipe.Recipe) []string {
	names := make([]string, 0, len(r.Perception.ROIs))
	for n := range r.Perception.ROIs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func extractOCRText(text, pattern string, group int) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	if group < 0 || group > re.NumSubexp() {
		return "", fmt.Errorf("OCR text_group %d is not a capture in text_pattern", group)
	}
	matches := re.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 {
		return "", nil
	}
	if group == 0 {
		return matches[0][0], nil
	}
	// Optional groups that did not participate and whitespace-only captures
	// supply no reading. Never replace missing evidence with another group.
	return strings.TrimSpace(matches[0][group]), nil
}

func roiInStage(roi recipe.ROI, stages []recipe.Stage, index int) bool {
	if len(roi.Stages) == 0 {
		return true
	}
	if index >= len(stages) {
		return false
	}
	for _, stage := range roi.Stages {
		if stage == stages[index].ID {
			return true
		}
	}
	return false
}

// Keep text aligned with the label's left edge, within the ROI's vertical
// bounds. This associates a card's progress and button with its own title even
// when a carousel moves it. Neighboring cards must be farther apart than the
// configured fraction of frame width. Missing anchors produce no reading.
func anchoredColumn(blocks []bridge.TextBlock, anchor string, tolerance float64, width int) (string, []bridge.TextBlock) {
	var found *bridge.TextBlock
	for i := range blocks {
		if strings.Contains(strings.ToLower(blocks[i].Text), strings.ToLower(anchor)) && (found == nil || blocks[i].Confidence > found.Confidence) {
			found = &blocks[i]
		}
	}
	if found == nil {
		return "", nil
	}
	if tolerance == 0 {
		tolerance = .06
	}
	var selected []bridge.TextBlock
	var texts []string
	for _, block := range blocks {
		if math.Abs(float64(block.X-found.X)) <= tolerance*float64(width) {
			selected = append(selected, block)
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, " "), selected
}
