package loop

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// navLoop is the run's one navigation loop. A leg is the recipe's waypoint
// route or a stage's navigate goal; each observation localizes the actor,
// locates the leg's target, and keeps the progress signal, and the steering
// model turns the result into the next command. Steering runs locally, like
// a reflex: walking never waits for a decision request.
type navLoop struct {
	r         *recipe.Recipe
	localizer string
	steering  nav.Steering
	coordsROI string
	tracker   *nav.Tracker
	waypoints *nav.Waypoints
	// Camera-relative legs (HUD markers) calibrate their own gains and
	// learn speed from the distance readout.
	yaw, pitch, roll nav.Gain
	progress         nav.Progress
	speed            float64
	leg              string
	goal             *recipe.NavigateGoal
	stale            bool
	view             nav.View
	last             nav.Goal
	lastKnown        bool
	lastCmd          *nav.Command
	fixes            int
	// observed is true only after this tick accepted a fresh navigation fix.
	// A cached view must not keep an unrecognized screen alive indefinitely.
	observed    bool
	observedAt  time.Time
	mapAnchor   *mapTargetAnchor
	mapSequence int
}

func newNavLoop(r *recipe.Recipe) (*navLoop, error) {
	steering, err := nav.NewSteering(r.EffectiveSteering(), r.Navigation.Controls)
	if err != nil {
		return nil, err
	}
	c := r.Navigation.Controls.Effective()
	n := &navLoop{r: r, localizer: r.EffectiveLocalizer(), steering: steering, waypoints: nav.NewWaypoints(r.Navigation.Waypoints)}
	n.yaw = nav.Gain{PerDegree: c.YawPxPerDegree, AutoFlip: true}
	n.pitch = nav.Gain{PerDegree: c.PitchPxPerDegree, AutoFlip: true}
	n.roll = nav.Gain{PerDegree: 1000 / c.RollDegPerSecond, AutoFlip: true}
	for _, name := range sortedROINames(r) {
		if r.Perception.ROIs[name].Type == "ocr_coords" {
			n.coordsROI = name
			break
		}
	}
	n.tracker = nav.NewTracker(n.trackerConfig(nil), c.YawPxPerDegree)
	return n, nil
}

func (n *navLoop) trackerConfig(goal *recipe.NavigateGoal) nav.TrackerConfig {
	cfg := nav.TrackerConfig{StuckThreshold: n.r.Navigation.StuckThresholdDist, StuckTicks: n.r.Navigation.StuckTicks}
	if goal != nil && goal.StuckThreshold > 0 {
		cfg.StuckThreshold = goal.StuckThreshold
	}
	if goal == nil {
		cfg.MaxSpeed = n.r.Perception.MaxPlausibleSpeed
	}
	return cfg
}

// active returns the current leg: the stage's navigate goal, or the
// waypoint route of a recipe without stages.
func (n *navLoop) active(stageIndex int) (string, *recipe.NavigateGoal, bool) {
	if len(n.r.Stages) > 0 {
		if stageIndex < len(n.r.Stages) && n.r.Stages[stageIndex].Navigate != nil {
			s := n.r.Stages[stageIndex]
			return s.ID, s.Navigate, true
		}
		return "", nil, false
	}
	return "route", nil, len(n.r.Navigation.Waypoints) > 0
}

func (n *navLoop) arrivalRadius() float64 {
	if n.goal != nil && n.goal.ArrivalRadius > 0 {
		return n.goal.ArrivalRadius
	}
	return n.r.Navigation.ArrivalRadius
}

func (n *navLoop) target() string {
	if n.goal == nil {
		return recipe.TargetWaypoints
	}
	return n.goal.Target
}

// startLeg resets what a new frame of reference invalidates. Heading and
// gains carry over; the camera did not move between stages.
func (n *navLoop) startLeg(key string, goal *recipe.NavigateGoal) {
	n.leg, n.goal, n.stale = key, goal, true
	yaw := n.tracker.Yaw
	heading, known := n.tracker.Heading, n.tracker.HeadingKnown
	chirality := n.tracker.Chirality
	n.tracker = nav.NewTracker(n.trackerConfig(goal), yaw.PerDegree)
	n.tracker.Heading, n.tracker.HeadingKnown, n.tracker.Chirality = heading, known && n.target() == recipe.TargetMapPOI, chirality
	n.progress = nav.Progress{Threshold: n.trackerConfig(goal).StuckThreshold, Ticks: n.r.Navigation.StuckTicks}
	n.view = nav.View{}
	n.lastKnown, n.lastCmd = false, nil
	n.last, n.speed = nav.Goal{}, 0
	n.mapAnchor, n.mapSequence = nil, 0
}

func (n *navLoop) status(arrived bool) nav.Status {
	units := "world"
	switch n.target() {
	case recipe.TargetMapPOI:
		units = "map_px"
	case recipe.TargetHUDMarker:
		units = "readout"
	}
	yaw := n.tracker.Yaw.PerDegree
	if n.target() == recipe.TargetHUDMarker {
		yaw = n.yaw.PerDegree
	}
	s := nav.Status{Localizer: n.localizer, Target: n.target(), Steering: n.steering.Name(), Units: units, Arrived: arrived, YawPxPerDegree: yaw, Fixes: n.fixes}
	if n.target() == recipe.TargetHUDMarker {
		s.Localizer = recipe.LocalizerNone
	}
	return s
}

// observeCoords applies the HUD coordinate fix of this frame to the route.
func (n *navLoop) observeCoords(obs observation, last string, now time.Time) error {
	fix, ok, err := nav.HUDCoords{ROI: n.coordsROI}.Locate(nav.Frame{Readings: obs.readings})
	if err != nil {
		return err
	}
	if ok {
		var target *recipe.Point
		if n.view.Waypoint != nil {
			p := n.view.Waypoint.Point()
			target = &p
		}
		n.tracker.Observe(fix, nav.Observation{LastAction: last, Now: now, Target: target, PrevError: n.view.AngleError, PrevDistance: n.view.Distance, ArrivalRadius: n.arrivalRadius()})
		if !n.tracker.Noisy {
			n.fixes++
		}
	} else {
		n.tracker.Noisy = false
	}
	n.view = n.trackedView(nil)
	return nil
}

// trackedView turns the tracker into a view against a goal position; nil
// selects the nearest unvisited waypoint.
func (n *navLoop) trackedView(goal *nav.Goal) nav.View {
	t := n.tracker
	v := nav.View{Position: t.Position, PositionKnown: t.PositionKnown, Heading: t.Heading, HeadingKnown: t.HeadingKnown, Chirality: t.Chirality, Stuck: t.Stuck, Noisy: t.Noisy, ArrivalRadius: n.arrivalRadius(), AngleError: n.view.AngleError}
	var target recipe.Point
	switch {
	case goal != nil:
		target, v.Status.TargetID = goal.Position, goal.ID
	default:
		v.Remaining = n.waypoints.Remaining()
		wp, ok := n.waypoints.Next(t.Position)
		if !ok {
			v.AngleError = 0
			v.Status = n.status(false)
			return v
		}
		v.Waypoint, target, v.Status.TargetID = &wp, wp.Point(), wp.ID
		v.Elevation = wp.Z - t.Position.Z
	}
	v.Distance = nav.Distance(t.Position, target)
	v.DistanceKnown = t.PositionKnown
	if t.HeadingKnown {
		v.AngleError = nav.BearingError(t.Position, t.Heading, t.Chirality, target)
	}
	id := v.Status.TargetID
	v.Status = n.status(v.DistanceKnown && v.Distance <= v.ArrivalRadius)
	v.Status.TargetID, v.Status.BearingKnown = id, t.HeadingKnown
	return v
}

// observeMapFrame applies a fix read on the open map: the player relative to
// the leg's POI.
func (n *navLoop) observeMapFrame(f nav.Frame, last string, now time.Time) string {
	m := n.r.Navigation.Map
	scale := 1.0
	if w := n.r.Target.ScreenWidth; w > 0 && f.Image != nil {
		scale = float64(f.Image.Bounds().Dx()) / float64(w)
	}
	loc := nav.MapMarker{ROI: m.Player, Cone: m.Cone, Heading: m.Heading, Scale: scale}
	fix, goal, err := nav.LocateMap(loc, nav.MapPOI{ROI: n.goal.POI, Text: n.goal.Text}, f)
	if err != nil {
		return err.Error()
	}
	origin := recipe.Point{}
	n.tracker.Observe(fix, nav.Observation{LastAction: last, Now: now, Target: &origin, PrevError: n.view.AngleError, PrevDistance: n.view.Distance, ArrivalRadius: n.arrivalRadius()})
	n.fixes++
	n.stale = false
	n.view = n.trackedView(&goal)
	return ""
}

// observeMarker reads the HUD marker and its distance on the live frame,
// calibrating the gains from what the previous command achieved.
func (n *navLoop) observeMarker(obs observation, last string) string {
	h := n.r.EffectiveHUDMarker(n.goal)
	goal, _, err := nav.HUDMarker{Marker: h.Marker, MarkerText: h.MarkerText, Distance: h.Distance, FOVDeg: h.FOVDeg}.Locate(nav.Frame{Image: obs.img, Readings: obs.readings, Blocks: obs.blocks}, nil)
	if err != nil {
		n.view = nav.View{Status: n.status(false)}
		n.lastKnown = false
		return err.Error()
	}
	translated := nav.Translates(last)
	if cmd := n.lastCmd; cmd != nil && cmd.Synthesized && n.lastKnown && goal.BearingKnown && !goal.Clamped && !n.last.Clamped {
		n.yaw.Commanded(cmd.YawPx)
		n.yaw.Achieved(n.last.Bearing - goal.Bearing)
		n.pitch.Commanded(cmd.PitchInput)
		n.pitch.Achieved(n.last.Pitch - goal.Pitch)
		if cmd.RollMS != 0 {
			n.roll.Commanded(cmd.RollMS)
			before := math.Atan2(n.last.Bearing, n.last.Pitch) * 180 / math.Pi
			after := math.Atan2(goal.Bearing, goal.Pitch) * 180 / math.Pi
			n.roll.Achieved(nav.NormalizeDegrees(before - after))
		}
	}
	if goal.DistanceKnown {
		if cmd := n.lastCmd; translated && n.last.DistanceKnown && cmd != nil && cmd.WalkMS > 0 && n.last.Distance > goal.Distance {
			speed := (n.last.Distance - goal.Distance) / float64(cmd.WalkMS)
			if n.speed == 0 {
				n.speed = speed
			} else {
				n.speed = .5*n.speed + .5*speed
			}
		}
		n.progress.Observe(goal.Distance, translated)
	}
	if goal.BearingKnown || goal.DistanceKnown {
		n.fixes++
	}
	radius := n.arrivalRadius()
	v := nav.View{Distance: goal.Distance, DistanceKnown: goal.DistanceKnown, AngleError: goal.Bearing, Pitch: goal.Pitch, Clamped: goal.Clamped, ArrivalRadius: radius, Stuck: n.progress.Stuck, PositionKnown: goal.BearingKnown, HeadingKnown: goal.BearingKnown, Chirality: 1}
	v.Status = n.status(goal.DistanceKnown && goal.Distance <= radius)
	v.Status.TargetID, v.Status.BearingKnown, v.Status.PitchErrorDeg = goal.ID, goal.BearingKnown, goal.Pitch
	n.view, n.last, n.lastKnown = v, goal, goal.BearingKnown
	return ""
}

// arrived reports whether the current leg has reached its target.
func (n *navLoop) arrived() bool { return n.view.Status.Arrived }

// command asks the steering model for the next input. Recipe choices with
// the conventional IDs replace the synthesized macros.
func (n *navLoop) command(choices []recipe.Choice, search bool) (nav.Command, bool) {
	if h := n.r.EffectiveHUDMarker(n.goal); n.target() == recipe.TargetHUDMarker && h != nil && h.MarkerText != "" && !n.view.Status.BearingKnown {
		return nav.Command{}, false
	}
	speed := n.tracker.Speed
	yaw := n.tracker.Yaw
	if n.target() == recipe.TargetHUDMarker {
		speed, yaw = n.speed, n.yaw
	}
	s := nav.Situation{View: n.view, Arrived: n.arrived(), ArrivalRadius: n.arrivalRadius(), Speed: speed, Yaw: yaw, Pitch: n.pitch, Roll: n.roll, Override: overrides(choices)}
	if search {
		if g, ok := n.steering.(nav.Ground); ok {
			return g.Search(s), true
		}
		return nav.Command{}, false
	}
	return n.steering.Next(s)
}

func overrides(choices []recipe.Choice) func(string) (recipe.Choice, bool) {
	return func(id string) (recipe.Choice, bool) {
		for _, c := range choices {
			if c.When != nil {
				continue
			}
			if c.ID == id || (strings.HasSuffix(id, "_") && strings.HasPrefix(c.ID, id)) {
				return c, true
			}
		}
		return recipe.Choice{}, false
	}
}

// executed records a finished choice: moving invalidates a map fix, an
// unstuck response clears the detectors, and a synthesized command's inputs
// are kept for calibration against the next observation.
func (n *navLoop) executed(c recipe.Choice, cmd *nav.Command) {
	if c.Moves || nav.Translates(c.ID) || strings.HasPrefix(c.ID, "unstuck_") || strings.HasPrefix(c.ID, "spiral_search_") {
		n.stale = true
	}
	if strings.HasPrefix(c.ID, "unstuck_") {
		n.tracker.ClearStuck()
		n.progress.Clear()
	}
	n.lastCmd = cmd
	if cmd != nil && cmd.Synthesized && n.target() != recipe.TargetHUDMarker {
		n.tracker.Commanded(cmd.YawPx, cmd.WalkMS)
	}
}

// markVisited records an interacted waypoint and selects the next one.
func (n *navLoop) markVisited(id string) nav.View {
	n.waypoints.MarkVisited(id)
	if n.target() == recipe.TargetWaypoints {
		n.view = n.trackedView(nil)
	}
	return n.view
}

func (n *navLoop) clearStuck() {
	n.tracker.ClearStuck()
	n.progress.Clear()
}

// observeNavigation runs the navigation half of a tick and stores the view.
// A problem (the map would not open, the marker is missing) goes to
// escalation like any other.
func (e *Engine) observeNavigation(ctx context.Context, obs observation, now time.Time) (blackboard.WorldState, string, error) {
	n := e.nav
	n.observed = false
	n.observedAt = time.Time{}
	observedAt := now
	if e.Realtime && !obs.capturedAt.IsZero() {
		observedAt = obs.capturedAt
	}
	fixes := n.fixes
	key, goal, ok := n.active(e.stageIndex)
	if !ok {
		if n.leg != "" {
			n.leg = ""
			e.Blackboard.ClearNavigation()
		}
		return e.Blackboard.Snapshot(), "", nil
	}
	if key != n.leg {
		n.startLeg(key, goal)
	}
	last := e.Blackboard.Snapshot().LastAction
	switch n.target() {
	case recipe.TargetWaypoints:
		if err := n.observeCoords(obs, last, now); err != nil {
			return e.Blackboard.Snapshot(), "", err
		}
	case recipe.TargetMapPOI:
		if h := e.Recipe.Navigation.HeadingROI; h != "" {
			if deg, ok := nav.HeadingFromRotation(obs.readings[h]); ok {
				n.tracker.Heading, n.tracker.HeadingKnown = deg, true
			}
		}
		if n.stale {
			frame, problem, err := e.observeMap(ctx, goal)
			if err != nil || problem != "" {
				if frame.Image != nil {
					message := problem
					if err != nil {
						message = err.Error()
					}
					if evidenceErr := e.emitMapObservation(frame, message); evidenceErr != nil && err == nil {
						err = evidenceErr
					}
				}
				return e.Blackboard.Snapshot(), problem, err
			}
			problem = n.observeMapFrame(frame.Frame, last, now)
			if e.Realtime && !frame.capturedAt.IsZero() {
				observedAt = frame.capturedAt
			}
			if err = e.emitMapObservation(frame, problem); err != nil {
				return e.Blackboard.Snapshot(), "", err
			}
			if problem != "" {
				return e.Blackboard.Snapshot(), problem, nil
			}
		}
	case recipe.TargetHUDMarker:
		if problem := n.observeMarker(obs, last); problem != "" {
			if n.r.EffectiveHUDMarker(n.goal).MarkerText != "" {
				return e.Blackboard.SetNavigation(n.view), "", fmt.Errorf("text navigation stopped: %s", problem)
			}
			return e.Blackboard.Snapshot(), problem, nil
		}
	}
	n.observed = n.fixes > fixes && !n.view.Noisy
	if n.observed {
		n.observedAt = observedAt
	}
	return e.Blackboard.SetNavigation(n.view), "", nil
}
