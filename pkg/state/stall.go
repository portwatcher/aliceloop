package state

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// StallSpec is when the task counts as stalled (docs/state-design.md §8):
// a state that declares progress is stalled after AfterMS (default
// DefaultStallMS) without any, and the engine's stall candidate then takes
// the run into the recovery ladder. Unless names the frames on which no
// progress is expected, a death screen: the stall clock does not run while
// it holds.
//
//	"stall": {"after_ms": 180000, "unless": {"field": "ui.screen", "eq": "dead"}}
type StallSpec struct {
	AfterMS int   `json:"after_ms,omitempty"`
	Unless  *Cond `json:"unless,omitempty"`
}

// DefaultStallMS is the stall deadline of a state that declares progress
// and no stall block: long enough for a fight, a walk across a map or a
// cut-in, short enough that an auto-move against a wall does not wait for
// its node's hit limit (an hour and more).
const DefaultStallMS = 180000

// StallAfter is how long the task may go without progress before it is
// stalled; 0 when the state declares no progress, so it never stalls.
func (s Spec) StallAfter() time.Duration {
	if len(s.Progress) == 0 {
		return 0
	}
	ms := DefaultStallMS
	if s.Stall != nil && s.Stall.AfterMS > 0 {
		ms = s.Stall.AfterMS
	}
	return time.Duration(ms) * time.Millisecond
}

func (s Spec) validateStall(fields map[string]FieldSpec) error {
	if s.Stall == nil {
		return nil
	}
	if len(s.Progress) == 0 {
		return fmt.Errorf("state stall: declare the progress it waits for")
	}
	if ms := s.Stall.AfterMS; ms != 0 && (ms < 10000 || ms > 3600000) {
		return fmt.Errorf("state stall: after_ms must be 10000–3600000")
	}
	if u := s.Stall.Unless; u != nil {
		if err := u.validate(withBuiltins(fields), nil, true); err != nil {
			return fmt.Errorf("state stall unless: %w", err)
		}
		for _, name := range u.Fields() {
			if name == AgentStalled || name == AgentStallLevel {
				return fmt.Errorf("state stall unless: %s is what it excuses", name)
			}
		}
	}
	return nil
}

// stallClock is when the stall time starts: the last progress, the last
// excused frame or the last rung of the ladder, whichever is latest.
func (a *agentState) stallClock() time.Time {
	return maxTime(maxTime(a.progress, a.excused), a.rung)
}

// stalled says whether the task is stalled at now.
func (s *Store) stalled(now time.Time) bool {
	after := s.spec.StallAfter()
	start := s.agent.stallClock()
	return after > 0 && !start.IsZero() && now.Sub(start) >= after
}

// excuse holds the stall clock on a frame the stall block excuses.
func (s *Store) excuse(now time.Time) {
	if s.spec.Stall == nil || s.spec.Stall.Unless == nil {
		return
	}
	if s.spec.Stall.Unless.eval(frameView{s: s, at: now}) == True {
		s.agent.excused = now
	}
}

// StallRung notes that a rung of the recovery ladder ran on a stall: by
// names the resolver that cleared it. The level rises and the stall clock
// starts again, so the normal flow gets a new period to show progress;
// progress puts the level back to 0 and forgets the rungs. It returns the
// new level.
func (s *Store) StallRung(now time.Time, by string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &s.agent
	a.level++
	a.rung = now
	if by != "" {
		a.rungs = append(a.rungs, by)
	}
	return a.level
}

// StallLevel is how many rungs of the ladder ran since the task last
// progressed (agent.stall_level).
func (s *Store) StallLevel() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agent.level
}

// StallRungs are the resolvers that cleared a stall since the task last
// progressed, the rungs the next stall climbs past.
func (s *Store) StallRungs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.agent.rungs)
}

// textMoved says whether a text progress field's value is another text
// than anchor, the one it had at its last progress. OCR varies a few
// letters of the same line from frame to frame ("Dive and move deepe:nto
// the Cave"), so the texts are compared on their letters and digits, and
// differ when more than 40% of them (at least 3) changed.
func textMoved(anchor, text string) bool {
	a, b := []rune(ocrLetters(anchor)), []rune(ocrLetters(text))
	n := max(len(a), len(b))
	return levenshtein(a, b) > max(2, n*2/5)
}

// ocrLetters is a text's letters and digits, lower case.
func ocrLetters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
