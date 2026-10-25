package loop

import (
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) choiceTime() time.Time {
	if e.Realtime {
		return time.Now()
	}
	return e.tickTime
}
func (e *Engine) choiceReady(c recipe.Choice) bool {
	last, ok := e.lastFired[c.ID]
	return c.CooldownMS == 0 || !ok || e.choiceTime().Sub(last) >= time.Duration(c.CooldownMS)*time.Millisecond
}
func (e *Engine) readyChoices(choices []recipe.Choice) []recipe.Choice {
	var out []recipe.Choice
	for _, c := range choices {
		if e.choiceReady(c) {
			out = append(out, c)
		}
	}
	return out
}
func (e *Engine) markFired(c recipe.Choice) {
	if c.CooldownMS == 0 {
		return
	}
	if e.lastFired == nil {
		e.lastFired = map[string]time.Time{}
	}
	e.lastFired[c.ID] = e.choiceTime()
}
