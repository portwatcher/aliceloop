package loop

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) halfPixelMatches(ctx context.Context, img image.Image, name string, roi recipe.ROI, tmpl image.Image) ([]ocr.TemplatePhaseMatch, error) {
	if roi.Type != "template" || roi.Sampling != "half_pixel" || roi.Rotations != 0 {
		return nil, fmt.Errorf("half-pixel matching requires a non-rotated template")
	}
	region, err := bridge.PixelRect(img, roi.Rect)
	if err != nil {
		return nil, err
	}
	return ocr.MatchTemplatesHalfPixelContext(ctx, img, e.scaledTemplate(name, tmpl, img.Bounds()), region, templateThreshold(roi), max(2, roi.MaxMatches))
}

func halfPixelReading(name string, roi recipe.ROI, matches []ocr.TemplatePhaseMatch) (string, []bridge.TextBlock) {
	if len(matches) == 0 {
		return "", nil
	}
	selected := matches
	if roi.MaxMatches <= 1 {
		selected = selected[:1]
	}
	blocks := make([]bridge.TextBlock, len(selected))
	evidence := make([]string, len(selected))
	for i, match := range selected {
		b := match.Box
		blocks[i] = bridge.TextBlock{Text: name, Confidence: match.Score, X: b.Min.X, Y: b.Min.Y, W: b.Dx(), H: b.Dy()}
		evidence[i] = fmt.Sprintf("at %d,%d phase %.1f,%.1f support %d", b.Min.X, b.Min.Y, match.PhaseX, match.PhaseY, match.Support)
	}
	if roi.MaxMatches <= 1 {
		return fmt.Sprintf("match %.3f %s sampling half_pixel", selected[0].Score, evidence[0]), blocks
	}
	return fmt.Sprintf("matches %d best %.3f sampling half_pixel [%s]", len(matches), matches[0].Score, strings.Join(evidence, "; ")), blocks
}

// A proof belongs to exactly one map capture's owned immutable pixels. It is
// never stored on Engine, the Blackboard or a tracking anchor. Only the local
// matcher can create it; a driver's OCR blocks cannot assert completeness.
type mapTemplateProof struct {
	image      *image.RGBA
	capturedAt time.Time
	roi        string
	template   [32]byte
	matches    []ocr.TemplatePhaseMatch
}

func (e *Engine) directMapTemplateMatches(ctx context.Context, frame *mapObservation, name string, roi recipe.ROI, tmpl image.Image, region image.Rectangle) ([]ocr.TemplatePhaseMatch, error) {
	if roi.Sampling == "half_pixel" {
		return e.mapHalfPixelMatches(ctx, frame, name, roi)
	}
	// Preserve the existing integer uniqueness scan when sampling is omitted.
	integer, err := ocr.MatchTemplatesContext(ctx, frame.Image, tmpl, region, templateThreshold(roi), 2)
	if err != nil {
		return nil, err
	}
	matches := make([]ocr.TemplatePhaseMatch, len(integer))
	for i, match := range integer {
		matches[i] = ocr.TemplatePhaseMatch{Box: match.Box, Score: match.Score}
	}
	return matches, nil
}

func (e *Engine) recognizeMapROI(ctx context.Context, frame *mapObservation, original image.Image, name string) (string, []bridge.TextBlock, error) {
	roi := e.Recipe.Perception.ROIs[name]
	if roi.Sampling != "half_pixel" {
		// OCR may depend on metadata attached to the driver's original image.
		return e.recognizeROI(ctx, original, name, roi, e.templates)
	}
	matches, err := e.mapHalfPixelMatches(ctx, frame, name, roi)
	if err != nil {
		return "", nil, err
	}
	text, blocks := halfPixelReading(name, roi, matches)
	return text, blocks, nil
}

func (e *Engine) mapHalfPixelMatches(ctx context.Context, frame *mapObservation, name string, roi recipe.ROI) ([]ocr.TemplatePhaseMatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Freeze before matching. The subsequent close-map capture may overwrite
	// the driver's pixels, but it cannot change this capture's proof.
	frame.freezeImage()
	key, err := json.Marshal(roi)
	if err != nil {
		return nil, err
	}
	tmpl := e.scaledTemplate(name, e.templates[name], frame.Image.Bounds())
	digest, err := templateFingerprint(ctx, tmpl)
	if err != nil {
		return nil, err
	}
	if proof, ok := frame.templateProofs[name]; ok && proof.image == frame.frozenImage && proof.capturedAt.Equal(frame.capturedAt) && proof.roi == string(key) && proof.template == digest {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return append([]ocr.TemplatePhaseMatch(nil), proof.matches...), nil
	}
	matches, err := e.halfPixelMatches(ctx, frame.Image, name, roi, e.templates[name])
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if frame.templateProofs == nil {
		frame.templateProofs = map[string]mapTemplateProof{}
	}
	frame.templateProofs[name] = mapTemplateProof{frame.frozenImage, frame.capturedAt, string(key), digest, append([]ocr.TemplatePhaseMatch(nil), matches...)}
	return matches, nil
}

func templateFingerprint(ctx context.Context, img image.Image) ([32]byte, error) {
	if img == nil {
		return [32]byte{}, fmt.Errorf("template image is missing")
	}
	h := sha256.New()
	bounds := img.Bounds()
	// Match the opt-in matcher's template bound before walking its pixels.
	const maxPixels = 1 << 20
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 || bounds.Dx() > maxPixels || bounds.Dy() > maxPixels/bounds.Dx() {
		return [32]byte{}, fmt.Errorf("half-pixel template is empty or too large")
	}
	fmt.Fprintf(h, "%d,%d,%d,%d;", bounds.Min.X, bounds.Min.Y, bounds.Max.X, bounds.Max.Y)
	var pixel [8]byte
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, err
		}
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			binary.BigEndian.PutUint16(pixel[0:2], uint16(r))
			binary.BigEndian.PutUint16(pixel[2:4], uint16(g))
			binary.BigEndian.PutUint16(pixel[4:6], uint16(b))
			binary.BigEndian.PutUint16(pixel[6:8], uint16(a))
			h.Write(pixel[:])
		}
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest, ctx.Err()
}
