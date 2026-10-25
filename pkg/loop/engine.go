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
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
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
	Recipe          *recipe.Recipe
	Driver          bridge.TargetDriver
	Decider         decider.Decider
	Planner         *planner.Planner
	Bus             *actor.Bus[Event]
	Blackboard      *blackboard.Blackboard
	Runner          *actuator.Runner
	MaxTicks        int
	Realtime        bool
	StatePath       string
	Resume          bool
	taskIndex       int
	stageIndex      int
	hash            string
	recoveries      int
	reflexes        int
	inInterrupt     bool
	pendingReflex   *recipe.Choice
	completedChoice bool
	colorScores     map[string]float64
	lastFired       map[string]time.Time
	tickTime        time.Time
	// RouteDir resolves relative route files; Trace receives executed inputs.
	RouteDir      string
	Trace         func(recipe.Step)
	motionFrames  map[string]image.Image
	lastMoves     bool
	routeFailures int
	recent        []string
	esc           escalationState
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
	return recipe.SaveProgress(e.StatePath, recipe.Progress{RecipeHash: e.hash, Visited: e.Blackboard.Visited(), TaskIndex: e.taskIndex, StageIndex: e.stageIndex})
}

var (
	errMacroInterrupted = errors.New("macro interrupted by exception")
	errReflexTriggered  = errors.New("macro interrupted by reflex")
	errStageSatisfied   = errors.New("macro interrupted by observed stage completion")
)

func (e *Engine) recognizeROI(ctx context.Context, img image.Image, name string, roi recipe.ROI, templates map[string]image.Image) (string, []bridge.TextBlock, error) {
	switch roi.Type {
	case "template":
		rect, err := bridge.PixelRect(img, roi.Rect)
		if err != nil {
			return "", nil, err
		}
		score, box, err := ocr.MatchTemplate(img, templates[name], rect)
		if err != nil {
			return "", nil, err
		}
		threshold := roi.Threshold
		if threshold == 0 {
			threshold = .9
		}
		if score >= threshold {
			text := fmt.Sprintf("match %.3f at %d,%d", score, box.Min.X, box.Min.Y)
			return text, []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
		}
		return "", nil, nil
	case "color":
		rect, err := bridge.PixelRect(img, roi.Rect)
		if err != nil {
			return "", nil, err
		}
		score, box, err := ocr.MatchColor(img, rect, roi.Color, roi.Tolerance)
		if err != nil {
			return "", nil, err
		}
		if roi.MinIncrease > 0 {
			if e.colorScores == nil {
				e.colorScores = map[string]float64{}
			}
			previous, seen := e.colorScores[name]
			e.colorScores[name] = score
			if !seen || score-previous < roi.MinIncrease {
				return "", nil, nil
			}
		}
		threshold := roi.Threshold
		if threshold == 0 {
			threshold = .02
		}
		if score >= threshold {
			text := fmt.Sprintf("color %.3f at %d,%d", score, box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2)
			return text, []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
		}
		return "", nil, nil
	case "motion":
		return e.motionReading(img, name, roi)
	default:
		text, blocks, err := e.Driver.RecognizeROI(ctx, img, roi.Rect, roi.Type)
		if err != nil {
			return "", nil, fmt.Errorf("ROI %s: %w", name, err)
		}
		if roi.AnchorText != "" {
			text, blocks = anchoredColumn(blocks, roi.AnchorText, roi.AnchorTolerance, img.Bounds().Dx())
		}
		if roi.TextPattern != "" {
			text, err = extractOCRText(text, roi.TextPattern)
			if err != nil {
				return "", nil, err
			}
			if text == "" {
				blocks = nil
			}
		}
		return text, blocks, nil
	}
}

func (e *Engine) perceive(ctx context.Context, names []string, templates map[string]image.Image) ([]byte, map[string]string, *recipe.Point, error) {
	img, png, err := e.Driver.Screencap(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	r := e.Recipe
	if e.Runner != nil {
		e.Runner.FrameSize = img.Bounds().Size()
	}
	readings := make(map[string]string, len(names))
	byROI := make(map[string][]bridge.TextBlock, len(names))
	var position *recipe.Point
	for _, name := range names {
		roi := r.Perception.ROIs[name]
		if !roiInStage(roi, r.Stages, e.stageIndex) {
			readings[name] = ""
			continue
		}
		text, blocks, err := e.recognizeROI(ctx, img, name, roi, templates)
		if err != nil {
			return nil, nil, nil, err
		}
		readings[name] = text
		byROI[name] = blocks
		if roi.Type == "ocr_coords" {
			p, err := blackboard.ParseCoordinates(text)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("ROI %s: %w", name, err)
			}
			position = &p
		}
	}
	e.Blackboard.SetBlocks(byROI)
	return png, readings, position, nil
}
func (e *Engine) Run(ctx context.Context) (result Result, err error) {
	if e.Recipe == nil || e.Driver == nil || e.Decider == nil {
		return result, fmt.Errorf("recipe, driver, and decider are required")
	}
	if err = e.Recipe.Validate(); err != nil {
		return result, err
	}
	r := e.Recipe
	e.colorScores = map[string]float64{}
	e.lastFired = map[string]time.Time{}
	e.Blackboard = blackboard.New(r.Navigation, r.Perception.MaxPlausibleSpeed)
	data, _ := json.Marshal(r)
	digest := sha256.Sum256(data)
	e.hash = hex.EncodeToString(digest[:])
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
			for _, id := range p.Visited {
				e.Blackboard.MarkVisited(id)
			}
			e.taskIndex = p.TaskIndex
		}
	}
	if err = e.Driver.Connect(ctx); err != nil {
		return result, err
	}
	defer func() {
		finalState := e.Blackboard.Snapshot()
		var finalFrame []byte
		if result.Completed && ctx.Err() == nil {
			captureCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, finalFrame, _ = e.Driver.Screencap(captureCtx)
			cancel()
		}
		closeErr := e.Driver.Close()
		if err == nil {
			err = closeErr
		}
		result.Visited = e.Blackboard.Visited()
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
	names := make([]string, 0, len(r.Perception.ROIs))
	for n := range r.Perception.ROIs {
		names = append(names, n)
	}
	sort.Strings(names)
	templates := map[string]image.Image{}
	for name, roi := range r.Perception.ROIs {
		if roi.Type == "template" {
			f, x := os.Open(roi.Template)
			if x != nil {
				return result, x
			}
			img, _, x := image.Decode(f)
			f.Close()
			if x != nil {
				return result, x
			}
			templates[name] = img
		}
	}
	if e.Runner.LocateText == nil {
		e.Runner.LocateText = func(ctx context.Context, text, roi string) (bridge.TextBlock, error) {
			if tb, ok := e.Blackboard.FindTextBlock(text, roi); ok {
				return tb, nil
			}
			if _, _, _, err := e.perceive(ctx, names, templates); err != nil {
				return bridge.TextBlock{}, err
			}
			if tb, ok := e.Blackboard.FindTextBlock(text, roi); ok {
				return tb, nil
			}
			return bridge.TextBlock{}, fmt.Errorf("UI text %q not found on screen", text)
		}
	}
	routes, routeErr := recipe.ResolveRoutes(r, e.RouteDir)
	if routeErr != nil {
		return result, routeErr
	}
	e.Runner.Routes = routes
	e.Runner.DefaultMotionROI = r.Navigation.MotionROI
	e.Runner.MotionThreshold = r.Navigation.MotionStuckThreshold
	if e.Runner.MotionProbe == nil {
		e.Runner.MotionProbe = e.motionProbe
	}
	if e.Runner.Trace == nil {
		e.Runner.Trace = e.Trace
	}
	e.motionFrames = map[string]image.Image{}
	e.resetEscalation()
	e.configureInterrupts(templates)
	e.emit("log", "connected to "+e.Driver.Name()+"; decider="+e.Decider.Name(), nil, nil, nil)
	e.emitPlan(false, nil)
	consecutiveUnstuck := 0
	hasFixedRoute := len(r.Navigation.Waypoints) > 0 || len(r.Tasks) > 0
	routesDone := func() bool {
		return len(e.Blackboard.Visited()) == len(r.Navigation.Waypoints) && e.taskIndex == len(r.Tasks)
	}
	for tick := 0; e.MaxTicks == 0 || tick < e.MaxTicks; tick++ {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		if e.completedChoice || (hasFixedRoute && routesDone() && r.Goal == nil) {
			result.Completed = true
			return result, e.checkpoint()
		}
		start := time.Now()
		png, readings, position, x := e.perceive(ctx, names, templates)
		if x != nil {
			return result, x
		}
		// Simulation actions use virtual time; the same speed filter still validates their observations.
		now := time.Now()
		if !e.Realtime {
			now = time.Unix(0, 0).Add(time.Duration(tick+1) * time.Second)
		}
		state := e.Blackboard.Observe(position, readings, now)
		state = e.observeMotion(state, readings)
		e.tickTime = now
		result.Ticks = tick + 1
		stageBeforeObservation := e.stageIndex
		if e.stageIndex < len(r.Stages) {
			stage := r.Stages[e.stageIndex]
			if stage.Until != nil && stage.Until.Match(readings, state.LastAction) {
				e.emit("log", "stage verified: "+stage.ID, &state, nil, png)
				e.stageIndex++
				e.emitPlan(false, &state)
				if x = e.checkpoint(); x != nil {
					return result, x
				}
			}
		}
		if len(r.Stages) > 0 && e.stageIndex == len(r.Stages) {
			result.Completed = true
			return result, e.checkpoint()
		}
		if e.stageIndex != stageBeforeObservation {
			continue
		}
		if r.Goal != nil && routesDone() && r.Goal.Match(state.ROIReadings, state.LastAction) {
			e.emit("log", "goal condition satisfied", &state, nil, png)
			result.Completed = true
			return result, e.checkpoint()
		}
		if e.taskIndex < len(r.Tasks) {
			e.Blackboard.SetNextTask(r.Tasks[e.taskIndex])
			state = e.Blackboard.Snapshot()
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
		problem, needsUser := e.detectProblem(state, readings, now, consecutiveUnstuck, choices)
		if problem != "" {
			handled, x := e.escalate(ctx, problem, needsUser, tactical, png, state, tick)
			if x != nil {
				return result, x
			}
			if handled {
				consecutiveUnstuck = 0
				continue
			}
		}
		if state.NextTask != "" {
			choices = nil
			for _, c := range r.Choices {
				if c.ID == state.NextTask {
					choices = []recipe.Choice{c}
					break
				}
			}
		}
		// Conditions are deterministic guards over the complete observation.
		// Tactical JSON deliberately truncates OCR and cannot evaluate these.
		if state.NextTask == "" {
			choices = e.eligibleChoices(e.readyChoices(choices), state)
		}
		if len(choices) == 0 {
			return result, fmt.Errorf("no choice matches the current observation")
		}
		var scores []decider.ScoredChoice
		if len(choices) == 1 {
			scores = []decider.ScoredChoice{{ChoiceID: choices[0].ID, Probability: 1, Reason: "only eligible action"}}
		} else if visual, ok := e.Decider.(decider.VisualDecider); ok {
			scores, x = visual.RankVisualChoices(ctx, tactical, r.Knowledge.GameRules, choices, png)
		} else {
			scores, x = e.Decider.RankChoices(ctx, tactical, r.Knowledge.GameRules, choices)
		}
		if x != nil {
			return result, x
		}
		scores, x = decider.Normalize(scores, choices)
		if x != nil {
			return result, x
		}
		var chosen recipe.Choice
		for _, c := range choices {
			if c.ID == scores[0].ChoiceID {
				chosen = c
				break
			}
		}
		// Cloud ranking can outlive the observed UI. Reject a guarded action
		// whose prerequisites changed while waiting; the next tick observes again.
		if len(choices) > 1 && e.competeGuards() && chosen.When != nil {
			matched, err := e.Runner.EvaluateCondition(ctx, *chosen.When)
			if err != nil {
				return result, err
			}
			if !matched {
				e.emit("log", "discarded stale decision: "+chosen.ID, &state, nil, nil)
				continue
			}
		}
		e.emit("tick", chosen.ID, &state, scores, png)
		e.markFired(chosen)
		e.inInterrupt = chosen.Reflex
		x = e.Runner.Execute(ctx, chosen)
		e.inInterrupt = false
		if x != nil {
			// A failed route wraps its acceptance timeout; count it before the
			// generic timeout path so repeated failures can escalate.
			if errors.Is(x, actuator.ErrRouteFailed) {
				e.routeFailures++
				e.Blackboard.SetLastAction(chosen.ID)
				e.noteExecuted(chosen, false)
				e.emit("log", x.Error(), &state, nil, png)
				continue
			}
			if errors.Is(x, actuator.ErrConditionTimeout) {
				e.emit("log", "observation timeout; skipped remaining steps: "+chosen.ID, &state, nil, png)
				continue
			}
			if errors.Is(x, errStageSatisfied) {
				continue
			}
			if errors.Is(x, errReflexTriggered) && e.pendingReflex != nil {
				rc := *e.pendingReflex
				e.pendingReflex = nil
				e.inInterrupt = true
				e.markFired(rc)
				rxErr := e.Runner.Execute(ctx, rc)
				e.inInterrupt = false
				if rxErr != nil {
					if errors.Is(rxErr, actuator.ErrConditionTimeout) {
						e.emit("log", "observation timeout; skipped remaining steps: "+rc.ID, &state, nil, png)
						continue
					}
					return result, rxErr
				}
				e.reflexes++
				e.Blackboard.SetLastAction(rc.ID)
				e.noteExecuted(rc, true)
				e.emit("log", "reflex input attempted: "+rc.ID, &state, nil, png)
				if rc.Complete {
					e.stageIndex = len(r.Stages)
					e.completedChoice = true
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
		e.Blackboard.SetLastAction(chosen.ID)
		e.noteExecuted(chosen, true)
		if chosen.Reflex {
			e.reflexes++
			e.emit("log", "reflex input attempted: "+chosen.ID, &state, nil, png)
		}
		if strings.HasPrefix(chosen.ID, "unstuck_") {
			consecutiveUnstuck++
		} else if state.LastAction == "move_forward_probe" && !state.IsStuck {
			consecutiveUnstuck = 0
		}
		if chosen.MarkWaypointVisited && state.ActiveWaypoint != nil {
			if state.DistanceToWaypoint <= r.Navigation.ArrivalRadius {
				e.Blackboard.MarkVisited(state.ActiveWaypoint.ID)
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
