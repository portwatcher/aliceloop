package loop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"os"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type Event struct {
	Time    time.Time              `json:"time"`
	Kind    string                 `json:"kind"`
	Message string                 `json:"message,omitempty"`
	State   *blackboard.WorldState `json:"state,omitempty"`
	Scores  []decider.ScoredChoice `json:"scores,omitempty"`
	// Plan carries the macro task tracker on "plan" events; Clarify carries a
	// planner question round published by the console's compile job.
	Plan    []recipe.PlanStatus `json:"plan,omitempty"`
	Clarify *clarify.Request    `json:"clarify,omitempty"`
	Frame   []byte              `json:"-"`
}
type Result struct {
	Ticks           int                 `json:"ticks"`
	Visited         []string            `json:"visited"`
	TasksCompleted  int                 `json:"tasks_completed"`
	StagesCompleted int                 `json:"stages_completed,omitempty"`
	Completed       bool                `json:"completed"`
	Recoveries      int                 `json:"recoveries"`
	Reflexes        int                 `json:"reflexes,omitempty"`
	Plan            []recipe.PlanStatus `json:"plan,omitempty"`
}
type Engine struct {
	Recipe  *recipe.Recipe
	Driver  bridge.TargetDriver
	Decider decider.Decider
	Planner *planner.Planner
	// NoRecovery stops on every escalation trigger instead of asking the
	// planner, whatever the recipe's escalation block says.
	NoRecovery bool
	Bus        *actor.Bus[Event]
	Blackboard *blackboard.Blackboard
	Runner     *actuator.Runner
	MaxTicks   int
	Realtime   bool
	StatePath  string
	Resume     bool
	// Templates supplies template images by ROI name instead of reading the
	// recipe's files, as the simulator's scenarios do.
	Templates        map[string]image.Image
	taskIndex        int
	stageIndex       int
	repeatIterations map[string]int
	groupEntries     map[string]recipe.GroupEntry
	numbers          numericHistory
	hash             string
	recoveries       int
	reflexes         int
	inInterrupt      bool
	pendingReflex    *recipe.Choice
	conditionWait    conditionWaitObserver
	completedChoice  bool
	colorScores      map[string]float64
	lastFired        map[string]time.Time
	tickTime         time.Time
	worldObservedAt  time.Time
	names            []string
	templates        map[string]image.Image
	mapOnly          map[string]bool
	motionFrames     map[string]image.Image
	templateCache    map[string]image.Image
	lastMoves        bool
	lastMotionCheck  time.Time
	recent           []string
	esc              escalationState
	nav              *navLoop
	ui               uiProgress
}

func (e *Engine) emit(kind, message string, s *blackboard.WorldState, scores []decider.ScoredChoice, frame []byte) {
	if e.Bus != nil {
		e.Bus.Publish(Event{Time: time.Now(), Kind: kind, Message: message, State: s, Scores: scores, Frame: frame})
	}
}

// emitPlan publishes the macro task tracker whenever progress moves, so the
// CLI log and the console show which macro task is current.
func (e *Engine) emitPlan(completed bool, s *blackboard.WorldState) []recipe.PlanStatus {
	plan := e.Recipe.TrackPlan(e.stageIndex, e.taskIndex, completed)
	if e.Bus != nil {
		e.Bus.Publish(Event{Time: time.Now(), Kind: "plan", Message: planMessage(plan), State: s, Plan: plan})
	}
	return plan
}
func planMessage(plan []recipe.PlanStatus) string {
	done, current := 0, ""
	for _, row := range plan {
		if row.Status == "completed" {
			done++
		} else if row.Status == "in_progress" && current == "" {
			current = row.Title
		}
	}
	if current == "" {
		return fmt.Sprintf("plan %d/%d complete", done, len(plan))
	}
	return fmt.Sprintf("plan %d/%d complete; now: %s", done, len(plan), current)
}
func (e *Engine) checkpoint() error {
	if e.StatePath == "" {
		return nil
	}
	return recipe.SaveProgress(e.StatePath, recipe.Progress{RecipeHash: e.hash, Visited: e.nav.waypoints.Visited(), TaskIndex: e.taskIndex, StageIndex: e.stageIndex, RepeatIterations: e.repeatIterations, NumericSnapshots: e.numbers.snapshots, GroupEntries: e.groupEntries})
}

var (
	errMacroInterrupted = errors.New("macro interrupted by exception")
	errReflexTriggered  = errors.New("macro interrupted by reflex")
	errStageSatisfied   = errors.New("macro interrupted by observed stage completion")
)

func (e *Engine) Run(ctx context.Context) (result Result, err error) {
	runCtx := ctx
	cancelStage := func() {}
	defer func() { cancelStage() }()
	if e.Recipe == nil || e.Driver == nil || e.Decider == nil {
		return result, fmt.Errorf("recipe, driver, and decider are required")
	}
	if err = e.Recipe.Validate(); err != nil {
		return result, err
	}
	r := e.Recipe
	e.colorScores = map[string]float64{}
	e.worldObservedAt = time.Time{}
	e.lastFired = map[string]time.Time{}
	e.Blackboard = blackboard.New(r.Navigation)
	if e.nav, err = newNavLoop(r); err != nil {
		return result, err
	}
	data, _ := json.Marshal(r)
	digest := sha256.Sum256(data)
	e.hash = hex.EncodeToString(digest[:])
	if err = e.restoreRepeatProgress(nil); err != nil {
		return result, err
	}
	e.numbers = numericHistory{}
	e.groupEntries = map[string]recipe.GroupEntry{}
	if e.Resume && e.StatePath != "" {
		p, x := recipe.LoadProgress(e.StatePath)
		if x != nil && !os.IsNotExist(x) {
			return result, x
		}
		if x == nil {
			if p.RecipeHash != e.hash {
				return result, fmt.Errorf("checkpoint belongs to a different recipe")
			}
			if p.TaskIndex < 0 || p.TaskIndex > len(r.Tasks) {
				return result, fmt.Errorf("invalid checkpoint task index")
			}
			if p.StageIndex < 0 || p.StageIndex > len(r.Stages) {
				return result, fmt.Errorf("invalid checkpoint stage index")
			}
			e.stageIndex = p.StageIndex
			if err = e.restoreRepeatProgress(&p); err != nil {
				return result, err
			}
			if err = e.restoreGroupEntries(p); err != nil {
				return result, err
			}
			if err = e.restoreNumericProgress(p); err != nil {
				return result, err
			}
			for _, id := range p.Visited {
				e.nav.waypoints.MarkVisited(id)
			}
			e.taskIndex = p.TaskIndex
		}
	}
	e.names = sortedROINames(r)
	e.mapOnly = r.MapOnlyROIs()
	if e.templates, err = e.loadTemplates(); err != nil {
		return result, err
	}
	if err = e.Driver.Connect(ctx); err != nil {
		return result, err
	}
	defer func() {
		err = stageContextResult(ctx, err)
		finalState := e.Blackboard.Snapshot()
		var finalFrame []byte
		captureParent := ctx
		if errors.Is(err, ErrReflexStopped) {
			captureParent = runCtx
		}
		if (result.Completed || errors.Is(err, ErrReflexStopped)) && captureParent.Err() == nil {
			captureCtx, cancel := context.WithTimeout(captureParent, 2*time.Second)
			var captureErr error
			_, finalFrame, captureErr = e.Driver.Screencap(captureCtx)
			cancel()
			if captureErr != nil {
				finalFrame = nil
				e.emit("log", "final frame unavailable: "+captureErr.Error(), &finalState, nil, nil)
			}
		}
		closeErr := e.Driver.Close()
		if closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		result.Visited = e.nav.waypoints.Visited()
		result.TasksCompleted = e.taskIndex
		result.StagesCompleted = e.stageIndex
		result.Recoveries = e.recoveries
		result.Reflexes = e.reflexes
		result.Plan = e.emitPlan(result.Completed, &finalState)
		e.emit("finished", fmt.Sprintf("completed=%t ticks=%d", result.Completed, result.Ticks), &finalState, nil, finalFrame)
	}()
	if e.Runner == nil {
		e.Runner = &actuator.Runner{Driver: e.Driver, Humanizer: actuator.NewHumanizer(time.Now().UnixNano()), Realtime: e.Realtime}
	}
	e.Runner.ReferenceSize = image.Pt(r.Target.ScreenWidth, r.Target.ScreenHeight)
	if e.Runner.LocateText == nil {
		e.Runner.LocateText = e.locateFreshText
	}
	if e.Runner.LocateGuardedText == nil {
		e.Runner.LocateGuardedText = func(ctx context.Context, s recipe.Step) (bridge.TextBlock, error) {
			return e.locateStepText(ctx, s)
		}
	}
	if e.Runner.ChooseCase == nil {
		e.Runner.ChooseCase = e.chooseCase
	}
	e.configureMatchLocator()
	e.motionFrames = map[string]image.Image{}
	e.resetEscalation()
	e.configureInterrupts(e.templates)
	e.emit("log", "connected to "+e.Driver.Name()+"; decider="+e.Decider.Name(), nil, nil, nil)
	e.emitPlan(false, nil)
	consecutiveUnstuck := 0
	hasFixedRoute := len(r.Navigation.Waypoints) > 0 || len(r.Tasks) > 0
	routesDone := func() bool {
		return len(e.nav.waypoints.Visited()) == len(r.Navigation.Waypoints) && e.taskIndex == len(r.Tasks)
	}
	for tick := 0; e.MaxTicks == 0 || tick < e.MaxTicks; tick++ {
		cancelStage()
		ctx, cancelStage = e.stageContext(runCtx)
		if err = e.stageContextError(ctx); err != nil {
			return result, err
		}
		if e.completedChoice || e.finishedStages() || (hasFixedRoute && routesDone() && r.Goal == nil) {
			result.Completed = true
			return result, e.checkpoint()
		}
		start := time.Now()
		obs, x := e.perceiveTick(ctx)
		if x != nil {
			return result, x
		}
		png, readings := obs.png, obs.readings
		// Simulation actions use virtual time; the same speed filter still validates their observations.
		now := time.Now()
		if !e.Realtime {
			now = time.Unix(0, 0).Add(time.Duration(tick+1) * time.Second)
		}
		state := e.Blackboard.Observe(readings, now)
		state = e.observeMotion(state, readings)
		e.tickTime = now
		e.worldObservedAt = now
		if e.Realtime && !obs.capturedAt.IsZero() {
			e.worldObservedAt = obs.capturedAt
		}
		result.Ticks = tick + 1
		// Explicit screen hazards precede stage success, goal success, noisy
		// coordinate rejection, navigation map input and tactical decisions.
		if problem, needsUser := e.screenProblem(readings, state.LastAction); problem != "" {
			e.beginEscalationStage(now)
			if needsUser || e.esc.cfg.StopOnly {
				return result, e.observedScreenError(problem, needsUser, readings, png, state)
			}
			_, x := e.escalate(ctx, problem, needsUser, blackboard.BuildTacticalStateJSON(state), png, state, tick)
			if x != nil {
				return result, x
			}
			continue
		}
		if x = e.stageContextError(ctx); x != nil {
			return result, x
		}
		if changed, x := e.observeGroupEntry(state, readings, png); x != nil || changed {
			if x != nil || e.finishedStages() {
				result.Completed = x == nil
				return result, x
			}
			continue
		}
		if changed, x := e.verifyStage(state, readings, png, false); x != nil || changed {
			if x != nil || e.finishedStages() {
				result.Completed = x == nil
				return result, x
			}
			continue
		}
		if r.Goal != nil && routesDone() && r.Goal.Match(state.ROIReadings, state.LastAction) {
			e.emit("log", "goal condition satisfied", &state, nil, png)
			result.Completed = true
			return result, e.checkpoint()
		}
		if obs.navigationErr != nil {
			e.emit("log", "navigation observation failed: "+obs.navigationErr.Error(), &state, nil, png)
			return result, obs.navigationErr
		}
		if e.taskIndex < len(r.Tasks) {
			e.Blackboard.SetNextTask(r.Tasks[e.taskIndex])
		}
		state, navProblem, x := e.observeNavigation(ctx, obs, now)
		if x != nil {
			return result, x
		}
		if x = e.stageContextError(ctx); x != nil {
			return result, x
		}
		progressNow := now
		if e.Realtime {
			progressNow = time.Now()
		}
		oldDeadline, oldCause := e.nextStageDeadline()
		if renewed, progressErr := e.observeGoalProgress(ctx, progressNow); progressErr != nil {
			return result, progressErr
		} else if renewed && e.Realtime {
			// Observation finished before the old bound. Replace only this
			// tick's child context; the absolute stage and parent bounds remain.
			next, cancelNext, renewErr := e.renewedProgressContext(runCtx, ctx, oldDeadline, oldCause)
			if renewErr != nil {
				return result, renewErr
			}
			cancelStage()
			ctx, cancelStage = next, cancelNext
			if x = e.stageContextError(ctx); x != nil {
				return result, x
			}
		}
		// A navigation leg without until completes on observed arrival.
		if navProblem == "" && e.nav.arrived() {
			if changed, x := e.verifyStage(state, readings, png, true); x != nil || changed {
				if x != nil || e.finishedStages() {
					result.Completed = x == nil
					return result, x
				}
				continue
			}
		}
		if state.Noisy {
			e.emit("log", "rejected implausible coordinate reading", &state, nil, png)
			if e.Realtime {
				if err = bridge.Wait(ctx, time.Duration(r.Perception.TickIntervalMS)*time.Millisecond); err != nil {
					return result, err
				}
			}
			continue
		}
		tactical := blackboard.BuildTacticalStateJSON(state)
		choices := r.Choices
		if len(r.Stages) > 0 {
			choices = choicesForStage(choices, r.Stages[e.stageIndex].ID)
		}
		problemNow := now
		if e.Realtime {
			problemNow = time.Now()
		}
		problem, needsUser := e.detectProblemAfterNavigation(state, readings, problemNow, consecutiveUnstuck, choices, navProblem)
		var act *action
		if problem == "" {
			act, problem, x = e.decide(ctx, state, choices, png)
			if errors.Is(x, errStaleDecision) {
				continue
			}
			if x != nil {
				e.emit("log", "decision stopped: "+x.Error(), &state, nil, png)
				return result, x
			}
		}
		if problem != "" {
			handled, x := e.escalate(ctx, problem, needsUser, tactical, png, state, tick)
			if x != nil {
				return result, x
			}
			if handled {
				consecutiveUnstuck = 0
			}
			continue
		}
		chosen := act.choice
		if chosen.StopAfter {
			return result, e.runStopReflex(runCtx, chosen)
		}
		if x = e.stageContextError(ctx); x != nil {
			return result, x
		}
		e.emit("tick", chosen.ID, &state, act.scores, png)
		e.markFired(chosen)
		e.inInterrupt = chosen.Reflex
		e.lastMoves = chosen.Moves || blackboard.MovementAction(chosen.ID)
		x = e.perform(ctx, act)
		e.inInterrupt = false
		if stop := e.stageContextError(ctx); stop != nil {
			x = errors.Join(x, stop)
		}
		if x != nil {
			e.nav.executed(chosen, nil)
			if errors.Is(x, errReflexTriggered) && !errors.Is(x, actuator.ErrInputRelease) && e.pendingReflex != nil && e.pendingReflex.StopAfter {
				rc := *e.pendingReflex
				e.pendingReflex = nil
				return result, errors.Join(x, e.runStopReflex(runCtx, rc))
			}
			if errors.Is(x, context.DeadlineExceeded) || errors.Is(x, context.Canceled) || errors.Is(x, actuator.ErrInputRelease) {
				return result, x
			}
			if errors.Is(x, actuator.ErrConditionTimeout) {
				e.emit("log", "observation timeout; skipped remaining steps: "+chosen.ID, &state, nil, png)
				continue
			}
			if errors.Is(x, errStageSatisfied) {
				continue
			}
			if errors.Is(x, errReflexTriggered) && e.pendingReflex != nil {
				done, x := e.runPendingReflex(ctx, state, png)
				if x != nil {
					return result, x
				}
				if done {
					result.Completed = true
					return result, e.checkpoint()
				}
				continue
			}
			if errors.Is(x, errMacroInterrupted) {
				e.emit("log", x.Error(), &state, nil, png)
				continue
			}
			return result, x
		}
		// A guarded UI action may be relocated from a newer authorized frame.
		chosen = act.choice
		e.Blackboard.SetLastAction(chosen.ID)
		e.noteExecuted(chosen, true)
		e.nav.executed(chosen, act.command)
		if chosen.Reflex {
			e.reflexes++
			e.emit("log", "reflex input attempted: "+chosen.ID, &state, nil, png)
		}
		if strings.HasPrefix(chosen.ID, "unstuck_") {
			consecutiveUnstuck++
		} else if blackboard.MovementAction(chosen.ID) && !state.IsStuck {
			consecutiveUnstuck = 0
		}
		if chosen.MarkWaypointVisited && state.ActiveWaypoint != nil {
			if state.DistanceToWaypoint <= r.Navigation.ArrivalRadius {
				e.Blackboard.SetNavigation(e.nav.markVisited(state.ActiveWaypoint.ID))
				e.emit("log", "visited "+state.ActiveWaypoint.ID, nil, nil, nil)
			} else {
				e.emit("log", "interaction executed outside arrival radius; waypoint remains pending", nil, nil, nil)
			}
		}
		if state.NextTask != "" {
			e.taskIndex++
			e.Blackboard.SetNextTask("")
			e.emitPlan(false, &state)
		}
		if chosen.Complete {
			e.stageIndex = len(r.Stages)
			e.completedChoice = true
			result.Completed = true
			e.emit("log", "completed via "+chosen.ID, &state, nil, png)
			return result, e.checkpoint()
		}
		if x = e.checkpoint(); x != nil {
			return result, x
		}
		if e.Realtime {
			if x = bridge.Wait(ctx, time.Duration(r.Perception.TickIntervalMS)*time.Millisecond-time.Since(start)); x != nil {
				return result, x
			}
		}
	}
	result.Completed = e.completedChoice || (hasFixedRoute && routesDone() && r.Goal == nil)
	if !result.Completed {
		return result, ErrTickLimit
	}
	return result, nil
}

var ErrTickLimit = errors.New("maximum ticks reached before task completion")
