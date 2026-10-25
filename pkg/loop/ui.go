package loop

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// maxUICandidates keeps the candidate list within what every decider
// accepts (logprobs letters A–Z) next to a few recipe choices.
const maxUICandidates = 20

// uiProgress counts taps and path waits on one observed menu page. Noisy OCR
// strings and choosing another label are not evidence that the page advanced.
type uiProgress struct {
	stage     int
	label     string
	repeats   int
	tapped    []string
	screen    uiScreen
	otherHash string
	focus     *uiFocusState
}

type uiCandidate struct {
	id    string
	block bridge.TextBlock
}

// uiCandidates turns screen text into tappable candidates in reading order,
// without labels the goal must avoid and without exact duplicates.
func uiCandidates(blocks []bridge.TextBlock, avoid []string) []uiCandidate {
	sorted := append([]bridge.TextBlock(nil), blocks...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if abs(sorted[i].Y-sorted[j].Y) > max(sorted[i].H, sorted[j].H)/2 {
			return sorted[i].Y < sorted[j].Y
		}
		return sorted[i].X < sorted[j].X
	})
	seen := map[string]bool{}
	var out []uiCandidate
	for _, b := range sorted {
		text := strings.TrimSpace(b.Text)
		key := fmt.Sprintf("%s@%d,%d", text, b.X, b.Y)
		if text == "" || b.W <= 0 || b.H <= 0 || seen[key] || avoided(text, avoid) {
			continue
		}
		seen[key] = true
		out = append(out, uiCandidate{id: fmt.Sprintf("ui_tap_%d", len(out)+1), block: b})
	}
	return out
}

func avoided(text string, avoid []string) bool {
	lower := strings.ToLower(text)
	for _, a := range avoid {
		if strings.Contains(lower, strings.ToLower(strings.TrimSpace(a))) {
			return true
		}
	}
	return false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// pathCandidate returns the visible candidate for the furthest label of a
// known menu chain, so a screen that already shows a later step skips ahead.
func pathCandidate(candidates []uiCandidate, path []string) (uiCandidate, bool) {
	blocks := make([]bridge.TextBlock, len(candidates))
	for i, c := range candidates {
		blocks[i] = c.block
	}
	for i := len(path) - 1; i >= 0; i-- {
		b, ok := nav.BestLabel(blocks, path[i])
		if !ok {
			continue
		}
		for _, c := range candidates {
			if c.block == b {
				return c, true
			}
		}
	}
	return uiCandidate{}, false
}

func (e *Engine) planItem() string {
	for _, row := range e.Recipe.TrackPlan(e.stageIndex, e.taskIndex, false) {
		if row.Status == "in_progress" {
			return row.Title
		}
	}
	return ""
}

// uiAction taps a visible path label locally, or waits for that explicit path
// to appear. Only goals without a path rank other text and unguarded choices.
// An unchanged screen eventually escalates, including while waiting.
func (e *Engine) uiAction(ctx context.Context, state blackboard.WorldState, unguarded []recipe.Choice, png []byte) (*action, string, error) {
	r := e.Recipe
	stage := r.Stages[e.stageIndex]
	g := *stage.UI
	roi, err := r.ScreenTextROI(g)
	if err != nil {
		return nil, "", err
	}
	if g.Require != nil {
		if err := e.checkUIRequirement(g, state.ROIReadings); err != nil {
			e.emitInputGuard(err.Error(), state.ROIReadings, png)
			return nil, "", err
		}
		if len(g.Path) == 0 && g.Selector == nil && g.Focus == nil && len(unguarded) > 0 {
			return nil, "", fmt.Errorf("ui.require cannot authorize unguarded UI fallback macros")
		}
	}
	if e.ui.stage != e.stageIndex {
		e.ui = uiProgress{stage: e.stageIndex}
	}
	limit := r.Escalation.Effective().NoChangeRepeats
	if limit == 0 {
		limit = 3
	}
	e.observeUIProgress(e.Blackboard.Blocks(roi))
	if e.ui.repeats >= limit {
		return nil, fmt.Sprintf("no progress after %d UI actions on the same screen in stage %s (last label %q)", e.ui.repeats, stage.ID, e.ui.label), nil
	}
	if g.Selector != nil {
		return e.uiSelectorAction(ctx, state, g, roi, png)
	}
	if g.Focus != nil {
		return e.uiFocusAction(g), "", nil
	}
	candidates := uiCandidates(e.Blackboard.Blocks(roi), g.Avoid)
	if c, ok := pathCandidate(candidates, g.Path); ok {
		return uiTap(c, 1, "path label"), "", nil
	}
	if len(g.Path) > 0 {
		// Missing labels can be a transient page or OCR dropout. An explicit
		// path is a selection boundary, not permission to tap unrelated text or
		// invoke an unguarded fallback. The outer loop supplies the tick interval.
		choice := recipe.Choice{ID: "ui_wait:path", Description: "Wait for a visible UI path label",
			Steps: []recipe.Step{{Action: "wait", DurationMS: 1, Timing: "exact"}}}
		return &action{choice: choice, uiWait: true, scores: only(choice.ID, "no visible path label; observe again")}, "", nil
	}
	// Known labels must be searched over the full frame: inventory text can
	// otherwise consume the ranking budget before a footer button is seen.
	// Bound only the candidates sent to a model, after local path matching.
	if len(candidates) > maxUICandidates {
		candidates = candidates[:maxUICandidates]
	}
	if len(candidates) == 0 && len(unguarded) == 0 {
		return nil, fmt.Sprintf("no UI candidate on screen for goal %q in stage %s", g.Goal, stage.ID), nil
	}
	choices := append([]recipe.Choice(nil), unguarded...)
	ui := &blackboard.UIState{Goal: g.Goal, PlanItem: e.planItem(), Path: g.Path, Tapped: e.ui.tapped}
	byID := map[string]uiCandidate{}
	for _, c := range candidates {
		byID[c.id] = c
		x, y := c.block.X+c.block.W/2, c.block.Y+c.block.H/2
		choices = append(choices, recipe.Choice{ID: c.id, Description: fmt.Sprintf("Tap the on-screen text %q at %d,%d", c.block.Text, x, y)})
		ui.Candidates = append(ui.Candidates, blackboard.UICandidate{ID: c.id, Text: c.block.Text, X: x, Y: y})
	}
	state.UI = ui
	scores, err := e.rank(ctx, blackboard.BuildTacticalStateJSON(state), choices, png)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, fmt.Sprintf("no UI candidate matches goal %q: %v", g.Goal, err), nil
	}
	if c, ok := byID[scores[0].ChoiceID]; ok {
		a := uiTap(c, scores[0].Probability, scores[0].Reason)
		a.scores = append(a.scores, scores[1:]...)
		return a, "", nil
	}
	for _, c := range unguarded {
		if c.ID == scores[0].ChoiceID {
			return &action{choice: c, scores: scores}, "", nil
		}
	}
	return nil, "", fmt.Errorf("decider chose unknown UI action %q", scores[0].ChoiceID)
}

func uiTap(c uiCandidate, p float64, reason string) *action {
	b := c.block
	choice := recipe.Choice{ID: "ui_tap:" + b.Text, Description: fmt.Sprintf("Tap %q", b.Text)}
	return &action{choice: choice, block: &b, scores: []decider.ScoredChoice{{ChoiceID: choice.ID, Probability: p, Reason: reason}}}
}

// noteUITap counts every attempted UI tap. observeUIProgress resets the count
// only after a subsequent observation supplies evidence of a page transition.
func (e *Engine) noteUITap(label string) {
	e.ui.label = label
	e.ui.repeats++
	e.ui.tapped = append(e.ui.tapped, label)
	if len(e.ui.tapped) > 8 {
		e.ui.tapped = e.ui.tapped[len(e.ui.tapped)-8:]
	}
}
