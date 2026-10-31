package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// FrameFitArgs is map_frame_fit.
type FrameFitArgs struct {
	ID        string       `json:"id"`
	Image     string       `json:"image"`
	Units     string       `json:"units"`
	Points    []FramePoint `json:"points"`
	Tolerance float64      `json:"tolerance"`
}

// ProbeArgs is minimap_probe.
type ProbeArgs struct {
	Image   string      `json:"image"`
	Minimap string      `json:"minimap"`
	Near    *[2]float64 `json:"near"`
}

func (b *Build) frameTools() {
	define(b, "map_frame_fit", "Fit a map_frame (pixel = origin + coordinate × scale, y_axis down or up) to two or more landmarks: a world coordinate {x, y} from a route or the task and the world-map pixel {px, py} it lies at, from a feature_match or template_match hit on the map image or a position the user gave. Refused when x and y scales disagree beyond tolerance. Writes attachments/<id>.json, registers it as a map_frame of the world_map image and reports each point's residual in map pixels.",
		jsonschema.Annotations{
			"FrameFitArgs.id":        {Pattern: attachmentID.String()},
			"FrameFitArgs.image":     {Description: "The world_map attachment id."},
			"FrameFitArgs.units":     {Description: "The coordinates' units, as the route names them (e.g. \"world\")."},
			"FrameFitArgs.points":    {MinItems: jsonschema.Int(2), MaxItems: jsonschema.Int(64)},
			"FrameFitArgs.tolerance": {Minimum: jsonschema.Float(0.001), Maximum: jsonschema.Float(0.2), Description: "Largest relative disagreement of the x and y scales, such as 0.03."},
			"FramePoint.note":        {Description: "Where the coordinate and the pixel came from (a call id, a route waypoint)."},
		},
		false, false, b.mapFrameFit)
	define(b, "minimap_probe", "Run the minimap localizer once on a stored frame, as AliceNavigate would: the masked minimap circle feature-matched on the world_map of the block's map_frame through the engine. Returns the fix in map pixels and frame units, the inliers, the matched box and the scale it implies (box side / minimap diameter), or the best candidates when it misses. Use it to measure scale and check min_inliers before writing the node; scale 0 accepts any box size. A hit on a live frame measures the minimap's square.",
		jsonschema.Annotations{
			"ProbeArgs.image":   {Pattern: imageID},
			"ProbeArgs.minimap": {Description: "JSON text of the localizer's minimap block, as AliceNavigate takes it: {center, radius, arrow, frame, scale, block, min_inliers, detector}."},
			"ProbeArgs.near":    {Description: "[px, py] a previous fix in map pixels, to search the block around it first (needs a scale, which sizes the block); null searches the whole map."},
		},
		false, false, b.minimapProbe)
}

func (b *Build) mapFrameFit(_ context.Context, c *Call, a FrameFitArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("write the recipe's manifest with recipe_patch before adding a map frame")
	}
	var world *recipe.Attachment
	for i := range b.recipe.Attachments {
		if at := &b.recipe.Attachments[i]; at.ID == a.Image && at.Kind == recipe.KindWorldMap {
			world = at
		}
	}
	if world == nil {
		return nil, "", refuse("%q is not a world_map attachment of the recipe", a.Image)
	}
	if err := b.attachmentFree(a.ID, recipe.KindMapFrame); err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(b.S.RecipeDir, filepath.FromSlash(world.Path)))
	if err != nil {
		return nil, "", err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", refuse("world map %s: %v", a.Image, err)
	}
	for i, p := range a.Points {
		if p.PX < 0 || p.PY < 0 || p.PX > float64(cfg.Width) || p.PY > float64(cfg.Height) {
			return nil, "", refuse("points[%d]: pixel (%g, %g) lies outside the %dx%d world map", i, p.PX, p.PY, cfg.Width, cfg.Height)
		}
	}
	fit, err := fitMapFrame(a.Points, a.Tolerance)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	f := fit.Frame
	f.ID, f.Image, f.Units = a.ID, a.Image, strings.TrimSpace(a.Units)
	if err := f.Validate(); err != nil {
		return nil, "", refuse("%v", err)
	}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, "", err
	}
	var notes []string
	residuals := make([]map[string]any, len(a.Points))
	for i, p := range a.Points {
		notes = append(notes, shorten(p.Note, 40))
		residuals[i] = map[string]any{"note": p.Note, "px": round2(fit.Residuals[i])}
	}
	rel := attachmentsDir + "/" + a.ID + ".json"
	source := fmt.Sprintf("map_frame_fit %s: %d landmarks (%s), residual rms %.2f px, max %.2f px", c.Evidence(), len(a.Points), strings.Join(notes, "; "), fit.RMS, fit.Max)
	sum, err := b.writeAttachment(rel, append(out, '\n'), a.ID, recipe.KindMapFrame, source)
	if err != nil {
		return nil, "", err
	}
	return map[string]any{"attachment": a.ID, "path": rel, "sha256": sum, "origin_x": f.OriginX, "origin_y": f.OriginY, "scale": f.Scale, "y_axis": f.YAxis,
			"scale_x": fit.ScaleX, "scale_y": fit.ScaleY, "residuals": residuals, "rms_px": round2(fit.RMS), "max_px": round2(fit.Max)},
		fmt.Sprintf("%s scale %.4g y %s, rms %.2f px", rel, f.Scale, f.YAxis, fit.RMS), nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func (b *Build) minimapProbe(ctx context.Context, c *Call, a ProbeArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("there is no recipe yet")
	}
	var spec node.MinimapSpec
	if err := strictDecode(a.Minimap, &spec); err != nil {
		return nil, "", refuse("minimap: %v", err)
	}
	check := spec
	if spec.Scale == 0 {
		if spec.Block != 0 || a.Near != nil {
			return nil, "", refuse("without a scale the probe searches the whole map: leave block 0 and near null")
		}
		check.Scale = 1
	}
	if err := check.Validate(); err != nil {
		return nil, "", refuse("minimap: %v", err)
	}
	l, err := recipe.Load(b.S.RecipeDir)
	if err != nil {
		return nil, "", refuse("recipe check fails: %v", err)
	}
	frame, err := l.MapFrame(spec.Frame)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	world, err := l.WorldMap(frame.Image)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	img, info, err := b.images.get(a.Image)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	if err := b.ensureLoaded(ctx); err != nil {
		return nil, "", err
	}
	anchor, err := b.probeAnchor(ctx, c, a.Image, &spec)
	if err != nil {
		return nil, "", err
	}
	square := spec.Circle()
	if !square.In(img.Bounds()) {
		return nil, "", refuse("the minimap's square %v lies outside the %dx%d frame", square, img.Bounds().Dx(), img.Bounds().Dy())
	}
	var last []nav.FeatureHit
	searches := 0
	m := spec.NewMinimap(world, func(detector string, count int) nav.FeatureMatcher {
		return nav.FeatureMatcherFunc(func(t, s image.Image) ([]nav.FeatureHit, error) {
			searches++
			hits, err := b.backend.MatchFeatures(ctx, t, s, detector, count)
			last = hits
			return hits, err
		})
	})
	if a.Near != nil {
		m.Previous = &nav.Point{X: a.Near[0], Y: a.Near[1]}
	}
	fix, ok, err := m.Locate(nav.Frame{Image: img})
	if err != nil {
		return nil, "", err
	}
	// The box's mean side over the minimap's diameter: map pixels per
	// minimap pixel, the block's scale.
	diameter := float64(2 * spec.Radius)
	scaleOf := func(r image.Rectangle) float64 { return math.Round(float64(r.Dx()+r.Dy())/2/diameter*1000) / 1000 }
	sq := [4]int{square.Min.X, square.Min.Y, square.Dx(), square.Dy()}
	out := map[string]any{"image": a.Image, "live": info.Live, "hit": ok, "searches": searches, "square": sq, "min_inliers": m.MinInliers}
	if anchor != nil {
		out["anchor"] = anchor
	}
	if !ok {
		var candidates []map[string]any
		for i, h := range last {
			if i == 5 {
				break
			}
			candidates = append(candidates, map[string]any{"box": boxOf(h.Box), "count": h.Count, "scale": scaleOf(h.Box)})
		}
		out["candidates"] = candidates
		return out, fmt.Sprintf("no fix on %s (%d searches)", a.Image, searches), nil
	}
	x, y := frame.Coordinate(fix.Position.X, fix.Position.Y)
	hit := *m.Match
	out["map_px"] = [2]float64{fix.Position.X, fix.Position.Y}
	out["position"] = [2]float64{round2(x), round2(y)}
	out["units"] = frame.Units
	out["inliers"] = hit.Count
	out["box"] = boxOf(hit.Box)
	out["scale"] = scaleOf(hit.Box)
	if info.Live {
		remember(b.S.Measurements.Rects, rectKey(sq), c.Evidence())
		out["measured"] = "the minimap square " + rectKey(sq)
	}
	return out, fmt.Sprintf("fix (%.1f, %.1f) %s, %d inliers, scale %.3g", x, y, frame.Units, hit.Count, out["scale"]), nil
}

func boxOf(r image.Rectangle) [4]int { return [4]int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()} }

// probeAnchor template-matches the block's anchor on the frame, as the leg
// does at its start, and moves the probed circle to the box plus the
// offset when it hits. A hit on a live frame measures the anchor's box.
func (b *Build) probeAnchor(ctx context.Context, c *Call, id string, spec *node.MinimapSpec) (map[string]any, error) {
	if spec.Anchor == nil {
		return nil, nil
	}
	name, err := b.templatePath(spec.Anchor.Template)
	if err != nil {
		return nil, err
	}
	threshold := spec.Anchor.Threshold
	if threshold == 0 {
		threshold = .8
	}
	got, _, err := b.recognize(ctx, c, id, recipe.Recognition{Type: recipe.TemplateMatch,
		Image: &recipe.ImageParams{Templates: []string{name}, Threshold: []float64{threshold}, Method: 5, OrderBy: "Score"}}, "")
	if err != nil {
		return nil, err
	}
	if !got.Hit || len(got.Hits) == 0 {
		return map[string]any{"hit": false, "center": spec.Center}, nil
	}
	box := got.Hits[0].Box
	spec.Center = [2]int{box[0] + spec.Anchor.Offset[0], box[1] + spec.Anchor.Offset[1]}
	return map[string]any{"hit": true, "box": box, "score": got.Hits[0].Score, "center": spec.Center}, nil
}
