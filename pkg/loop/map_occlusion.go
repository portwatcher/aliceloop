package loop

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type mapTargetAnchor struct {
	image          image.Image
	box, player    image.Rectangle
	name           string
	at             time.Time
	capture        int
	tracked        int
	phaseX, phaseY float64
}

func textBlockBox(b bridge.TextBlock) image.Rectangle {
	return image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)
}

func templateThreshold(roi recipe.ROI) float64 {
	if roi.Threshold == 0 {
		return .9
	}
	return roi.Threshold
}

// trackMapTarget uses only this run's frozen, directly observed map anchor.
// Registration is always against that anchor; inferred frames never replace
// it. A tracked target is explicitly marked and cannot complete a stage on
// arrival alone (the opt-in schema requires a world-observed until).
func (e *Engine) trackMapTarget(ctx context.Context, frame *mapObservation, goal *recipe.NavigateGoal, now time.Time) (string, error) {
	started := time.Now()
	m := e.Recipe.Navigation.Map
	if m.TargetOcclusion == nil || goal == nil || goal.Target != recipe.TargetMapPOI {
		return "", nil
	}
	n := e.nav
	n.mapSequence++
	frame.Readings["map_capture"] = fmt.Sprintf("capture %d at %s", n.mapSequence, now.UTC().Format(time.RFC3339Nano))
	players := frame.Blocks[m.Player]
	if len(players) != 1 || !strings.HasPrefix(frame.Readings[m.Player], "match ") || players[0].Confidence < templateThreshold(e.Recipe.Perception.ROIs[m.Player]) {
		return "target tracking requires a fresh player match", nil
	}
	playerBox := textBlockBox(players[0])
	if !playerBox.In(frame.Image.Bounds()) || playerBox.Empty() {
		return "target tracking player bounds are invalid", nil
	}
	roi := e.Recipe.Perception.ROIs[goal.POI]
	target := e.scaledTemplate(goal.POI, e.templates[goal.POI], frame.Image.Bounds())
	region, err := bridge.PixelRect(frame.Image, roi.Rect)
	if err != nil {
		return "", err
	}
	if len(frame.Blocks[goal.POI]) != 0 {
		if !strings.HasPrefix(frame.Readings[goal.POI], "match ") {
			return "only a direct target match may replace the map anchor", nil
		}
		// A single-best detection is insufficient as a permanent anchor.
		// Verify there is exactly one distinct target in the same capture.
		matches, err := e.directMapTemplateMatches(ctx, frame, goal.POI, roi, target, region)
		if err != nil {
			return "", err
		}
		if len(matches) != 1 || len(frame.Blocks[goal.POI]) != 1 || matches[0].Box != textBlockBox(frame.Blocks[goal.POI][0]) {
			return "target tracking requires one unambiguous direct target", nil
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n.mapAnchor = &mapTargetAnchor{image: frame.Image, box: matches[0].Box, player: playerBox, name: goal.POI, at: now, capture: n.mapSequence, phaseX: matches[0].PhaseX, phaseY: matches[0].PhaseY}
		frame.Readings[goal.POI] += fmt.Sprintf(" direct_anchor %d", n.mapSequence)
		if roi.Sampling == "half_pixel" {
			frame.Readings[goal.POI] += fmt.Sprintf(" direct_phase %.1f,%.1f support %d", matches[0].PhaseX, matches[0].PhaseY, matches[0].Support)
		}
		return "", nil
	}
	anchor := n.mapAnchor
	if anchor == nil || anchor.name != goal.POI {
		return "target not found; no directly observed map anchor", nil
	}
	if anchor.phaseX != 0 || anchor.phaseY != 0 {
		// Existing visibility/occluder geometry is integer-aligned. A fresh
		// fractional match proves the direct location, but cannot authorize
		// that geometry or its deep-occlusion exception on a later miss.
		return "target not found; fractional direct anchor requires a new direct match before occlusion tracking", nil
	}
	policy := m.TargetOcclusion.Effective()
	age := now.Sub(anchor.at)
	if age < 0 || age > time.Duration(policy.MaxAgeMS)*time.Millisecond || anchor.tracked >= policy.MaxFixes {
		return "target occlusion tracking expired; a new direct target is required", nil
	}
	registration, err := nav.RegisterMapTranslation(ctx, anchor.image, frame.Image, anchor.box,
		[]image.Rectangle{anchor.player}, []image.Rectangle{playerBox})
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "target occlusion registration rejected: " + err.Error(), nil
	}
	predicted := anchor.box.Add(registration.Delta)
	if !predicted.In(region) || predicted.Empty() {
		return "tracked target leaves the declared map region", nil
	}
	player := e.scaledTemplate(m.Player, e.templates[m.Player], frame.Image.Bounds())
	angle := 0.0
	if e.Recipe.Perception.ROIs[m.Player].Rotations > 0 {
		var ok bool
		angle, ok = nav.RotationReading(frame.Readings[m.Player])
		if !ok {
			return "target tracking has no fresh player orientation for its alpha support", nil
		}
	}
	uncertainty := int(math.Ceil(math.Max(1, registration.ResidualPx)))
	covered, err := minimumTargetOcclusion(target, predicted, player, playerBox, angle, uncertainty)
	if err != nil {
		return "target occlusion support rejected: " + err.Error(), nil
	}
	visibleScore, visible, total, err := ocr.TemplateVisibleScore(frame.Image, target, predicted, player, playerBox, angle)
	if err != nil {
		return "target visibility rejected: " + err.Error(), nil
	}
	registered := predicted
	certainVisible, certainTotal := visible, total
	visibilitySupport := "certain"
	commonScore, commonSupport := visibleScore, visible
	verification, phaseX, phaseY := "occluded", 0.0, 0.0
	if covered < .01 {
		// A raster phase change is not evidence of occlusion. It may only
		// survive registration by verifying ALL original target samples at
		// the unchanged threshold, within the same uncertainty window.
		phase, found, err := ocr.RefineRegisteredTemplatePhase(ctx, frame.Image, target, predicted, region, uncertainty, templateThreshold(roi))
		if err != nil {
			return "", err
		}
		if !found {
			return "missing target is not covered by the observed player alpha support and full-support phase verification failed", nil
		}
		predicted, visibleScore, visible = phase.Box, phase.Score, phase.Support
		total, commonSupport, commonScore = phase.Support, phase.Support, phase.Score
		verification, phaseX, phaseY = "full_support_phase", phase.PhaseX, phase.PhaseY
	} else if certainVisible >= max(8, int(math.Ceil(float64(total)*.1))) {
		// Matching intentionally drops partially supported pixels when scaling
		// an alpha template. Those boundary pixels are uncertain, not evidence
		// that the target behind them is visible. Derive the possible footprint
		// from the original asset, while retaining the certain-overlap proof.
		possible, err := ocr.OccluderPossibleSupport(ctx, e.templates[m.Player], playerBox.Size(), angle)
		if err != nil {
			return "", err
		}
		visibleScore, visible, total, err = ocr.TemplateVisibleScore(frame.Image, target, predicted, possible, playerBox, 0)
		if err != nil {
			return "target visibility rejected: " + err.Error(), nil
		}
		if visible < max(8, int(math.Ceil(float64(total)*.1))) {
			return "possible occluder footprint leaves insufficient verified target support", nil
		}
		commonScore, commonSupport = visibleScore, visible
		visibilitySupport = "bilinear_possible"
		if visibleScore < templateThreshold(roi) {
			refined, found, err := ocr.RefineVisibleTemplate(ctx, frame.Image, target, predicted, region, possible, playerBox, 0, uncertainty, templateThreshold(roi))
			if err != nil {
				return "", err
			}
			if !found {
				return "uncovered target pixels do not match the directly observed target", nil
			}
			predicted, visibleScore, visible = refined.Box, refined.Score, refined.Visible
			commonScore, commonSupport = refined.CommonScore, refined.Common
			phaseX, phaseY = refined.PhaseX, refined.PhaseY
			if phaseX != 0 || phaseY != 0 {
				verification = "occluded_phase"
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	processing := time.Since(started)
	if !frame.capturedAt.IsZero() {
		processing = time.Since(frame.capturedAt)
	}
	age += processing
	if age > time.Duration(policy.MaxAgeMS)*time.Millisecond {
		return "target occlusion tracking expired during registration", nil
	}
	anchor.tracked++
	frame.trackingDeadline = anchor.at.Add(time.Duration(policy.MaxAgeMS) * time.Millisecond)
	reading := fmt.Sprintf("tracked anchor_capture %d anchor_at %s age_ms %d fix %d/%d translation %d,%d support %d/%d score %.4f residual_px %.2f occluded_min %.4f uncertainty_px %d visible %d/%d visible_score %.4f registered_box %v chosen_box %v refinement %d,%d common %d common_score %.4f verification %s phase %.2f,%.2f",
		anchor.capture, anchor.at.UTC().Format(time.RFC3339Nano), age.Milliseconds(), anchor.tracked, policy.MaxFixes,
		registration.Delta.X, registration.Delta.Y, registration.Support, registration.Candidates,
		registration.MeanScore, registration.ResidualPx, covered, uncertainty, visible, total, visibleScore, registered, predicted, predicted.Min.X-registered.Min.X, predicted.Min.Y-registered.Min.Y, commonSupport, commonScore, verification, phaseX, phaseY)
	reading += fmt.Sprintf(" registered_certain_visible %d/%d visibility_support %s", certainVisible, certainTotal, visibilitySupport)
	frame.Readings[goal.POI] = reading
	if roi.Sampling == "half_pixel" {
		frame.Readings[goal.POI] += fmt.Sprintf(" anchor_phase %.1f,%.1f", anchor.phaseX, anchor.phaseY)
	}
	frame.Blocks[goal.POI] = []bridge.TextBlock{{Text: goal.POI, Confidence: registration.MeanScore,
		X: predicted.Min.X, Y: predicted.Min.Y, W: predicted.Dx(), H: predicted.Dy()}}
	return "", nil
}

// Require overlap throughout the registration's pixel uncertainty, not just
// at one estimated edge that could disappear with a one-pixel shift.
func minimumTargetOcclusion(target image.Image, box image.Rectangle, player image.Image, playerBox image.Rectangle, angle float64, radius int) (float64, error) {
	minimum := 1.0
	for y := -radius; y <= radius; y++ {
		for x := -radius; x <= radius; x++ {
			fraction, err := ocr.TemplateOcclusion(target, box.Add(image.Pt(x, y)), player, playerBox, angle)
			if err != nil {
				return 0, err
			}
			minimum = math.Min(minimum, fraction)
		}
	}
	return minimum, nil
}
