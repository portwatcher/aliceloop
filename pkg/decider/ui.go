package decider

import (
	"strings"
	"unicode"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// rankUI scores screen text candidates offline: a label of the goal's menu
// path wins, the furthest one first; otherwise the candidate whose words
// (or CJK characters) best overlap the goal and the plan item, preferring
// labels that match more of the goal and that were not tapped before in
// this stage (a page header often repeats the button that opened it). It
// reports false when no candidate relates to the goal at all.
func rankUI(u blackboard.UIState, choices []recipe.Choice) ([]ScoredChoice, bool) {
	text := map[string]string{}
	for _, c := range u.Candidates {
		text[c.ID] = c.Text
	}
	tapped := map[string]bool{}
	for _, label := range u.Tapped {
		tapped[normalize(label)] = true
	}
	goal := tokens(u.Goal + " " + u.PlanItem)
	best, bestScore := -1, 0.0
	for i, c := range choices {
		label, ok := text[c.ID]
		if !ok {
			continue
		}
		words := tokens(label)
		score := overlap(words, goal) * (1 + .1*float64(len(words)))
		norm := normalize(label)
		if tapped[norm] {
			score /= 4
		}
		for k, step := range u.Path {
			if p := normalize(step); p != "" && strings.Contains(norm, p) {
				score = 2 + float64(k)
			}
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, false
	}
	scores := make([]ScoredChoice, len(choices))
	for i, c := range choices {
		p := .1 / float64(len(choices))
		if i == best {
			p = .9
		}
		scores[i] = ScoredChoice{ChoiceID: c.ID, Probability: p, Reason: "screen text matches the UI goal"}
	}
	return scores, true
}

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

// tokens splits text into lower-case words, with each CJK character as its
// own token, since Chinese and Japanese labels carry no spaces.
func tokens(s string) map[string]bool {
	out := map[string]bool{}
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out[string(word)] = true
			word = word[:0]
		}
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			flush()
			out[string(r)] = true
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

// overlap is the fraction of a label's tokens that appear in the goal.
func overlap(label, goal map[string]bool) float64 {
	if len(label) == 0 {
		return 0
	}
	n := 0
	for t := range label {
		if goal[t] {
			n++
		}
	}
	return float64(n) / float64(len(label))
}
