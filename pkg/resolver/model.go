package resolver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// Model is a model-backed resolver: on a blocker of one of its Kinds it
// shows the decider the blocker's frame and state and the recipe's
// recoveries (Blocker.Recoveries), runs the recovery the model chose, and
// reports Resolved once the screen changed. It is bounded in every
// direction: the model only picks among the recipe's own nodes or "none";
// a round is one call; Rounds bounds the calls per blocker; the decider is
// a decider.Capped with the run's dollar and call caps; a nested blocker
// (one a recovery raised) is declined; and whatever it cannot fix it
// declines (NotMine), so the configured last resolver pauses or stops as
// it would without a model.
type Model struct {
	Decider decider.Decider
	// Kinds are the blocker kinds it handles (default: DefaultKinds). A
	// resource-delta blocker is a fact a model cannot change.
	Kinds []string
	// Rounds is the most choose-run-observe rounds per blocker (default 2).
	Rounds int
	// Settle is the wait after a recovery before the screen is observed
	// (default 1.5 s).
	Settle time.Duration
	// Threshold is the luminance-grid distance that counts as a changed
	// screen when the catalog cannot tell (default 0.08, as Pause).
	Threshold float64
	// Rules is the recipe's context for the model: the game, what the run
	// does, what the recoveries are for.
	Rules string
	// MaxWidth bounds the frame sent to the model (default 1024 px): the
	// spend guard prices an inline PNG by its pixels.
	MaxWidth int
	// MinConfidence is the probability below which a choice is "none"
	// (default 0.5).
	MinConfidence float64
}

func (Model) Name() string { return "model" }

// none is the choice that declines every recovery.
const none = "none"

type modelState struct {
	Kind   string   `json:"kind"`
	Node   string   `json:"node"`
	Screen string   `json:"screen,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Round  int      `json:"round"`
	Tried  []string `json:"tried,omitempty"`
}

func (m Model) Resolve(ctx context.Context, b Blocker) (Outcome, string, error) {
	kinds := m.Kinds
	if len(kinds) == 0 {
		kinds = DefaultKinds
	}
	switch {
	case m.Decider == nil:
		return NotMine, "no decider", nil
	case b.Nested:
		return NotMine, "nested blocker: a recovery's own blocker is not resolved by the model", nil
	case !slices.Contains(kinds, b.Kind):
		return NotMine, fmt.Sprintf("kind %s is not one the model handles", b.Kind), nil
	case len(b.Recoveries) == 0 || b.Actor == nil:
		return NotMine, "the recipe lists no recoveries", nil
	}
	rounds, settle, threshold, minConf := m.Rounds, m.Settle, m.Threshold, m.MinConfidence
	if rounds <= 0 {
		rounds = 2
	}
	if settle <= 0 {
		settle = 1500 * time.Millisecond
	}
	if threshold <= 0 {
		threshold = 0.08
	}
	if minConf <= 0 {
		minConf = 0.5
	}
	choices := make([]nav.Choice, 0, len(b.Recoveries)+1)
	for _, r := range b.Recoveries {
		choices = append(choices, nav.Choice{ID: r.Node, Description: r.Description})
	}
	choices = append(choices, nav.Choice{ID: none, Description: "None of the listed recoveries fits this screen; let the next resolver inspect it (computer use when enabled)."})
	frame, screen := b.Frame, b.Screen
	var tried []string
	var log []string
	for round := 1; round <= rounds; round++ {
		if err := ctx.Err(); err != nil {
			return Failed, strings.Join(log, "; "), err
		}
		state, _ := json.Marshal(modelState{Kind: b.Kind, Node: b.Node, Screen: screen, Reason: b.Reason, Round: round, Tried: tried})
		scores, err := m.rank(ctx, string(state), choices, frame)
		if err != nil {
			log = append(log, fmt.Sprintf("round %d: %v", round, err))
			return NotMine, strings.Join(log, "; "), nil
		}
		top := scores[0]
		if top.ChoiceID == none || top.Probability < minConf {
			log = append(log, fmt.Sprintf("round %d: model chose %s (p=%.2f)", round, top.ChoiceID, top.Probability))
			return NotMine, strings.Join(log, "; "), nil
		}
		tried = append(tried, top.ChoiceID)
		if b.Tried != nil {
			*b.Tried = append(*b.Tried, top.ChoiceID)
		}
		actErr := b.Actor.Act(ctx, top.ChoiceID)
		select {
		case <-ctx.Done():
			return Failed, strings.Join(log, "; "), ctx.Err()
		case <-time.After(settle):
		}
		obs, obsErr := b.Actor.Observe(ctx)
		step := fmt.Sprintf("round %d: ran %s (p=%.2f%s)", round, top.ChoiceID, top.Probability, reason(top.Reason))
		if actErr != nil {
			step += ": " + actErr.Error()
		}
		if obsErr != nil {
			log = append(log, step+"; observe: "+obsErr.Error())
			continue
		}
		if changed(screen, obs, frame, threshold) {
			log = append(log, step+fmt.Sprintf("; screen %q → %q", screen, obs.Screen))
			return Resolved, strings.Join(log, "; "), nil
		}
		log = append(log, step+"; screen unchanged")
		frame, screen = obs.Frame, obs.Screen
	}
	return NotMine, strings.Join(log, "; "), nil
}

func reason(s string) string {
	if s == "" {
		return ""
	}
	return ", " + s
}

// rank asks the decider, with the frame when it takes one.
func (m Model) rank(ctx context.Context, state string, choices []nav.Choice, frame image.Image) ([]decider.ScoredChoice, error) {
	if v, ok := m.Decider.(decider.VisualDecider); ok && frame != nil {
		return v.RankVisualChoices(ctx, state, m.Rules, choices, EncodeFrame(frame, m.MaxWidth))
	}
	return m.Decider.RankChoices(ctx, state, m.Rules, choices)
}

// changed is Pause's rule: another known screen, or a frame that differs
// from the blocker's by more than threshold on the luminance grid.
func changed(screen string, obs Observation, frame image.Image, threshold float64) bool {
	if screen != "" && obs.Screen != "" && obs.Screen != "unknown" && obs.Screen != "ambiguous" {
		return obs.Screen != screen
	}
	base, cur := Grid(frame), Grid(obs.Frame)
	return base != nil && cur != nil && base.Distance(cur) > threshold
}

// EncodeFrame is the frame as a PNG no wider than maxWidth (default 1024),
// scaled with the aspect ratio kept.
func EncodeFrame(img image.Image, maxWidth int) []byte {
	b, _, _ := encodeFrameScaled(img, maxWidth)
	return b
}

// encodeFrameScaled is EncodeFrame with the encoded size, which a
// computer-use resolver needs to scale the model's coordinates back.
func encodeFrameScaled(img image.Image, maxWidth int) ([]byte, int, int) {
	if img == nil {
		return nil, 0, 0
	}
	if maxWidth <= 0 {
		maxWidth = 1024
	}
	b := img.Bounds()
	if b.Dx() > maxWidth {
		h := b.Dy() * maxWidth / b.Dx()
		dst := image.NewRGBA(image.Rect(0, 0, maxWidth, max(h, 1)))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, 0
	}
	return buf.Bytes(), img.Bounds().Dx(), img.Bounds().Dy()
}
