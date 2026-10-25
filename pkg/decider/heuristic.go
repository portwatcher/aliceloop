package decider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type RuleHeuristicDecider struct{}

func matchChoice(choices []recipe.Choice, prefixes ...string) int {
	for _, p := range prefixes {
		for i, c := range choices {
			if c.ID == p || strings.HasSuffix(p, "_") && strings.HasPrefix(c.ID, p) {
				return i
			}
		}
	}
	return -1
}

func (RuleHeuristicDecider) Name() string { return "heuristic" }
func (RuleHeuristicDecider) RankChoices(ctx context.Context, state, rules string, choices []recipe.Choice) ([]ScoredChoice, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	var s blackboard.WorldState
	if e := json.Unmarshal([]byte(state), &s); e != nil {
		return nil, e
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("no choices")
	}
	if s.UI != nil && len(s.UI.Candidates) > 0 {
		if scores, ok := rankUI(*s.UI, choices); ok {
			return Normalize(scores, choices)
		}
		for _, c := range choices {
			if c.Fallback {
				return Normalize([]ScoredChoice{{ChoiceID: c.ID, Probability: 1, Reason: "fallback action"}}, choices)
			}
		}
		return nil, fmt.Errorf("no screen text relates to the UI goal %q", s.UI.Goal)
	}
	desired, reason, confidence := "move_forward_probe", "probe camera heading", .85
	prompt := strings.ToLower(s.ROIReadings["center_prompt"])
	gauge, e := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(s.ROIReadings["flight_gauge"]), "%"), 64)
	zThreshold := math.Max(4, s.ArrivalRadius)
	winner := -1
	if s.NextTask == "" {
		for i, c := range choices {
			if c.Reflex && c.When != nil && c.When.Match(s.ROIReadings, s.LastAction) {
				winner = i
				reason = "reflex trigger"
				confidence = .98
				break
			}
		}
		if winner < 0 {
			for i, c := range choices {
				if c.When != nil && c.When.Match(s.ROIReadings, s.LastAction) {
					winner = i
					reason = "matched when condition"
					confidence = .96
					break
				}
			}
		}
	}
	if winner < 0 {
		switch {
		case s.NextTask != "":
			desired = s.NextTask
			reason = "next ordered task"
			confidence = .99
		case strings.Contains(prompt, "open") || strings.Contains(prompt, "gather") || strings.Contains(prompt, "[f]"):
			desired = "interact_"
			reason = "interaction prompt"
			confidence = .95
		case s.IsStuck:
			desired = "unstuck_"
			reason = "movement blocked"
			confidence = .92
		case e == nil && gauge < 30:
			desired = "use_flight_potion"
			reason = "low flight gauge"
			confidence = .95
		case !s.HeadingKnown:
		case s.DistanceToWaypoint <= s.ArrivalRadius:
			desired = "spiral_search_"
			reason = "search near waypoint"
		case s.ElevationDiffZ > zThreshold && matchChoice(choices, "ascend_", "fly_up") >= 0:
			winner = matchChoice(choices, "ascend_", "fly_up")
			reason = "positive elevation difference"
			confidence = .86
		case s.ElevationDiffZ < -zThreshold && matchChoice(choices, "descend_", "fly_down") >= 0:
			winner = matchChoice(choices, "descend_", "fly_down")
			reason = "negative elevation difference"
			confidence = .86
		case s.AngleErrorDeg > 20:
			desired = "turn_right"
			reason = "positive heading error"
		case s.AngleErrorDeg < -20:
			desired = "turn_left"
			reason = "negative heading error"
		default:
			reason = "advance toward waypoint"
		}
	}
	if winner < 0 {
		winner = matchChoice(choices, desired)
	}
	if winner < 0 {
		for i, c := range choices {
			if c.Fallback {
				winner = i
				reason = "fallback action"
				confidence = .85
				break
			}
		}
	}
	if winner < 0 {
		return nil, fmt.Errorf("offline rules need choice %q; configure a tactical model for custom choices", desired)
	}
	scores := make([]ScoredChoice, len(choices))
	for i, c := range choices {
		p := 0.0
		if len(choices) > 1 {
			p = (1 - confidence) / float64(len(choices)-1)
		}
		if i == winner {
			p = confidence
			if len(choices) == 1 {
				p = 1
			}
		}
		scores[i] = ScoredChoice{c.ID, p, reason}
	}
	return Normalize(scores, choices)
}
