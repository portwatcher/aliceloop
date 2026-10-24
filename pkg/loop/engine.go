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
	Frame   []byte                 `json:"-"`
}
type Result struct {
	Ticks          int      `json:"ticks"`
	Visited        []string `json:"visited"`
	TasksCompleted int      `json:"tasks_completed"`
	Completed      bool     `json:"completed"`
	Recoveries     int      `json:"recoveries"`
	Reflexes       int      `json:"reflexes,omitempty"`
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
	hash            string
	recoveries      int
	reflexes        int
	inInterrupt     bool
	pendingReflex   *recipe.Choice
	completedChoice bool
}

func (e *Engine) emit(kind, message string, s *blackboard.WorldState, scores []decider.ScoredChoice, frame []byte) {
	if e.Bus != nil {
		e.Bus.Publish(Event{Time: time.Now(), Kind: kind, Message: message, State: s, Scores: scores, Frame: frame})
	}
}
func (e *Engine) checkpoint() error {
	if e.StatePath == "" {
		return nil
	}
	return recipe.SaveProgress(e.StatePath, recipe.Progress{RecipeHash: e.hash, Visited: e.Blackboard.Visited(), TaskIndex: e.taskIndex})
}

var (
	errMacroInterrupted = errors.New("macro interrupted by exception")
	errReflexTriggered  = errors.New("macro interrupted by reflex")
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
		threshold := roi.Threshold
		if threshold == 0 {
			threshold = .02
		}
		if score >= threshold {
			text := fmt.Sprintf("color %.3f at %d,%d", score, box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2)
			return text, []bridge.TextBlock{{Text: name, Confidence: score, X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy()}}, nil
		}
		return "", nil, nil
	default:
		text, blocks, err := e.Driver.RecognizeROI(ctx, img, roi.Rect, roi.Type)
		if err != nil {
			return "", nil, fmt.Errorf("ROI %s: %w", name, err)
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
		result.Recoveries = e.recoveries
		result.Reflexes = e.reflexes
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
	var reflexChoices []recipe.Choice
	reflexROISet := map[string]bool{}
	var reflexROIs []string
	for _, c := range r.Choices {
		if c.Reflex && c.When != nil {
			reflexChoices = append(reflexChoices, c)
			for _, rn := range c.When.ROIs() {
				if !reflexROISet[rn] {
					reflexROISet[rn] = true
					reflexROIs = append(reflexROIs, rn)
				}
			}
		}
	}
	_, hasExceptionROI := r.Perception.ROIs["exception"]
	if (hasExceptionROI || len(reflexChoices) > 0) && e.Runner.BeforeStep == nil {
		e.Runner.BeforeStep = func(ctx context.Context, _ int, _ recipe.Step) error {
			if e.inInterrupt {
				return nil
			}
			img, _, err := e.Driver.Screencap(ctx)
			if err != nil {
				return err
			}
			if hasExceptionROI {
				roi := r.Perception.ROIs["exception"]
				text, _, err := e.recognizeROI(ctx, img, "exception", roi, templates)
				if err != nil {
					return err
				}
				if strings.TrimSpace(text) != "" {
					return fmt.Errorf("%w: %s", errMacroInterrupted, strings.TrimSpace(text))
				}
			}
			if len(reflexChoices) > 0 {
				snap := e.Blackboard.Snapshot()
				for _, rn := range reflexROIs {
					roi := r.Perception.ROIs[rn]
					text, _, err := e.recognizeROI(ctx, img, rn, roi, templates)
					if err != nil {
						return err
					}
					snap.ROIReadings[rn] = text
				}
				for i := range reflexChoices {
					if reflexChoices[i].When.Match(snap.ROIReadings, snap.LastAction) {
						rc := reflexChoices[i]
						e.pendingReflex = &rc
						return errReflexTriggered
					}
				}
			}
			return nil
		}
	}
	e.emit("log", "connected to "+e.Driver.Name()+"; decider="+e.Decider.Name(), nil, nil, nil)
	lastRecovery := -20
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
		result.Ticks = tick + 1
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
		problem := readings["exception"]
		if strings.Contains(strings.ToLower(readings["center_prompt"]), "captcha") {
			problem = "captcha"
		}
		if consecutiveUnstuck >= 3 {
			problem = "repeated obstacle recovery without progress"
		}
		if problem != "" && tick-lastRecovery >= 10 {
			if e.Planner == nil {
				return result, fmt.Errorf("recovery needs a configured planner: %s", problem)
			}
			if e.recoveries >= 3 {
				return result, fmt.Errorf("recovery limit reached")
			}
			recovery, x := e.Planner.Recover(ctx, tactical, png, problem)
			if x != nil {
				return result, x
			}
			if recovery.NeedsUser {
				return result, fmt.Errorf("user action required: %s", recovery.Reason)
			}
			e.inInterrupt = true
			x = e.Runner.Execute(ctx, recipe.Choice{ID: "recovery", Steps: recovery.Steps})
			e.inInterrupt = false
			if x != nil {
				return result, x
			}
			e.recoveries++
			lastRecovery = tick
			consecutiveUnstuck = 0
			e.Blackboard.SetLastAction("recovery")
			e.emit("log", "recovery: "+recovery.Reason, &state, nil, png)
			continue
		}
		choices := r.Choices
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
			choices = eligibleChoices(choices, state)
		}
		if len(choices) == 0 {
			return result, fmt.Errorf("no choice matches the current observation")
		}
		var scores []decider.ScoredChoice
		if len(choices) == 1 && choices[0].When != nil && state.NextTask == "" {
			scores = []decider.ScoredChoice{{ChoiceID: choices[0].ID, Probability: 1, Reason: "matched when condition"}}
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
		e.emit("tick", chosen.ID, &state, scores, png)
		if x = e.Runner.Execute(ctx, chosen); x != nil {
			if errors.Is(x, errReflexTriggered) && e.pendingReflex != nil {
				rc := *e.pendingReflex
				e.pendingReflex = nil
				e.inInterrupt = true
				rxErr := e.Runner.Execute(ctx, rc)
				e.inInterrupt = false
				if rxErr != nil {
					return result, rxErr
				}
				e.reflexes++
				e.Blackboard.SetLastAction(rc.ID)
				e.emit("log", "reflex: "+rc.ID, &state, nil, png)
				if rc.Complete {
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
		}
		if chosen.Complete {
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
