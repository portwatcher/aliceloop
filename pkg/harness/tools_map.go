package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// StitchArgs is map_stitch.
type StitchArgs struct {
	ID       string   `json:"id"`
	ROI      [4]int   `json:"roi"`
	From     [2]int   `json:"from"`
	Pans     [][2]int `json:"pans"`
	MS       int      `json:"ms"`
	SettleMS int      `json:"settle_ms"`
	MinScore float64  `json:"min_score"`
}

// stitchStep is one frame of a stitch as the result reports it: the drag
// before it, the measured shift of the map's content (the drag's vector
// unless the map clamped or slid) and where the frame lies on the canvas.
type stitchStep struct {
	Image  string  `json:"image"`
	Drag   *[2]int `json:"drag,omitempty"`
	Shift  *[2]int `json:"shift,omitempty"`
	Score  float64 `json:"score,omitempty"`
	Origin [2]int  `json:"origin"`
}

// attachmentID is an attachment id the recipe accepts that also names a
// file under attachments/.
var attachmentID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

func (b *Build) mapTools() {
	define(b, "map_stitch", "Stitch the game's own full-screen map into a world_map attachment. Open the map at one zoom, north up, first. The tool captures a frame, then for each pan drags from `from` by that vector (an input, guarded like drag), waits settle_ms, captures again and measures the map's actual translation inside roi by correlation against the previous frame; a pan below min_score, or ambiguous, is refused and nothing is written. The measured frames are composed into attachments/<id>.png, registered as a world_map whose source names the frames; the composed map is returned as a stored image (not live) for template_match and feature_match landmarks.",
		jsonschema.Annotations{
			"StitchArgs.id":        {Pattern: attachmentID.String()},
			"StitchArgs.roi":       {Description: "[x, y, w, h]: the map area of the frame, without HUD or panels."},
			"StitchArgs.from":      {Description: "[x, y] where every drag starts, inside roi, away from labels."},
			"StitchArgs.pans":      {MinItems: jsonschema.Int(1), MaxItems: jsonschema.Int(64), Description: "Drag vectors [dx, dy] in frame pixels, one per pan; each end must stay inside roi. Neighbouring frames must overlap by at least a quarter of each side."},
			"StitchArgs.ms":        {Minimum: jsonschema.Float(100), Maximum: jsonschema.Float(5000)},
			"StitchArgs.settle_ms": {Minimum: jsonschema.Float(0), Maximum: jsonschema.Float(5000)},
			"StitchArgs.min_score": {Minimum: jsonschema.Float(0.5), Maximum: jsonschema.Float(0.99), Description: "Least normalized correlation of a measured pan, such as 0.9."},
		},
		true, true, b.mapStitch)
	b.frameTools()
}

func (b *Build) mapStitch(ctx context.Context, c *Call, a StitchArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("write the recipe's manifest with recipe_patch before adding a world map")
	}
	if err := b.attachmentFree(a.ID, recipe.KindWorldMap); err != nil {
		return nil, "", err
	}
	if left := b.caps.MaxInputs - b.S.Counters.Inputs; len(a.Pans) > left {
		return nil, "", refuse("%d pans need %d inputs; %d are left", len(a.Pans), len(a.Pans), left)
	}
	first, err := b.backend.Capture(ctx)
	if err != nil {
		return nil, "", err
	}
	roi, err := rectIn(a.ROI, first.Bounds())
	if err != nil {
		return nil, "", refuse("roi: %v", err)
	}
	from := image.Pt(a.From[0], a.From[1])
	for i, p := range a.Pans {
		if to := from.Add(image.Pt(p[0], p[1])); !from.In(roi) || !to.In(roi) || p == [2]int{} {
			return nil, "", refuse("pans[%d]: the drag %v from %v must be nonzero and stay inside roi %v", i, p, a.From, a.ROI)
		}
	}
	info, _, err := b.addLive(ctx, first, fmt.Sprintf("map_stitch %s frame 0", a.ID), c.Evidence())
	if err != nil {
		return nil, "", err
	}
	frames := []stitchFrame{{img: first, roi: roi}}
	steps := []stitchStep{{Image: info.ID}}
	prev := grayPlane(first, roi)
	origin := image.Point{}
	stopped := func(i int, why string) error {
		var done []string
		for _, s := range steps {
			if s.Shift != nil {
				done = append(done, fmt.Sprintf("%s shift %v", s.Image, *s.Shift))
			} else {
				done = append(done, s.Image)
			}
		}
		return refuse("pan %d (drag %v): %s. Nothing was written; the map stays where the last pan left it. Frames so far: %s", i, a.Pans[i], why, strings.Join(done, ", "))
	}
	for i, p := range a.Pans {
		to := from.Add(image.Pt(p[0], p[1]))
		if _, err := b.guardInput(ctx, []image.Point{from, to}, ""); err != nil {
			var r refusal
			if errors.As(err, &r) {
				return nil, "", stopped(i, r.msg)
			}
			return nil, "", err
		}
		if err := b.backend.Drag(ctx, from.X, from.Y, to.X, to.Y, a.MS); err != nil {
			return nil, "", err
		}
		b.S.Counters.Inputs++
		if err := sleep(ctx, time.Duration(a.SettleMS)*time.Millisecond); err != nil {
			return nil, "", err
		}
		img, err := b.backend.Capture(ctx)
		if err != nil {
			return nil, "", err
		}
		if img.Bounds() != first.Bounds() {
			return nil, "", stopped(i, fmt.Sprintf("the frame is %v, not %v", img.Bounds().Size(), first.Bounds().Size()))
		}
		info, _, err := b.addLive(ctx, img, fmt.Sprintf("map_stitch %s frame %d", a.ID, i+1), c.Evidence())
		if err != nil {
			return nil, "", err
		}
		cur := grayPlane(img, roi)
		s, err := measureShift(prev, cur, a.MinScore)
		if err != nil {
			steps = append(steps, stitchStep{Image: info.ID, Drag: &p})
			return nil, "", stopped(i, "the translation is unmeasurable: "+err.Error())
		}
		origin = origin.Sub(image.Pt(s.DX, s.DY))
		frames = append(frames, stitchFrame{img: img, roi: roi, Origin: origin})
		steps = append(steps, stitchStep{Image: info.ID, Drag: &p, Shift: &[2]int{s.DX, s.DY}, Score: s.Score, Origin: [2]int{origin.X, origin.Y}})
		prev = cur
	}
	canvas, at, coverage, err := composeCanvas(frames, recipe.MaxWorldMapSide)
	if err != nil {
		return nil, "", refuse("%v; stitch a smaller region", err)
	}
	var ids []string
	for i := range steps {
		steps[i].Origin = [2]int{steps[i].Origin[0] + at.X, steps[i].Origin[1] + at.Y}
		ids = append(ids, steps[i].Image)
	}
	rel := attachmentsDir + "/" + a.ID + ".png"
	source := fmt.Sprintf("map_stitch %s: frames %s, roi %v at one zoom, offsets measured by correlation (session %s)", c.Evidence(), strings.Join(ids, " "), a.ROI, b.S.ID)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		return nil, "", err
	}
	sum, err := b.writeAttachment(rel, encoded.Bytes(), a.ID, recipe.KindWorldMap, source)
	if err != nil {
		return nil, "", err
	}
	shown, err := b.images.add(canvas, "stitch:"+a.ID, false)
	if err != nil {
		return nil, "", err
	}
	b.showImage(shown.ID, nil)
	w, h := canvas.Bounds().Dx(), canvas.Bounds().Dy()
	return map[string]any{"attachment": a.ID, "path": rel, "sha256": sum, "width": w, "height": h, "coverage": coverage, "image": shown.ID, "frames": steps},
		fmt.Sprintf("%s %dx%d from %d frames, %.0f%% covered", rel, w, h, len(steps), 100*coverage), nil
}

// attachmentFree refuses an id the recipe uses for another kind.
func (b *Build) attachmentFree(id, kind string) error {
	for _, at := range b.recipe.Attachments {
		if at.ID == id && at.Kind != kind {
			return refuse("attachment %s is already a %s", id, at.Kind)
		}
	}
	return nil
}

// writeAttachment puts an attachment of data at rel in the recipe
// directory, validated like a patch, and writes the file only once the
// recipe validates with it.
func (b *Build) writeAttachment(rel string, data []byte, id, kind, source string) (string, error) {
	if err := checkAttachmentFile(kind, rel, data); err != nil {
		return "", refuse("%v", err)
	}
	path := filepath.Join(b.S.RecipeDir, filepath.FromSlash(rel))
	owned := slices.ContainsFunc(b.recipe.Attachments, func(at recipe.Attachment) bool { return at.ID == id && at.Path == rel })
	if _, err := os.Stat(path); err == nil && !owned {
		return "", refuse("%s already holds another file (an attached one?): pick another id", rel)
	}
	sum := recipe.Hash(data)
	next, err := clone(b.recipe)
	if err != nil {
		return "", err
	}
	att := recipe.Attachment{ID: id, Kind: kind, Path: rel, SHA256: sum, Source: source}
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
		return "", refuse("the recipe does not validate with the attachment: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return sum, b.writeRecipe(next)
}
