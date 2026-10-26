package loop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// escalationState tracks the deterministic triggers that stop a stage. The
// planner never decides whether the run is stuck; these counters do, and the
// planner only answers a bounded number of times.
type escalationState struct {
	cfg                                   recipe.Escalation
	stageKey                              string
	stageStart                            time.Time
	lastKnown                             time.Time
	progress                              goalProgressClock
	currentHash                           string
	lastExecChoice                        string
	lastExecHash                          string
	noChange                              int
	currentScreen, lastExecScreen         uiScreen
	currentOtherHash, lastExecOtherHash   string
	usesScreen, lastUsedScreen            bool
	currentNavigation, lastExecNavigation navigationProgress
	perStage                              map[string]int
	lastRecovery                          int
}

func (e *Engine) resetEscalation() {
	start := time.Now()
	if !e.Realtime {
		start = time.Unix(0, 0)
	}
	cfg := e.Recipe.Escalation.Effective()
	if e.NoRecovery {
		cfg.StopOnly = true
	}
	e.esc = escalationState{cfg: cfg, stageStart: start, lastKnown: start, perStage: map[string]int{}, lastRecovery: -20}
	e.recent = nil
}

// currentStageKey names the unit a timeout and the per-stage cap apply to.
func (e *Engine) currentStageKey() string {
	r := e.Recipe
	switch {
	case len(r.Stages) > 0:
		if e.stageIndex < len(r.Stages) {
			return r.Stages[e.stageIndex].ID
		}
		return "final"
	case len(r.Tasks) > 0:
		return fmt.Sprintf("task:%d", e.taskIndex)
	}
	return "run"
}

// observationHash fingerprints a tick's readings. Motion scores and the stuck
// flag fluctuate without meaning progress and are excluded.
func (e *Engine) observationHash(readings map[string]string) string {
	names := make([]string, 0, len(readings))
	for name := range readings {
		if name == recipe.StuckReading || e.Recipe.Perception.ROIs[name].Type == "motion" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(strings.TrimSpace(readings[name])))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func anyGuardMatches(choices []recipe.Choice, state blackboard.WorldState) bool {
	for _, c := range choices {
		if c.When != nil && c.When.Match(state.ROIReadings, state.LastAction) {
			return true
		}
	}
	return false
}

// detectProblem evaluates anomalies, the legacy exception/captcha cues, and
// the configured progress triggers against the current observation. It
// returns the problem text and whether the run must stop for the user.
func (e *Engine) detectProblem(state blackboard.WorldState, readings map[string]string, now time.Time, consecutiveUnstuck int, choices []recipe.Choice) (string, bool) {
	return e.detectProblemAfterNavigation(state, readings, now, consecutiveUnstuck, choices, "")
}

func (e *Engine) beginEscalationStage(now time.Time) {
	s := &e.esc
	if key := e.currentStageKey(); key != s.stageKey {
		s.stageKey = key
		s.stageStart = now
		if !e.worldObservedAt.IsZero() && !e.worldObservedAt.After(now) {
			s.stageStart = e.worldObservedAt
		}
		s.lastKnown = s.stageStart
		s.progress = goalProgressClock{at: s.stageStart}
		s.noChange = 0
		s.lastExecChoice = ""
		s.lastExecScreen = nil
		s.lastUsedScreen = false
		s.lastExecNavigation = navigationProgress{}
	}
}

func (e *Engine) detectProblemAfterNavigation(state blackboard.WorldState, readings map[string]string, now time.Time, consecutiveUnstuck int, choices []recipe.Choice, navigationProblem string) (string, bool) {
	e.beginEscalationStage(now)
	s := &e.esc
	cfg := s.cfg
	if problem, needsUser := e.screenProblem(readings, state.LastAction); problem != "" {
		return problem, needsUser
	}
	if consecutiveUnstuck >= 3 {
		return "repeated obstacle recovery without progress", false
	}
	markKnown := func(captured time.Time) {
		if captured.IsZero() {
			captured = now
		}
		// Expensive recognition cannot make an old frame fresh again. Ignore
		// stale/future timestamps; cached fixes never call this branch.
		if !captured.After(now) && captured.After(s.lastKnown) {
			s.lastKnown = captured
		}
	}
	if anyGuardMatches(choices, state) {
		markKnown(e.worldObservedAt)
	}
	if _, _, focus := e.focusStage(); focus && readings[recipe.UIFocusReading] != "" {
		// This reserved reading is produced only by same-frame key OCR plus
		// unique row association, never by the retained progress signature.
		markKnown(e.worldObservedAt)
	}
	if e.nav != nil && e.nav.observed && !e.nav.view.Noisy {
		markKnown(e.nav.observedAt)
	}
	s.currentHash = e.observationHash(readings)
	s.currentScreen, s.currentOtherHash, s.usesScreen = e.menuProgressObservation(readings)
	s.currentNavigation = e.navigationProgress()
	unchanged := s.currentHash == s.lastExecHash
	if s.usesScreen && s.lastUsedScreen {
		unchanged = s.currentOtherHash == s.lastExecOtherHash && sameUIScreen(s.lastExecScreen, s.currentScreen)
	}
	if s.currentNavigation.active {
		unchanged = !navigationChanged(s.lastExecNavigation, s.currentNavigation)
	}
	if s.lastExecChoice != "" && unchanged {
		s.noChange++
	} else {
		s.noChange = 0
	}
	if cfg.NoChangeRepeats > 0 && s.noChange >= cfg.NoChangeRepeats {
		return fmt.Sprintf("no observable change after %d executions of %s", s.noChange, s.lastExecChoice), false
	}
	if cfg.StageTimeoutMS > 0 && now.Sub(s.stageStart) > time.Duration(cfg.StageTimeoutMS)*time.Millisecond {
		return fmt.Sprintf("stage %s exceeded %dms without completing", s.stageKey, cfg.StageTimeoutMS), false
	}
	if err := e.progressDeadlineError(now); err != nil {
		return err.Error(), false
	}
	// A concrete localization failure explains this stop more precisely than
	// the generic absence timer. Safety and hard progress bounds still win.
	if navigationProblem != "" {
		return navigationProblem, false
	}
	if cfg.UnknownScreenMS > 0 && now.Sub(s.lastKnown) > time.Duration(cfg.UnknownScreenMS)*time.Millisecond {
		return fmt.Sprintf("no known screen feature for %dms in stage %s", cfg.UnknownScreenMS, s.stageKey), false
	}
	return "", false
}

// noteExecuted records an executed choice for the no-change trigger, motion
// stuck detection, and the recent-action context given to the planner.
func (e *Engine) noteExecuted(c recipe.Choice, succeeded bool) {
	s := &e.esc
	if c.ID != s.lastExecChoice && !s.usesScreen && !s.currentNavigation.active {
		s.noChange = 0
	}
	s.lastExecChoice = c.ID
	s.lastExecHash = s.currentHash
	if s.noChange == 0 || len(s.lastExecScreen) == 0 {
		s.lastExecScreen = s.currentScreen
	}
	s.lastExecOtherHash, s.lastUsedScreen = s.currentOtherHash, s.usesScreen
	s.rememberNavigationProgress()
	e.lastMoves = c.Moves || blackboard.MovementAction(c.ID)
	if c.When != nil {
		for _, name := range c.When.ROIs() {
			if name == recipe.StuckReading {
				e.Blackboard.ClearStuck()
				e.nav.clearStuck()
			}
		}
	}
	id := c.ID
	if !succeeded {
		id += " (failed)"
	}
	e.recent = append(e.recent, id)
	if len(e.recent) > 5 {
		e.recent = e.recent[len(e.recent)-5:]
	}
}

// escalate stops for the user, or asks the planner once within the per-stage
// and per-run caps. The only accepted answers are a bounded macro or
// needs_user; "keep trying" is not among them.
func (e *Engine) escalate(ctx context.Context, problem string, needsUser bool, tactical string, png []byte, state blackboard.WorldState, tick int) (bool, error) {
	if err := e.stageContextError(ctx); err != nil {
		return false, err
	}
	if !e.Realtime {
		if err := e.progressDeadlineError(e.tickTime); err != nil {
			return false, err
		}
	}
	s := &e.esc
	if needsUser {
		e.emit("log", "stopped for user: "+problem, &state, nil, png)
		return false, fmt.Errorf("user action required: %s", problem)
	}
	if s.cfg.StopOnly {
		e.emit("log", "stopped without recovery: "+problem, &state, nil, png)
		return false, fmt.Errorf("stopped without recovery (stop_only): %s", problem)
	}
	if tick-s.lastRecovery < 10 {
		return false, nil
	}
	if e.Planner == nil {
		return false, fmt.Errorf("recovery needs a configured planner: %s", problem)
	}
	if e.recoveries >= s.cfg.MaxTotal {
		return false, fmt.Errorf("recovery limit reached (%d per run): %s", s.cfg.MaxTotal, problem)
	}
	if s.perStage[s.stageKey] >= s.cfg.MaxPerStage {
		return false, fmt.Errorf("escalation limit reached for stage %s (%d): %s", s.stageKey, s.cfg.MaxPerStage, problem)
	}
	detail := fmt.Sprintf("%s | stage: %s | recent actions: %s", problem, s.stageKey, strings.Join(e.recent, ", "))
	e.emit("log", "escalation: "+detail, &state, nil, png)
	recovery, err := e.Planner.Recover(ctx, tactical, png, detail)
	if err != nil {
		return false, err
	}
	if recovery.NeedsUser {
		return false, fmt.Errorf("user action required: %s", recovery.Reason)
	}
	e.inInterrupt = true
	err = e.Runner.Execute(ctx, recipe.Choice{ID: "recovery", Steps: recovery.Steps})
	e.inInterrupt = false
	if err != nil {
		return false, err
	}
	e.recoveries++
	s.perStage[s.stageKey]++
	s.lastRecovery = tick
	s.stageStart = e.tickTime
	s.lastKnown = e.tickTime
	s.noChange = 0
	s.lastExecChoice = ""
	e.Blackboard.SetLastAction("recovery")
	e.emit("log", "recovery: "+recovery.Reason, &state, nil, png)
	return true, nil
}
