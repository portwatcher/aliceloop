package node

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// LegIO is what a navigation leg needs from the controller. The Maa
// adapter implements it with the tasker's controller and recipe nodes; tests
// use the simulator directly.
type LegIO interface {
	// Observe captures a fresh frame and returns the leg's readings on it,
	// keyed by reading name, with the capture time.
	Observe(ctx context.Context, readings []Reading) (nav.Frame, time.Time, error)
	// Reflex runs the first reflex node whose recognition hits on the
	// frame, returning its name, or "" when none matched.
	Reflex(ctx context.Context, f nav.Frame, nodes []string) (string, error)
	// Execute sends one steering macro.
	Execute(ctx context.Context, c nav.Choice) error
	// Arrive runs a waypoint's arrival action node.
	Arrive(ctx context.Context, w RouteWaypoint) error
}

// LegStep is one observation of a leg, kept as evidence.
type LegStep struct {
	Step     int     `json:"step"`
	Waypoint string  `json:"waypoint"`
	Distance float64 `json:"distance"`
	Known    bool    `json:"known"`
	Heading  float64 `json:"heading"`
	Error    float64 `json:"angle_error"`
	Stuck    bool    `json:"stuck"`
	Noisy    bool    `json:"noisy,omitempty"`
	// Lost marks a frame the localizer found no fix on; no input follows it.
	// Miss is what it read instead, when it can say.
	Lost bool   `json:"lost,omitempty"`
	Miss string `json:"miss,omitempty"`
	// Offset is a map_route leg's distance from the route's path; Skipped
	// counts the waypoints it left behind, starting or resuming ahead.
	Offset  float64 `json:"offset,omitempty"`
	Skipped int     `json:"skipped,omitempty"`
	Command string  `json:"command,omitempty"`
	Reflex  string  `json:"reflex,omitempty"`
}

// LegResult summarizes a finished leg.
type LegResult struct {
	Reached []string  `json:"reached"`
	Steps   []LegStep `json:"steps"`
}

// Leg failure classes; each wraps the concrete reason.
var (
	ErrLegSteps    = errors.New("navigation leg exceeded max_steps")
	ErrLegTimeout  = errors.New("navigation leg exceeded timeout_ms")
	ErrLegProgress = errors.New("navigation leg made no progress within progress_timeout_ms")
	ErrLegLost     = errors.New("navigation leg found no fix on max_lost observations in a row")
	// ErrLegOffRoute ends a map_route leg whose actor is farther from the
	// route's path than max_offset: at the start, before any input, or on
	// the way. Walking straight to a far waypoint would leave the route.
	ErrLegOffRoute = errors.New("navigation leg is off the route's path")
)

// RunLeg drives one leg to the last waypoint. It reuses pkg/nav: the
// hud_coords and minimap localizers, the tracker's differential heading,
// chirality and stuck detection, and ground steering's synthesized macros.
// A frame without a fix sends no input: the leg observes again, within its
// caps, and a run of max_lost such frames ends it.
func RunLeg(ctx context.Context, p NavigateParams, route Route, io LegIO, onStep func(LegStep)) (LegResult, error) {
	var out LegResult
	if err := p.Validate(); err != nil {
		return out, err
	}
	waypoints, err := p.Waypoints(route)
	if err != nil {
		return out, err
	}
	controls := p.Controls.Effective()
	steering, err := nav.NewSteering(p.Steering, controls)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	loc, err := p.localization(ctx, route, io)
	if err != nil {
		return out, err
	}
	loc.target, loc.steering = p.Target.Kind, steering.Name()
	if p.Localizer.Kind == LocalizerMap3D && steering.Name() != nav.SteeringCamera3D {
		// On land the actor cannot change its height, and the map's heights
		// (the video's camera or character) are not the live one's: compare
		// positions in the plane only.
		loc.planar = true
		planar := make([]RouteWaypoint, len(waypoints))
		for i, w := range waypoints {
			w.Z = 0
			planar[i] = w
		}
		waypoints = planar
	}
	// undo is the camera turn of the last command; a map3d leg that then
	// finds no fix turns it back once, to the view that last localized.
	var undo nav.Step
	var lastFix time.Time
	tracker := nav.NewTracker(nav.TrackerConfig{StuckThreshold: p.StuckThreshold, StuckTicks: p.StuckObservations, MaxSpeed: p.MaxSpeed}, controls.YawPxPerDegree)
	tracker.Chirality = loc.chirality
	// Pitch inverts on many games' option; the gain finds out by itself.
	tracker.PitchGain = nav.Gain{PerDegree: controls.PitchPxPerDegree, AutoFlip: true}
	if p.Localizer.Kind == LocalizerMap3D {
		// A map pose is noisy where the map is weak (underwater): learn the
		// gains only from clear turns, a bounded step at a time, and flip
		// the pitch's sign only on two contrary turns in a row.
		for _, g := range []*nav.Gain{&tracker.Yaw, &tracker.PitchGain} {
			g.FlipAfter, g.MinDeg, g.MaxStep = 2, 3, 2
		}
	}
	var view nav.View
	last := ""
	best, bestAt := -1.0, time.Time{}
	index, lost := 0, 0
	// held is the lease of keys a command pressed and left down
	// (ContinuousForward): a frame without a fix, a reflex and the end of
	// the leg release them, so nothing moves on stale information.
	held := map[string]bool{}
	releaseHeld := func(ctx context.Context) error {
		if len(held) == 0 {
			return nil
		}
		c := nav.Choice{ID: "release_lease", Description: "Release the keys held across observations"}
		for k := range held {
			c.Steps = append(c.Steps, nav.Step{Action: "key_up", Key: k})
		}
		clear(held)
		return io.Execute(ctx, c)
	}
	defer func() {
		// the leg's context may be over; the release must still go out
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = releaseHeld(rctx)
	}()
	for step := 1; step <= p.MaxSteps; step++ {
		if err := legErr(ctx); err != nil {
			return out, err
		}
		frame, at, err := io.Observe(ctx, loc.readings)
		if err != nil {
			return out, legErrOr(ctx, fmt.Errorf("observe: %w", err))
		}
		record := LegStep{Step: step, Waypoint: waypoints[index].ID}
		if handled, err := io.Reflex(ctx, frame, p.Reflexes); err != nil {
			return out, legErrOr(ctx, fmt.Errorf("reflex: %w", err))
		} else if handled != "" {
			if err := releaseHeld(ctx); err != nil {
				return out, legErrOr(ctx, fmt.Errorf("release: %w", err))
			}
			record.Reflex = handled
			out.Steps = append(out.Steps, record)
			if onStep != nil {
				onStep(record)
			}
			// The reflex changed the screen; the next fix must not
			// attribute its displacement to the last steering command.
			last = ""
			continue
		}
		target := waypoints[index]
		goal := nav.Point{X: target.X, Y: target.Y, Z: target.Z}
		if loc.planar {
			goal.Z = 0
		}
		fix, ok, err := loc.localizer.Locate(frame)
		if errors.Is(err, nav.ErrNoFix) {
			record.Miss, ok, err = err.Error(), false, nil
		}
		if ok && loc.planar {
			fix.Position.Z = 0
		}
		if ok {
			lastFix = at
		}
		if err != nil {
			return out, legErrOr(ctx, err)
		}
		if ok {
			lost = 0
			tracker.Observe(fix, nav.Observation{LastAction: last, Now: at, Target: &goal, PrevError: view.AngleError, PrevDistance: view.Distance, ArrivalRadius: p.ArrivalRadius})
			// A map_route leg goes on from where the actor is along the
			// route, never back, and refuses to leave the route's path.
			if p.Target.Kind == TargetMapRoute && !tracker.Noisy {
				s, off := alongRoute(waypoints, tracker.Position)
				record.Offset = off
				if limit := p.Target.maxOffset(); off > limit {
					out.Steps = append(out.Steps, record)
					if onStep != nil {
						onStep(record)
					}
					return out, fmt.Errorf("%w: %.1f %s from it near %s (max_offset %.1f)", ErrLegOffRoute, off, loc.units, waypoints[index].ID, limit)
				}
				if next := aheadOf(s, index, len(waypoints)); next > index {
					record.Skipped = next - index
					index, best, bestAt = next, -1, time.Time{}
					tracker.ClearStuck()
					target = waypoints[index]
					goal = nav.Point{X: target.X, Y: target.Y, Z: target.Z}
					record.Waypoint = target.ID
				}
			}
		}
		view = legView(tracker, goal, target.ID, p.ArrivalRadius, view.AngleError, loc)
		if l := controls.LookaheadUnits; l > 0 && tracker.PositionKnown && !view.Status.Arrived {
			aimAhead(&view, tracker, waypoints[index:], l, loc.planar)
		}
		record.Distance, record.Known, record.Heading, record.Error, record.Stuck, record.Noisy, record.Lost = view.Distance, view.DistanceKnown, view.Heading, view.AngleError, view.Stuck, view.Noisy, !ok
		if ok && view.DistanceKnown && !view.Noisy {
			if best < 0 || best-view.Distance >= max(p.StuckThreshold, 0.01) {
				best, bestAt = view.Distance, at
			}
		}
		if ok && view.Status.Arrived {
			if err := io.Arrive(ctx, target); err != nil {
				return out, legErrOr(ctx, fmt.Errorf("arrival action at %s: %w", target.ID, err))
			}
			out.Reached = append(out.Reached, target.ID)
			out.Steps = append(out.Steps, record)
			if onStep != nil {
				onStep(record)
			}
			index++
			if index == len(waypoints) {
				return out, nil
			}
			best, bestAt, last = -1, time.Time{}, ""
			tracker.ClearStuck()
			continue
		}
		if p.ProgressTimeoutMS > 0 && !bestAt.IsZero() && at.Sub(bestAt) > time.Duration(p.ProgressTimeoutMS)*time.Millisecond {
			return out, fmt.Errorf("%w: best distance %.2f to %s", ErrLegProgress, best, target.ID)
		}
		if !ok {
			// Without a fix the view is the last one; steering on it would
			// walk blind, and a held key would keep walking: the lease ends.
			// The displacement the next fix measures is still the last
			// command's.
			coasting := p.CoastMS > 0 && len(held) > 0 && !lastFix.IsZero() && at.Sub(lastFix) <= time.Duration(p.CoastMS)*time.Millisecond
			if coasting {
				record.Command = "coast"
			} else if err := releaseHeld(ctx); err != nil {
				return out, legErrOr(ctx, fmt.Errorf("release: %w", err))
			}
			if !coasting && p.Localizer.Kind == LocalizerMap3D && lost == 2 && (undo.DX != 0 || undo.DY != 0) {
				// The turn looked where the map cannot place the view:
				// turn back once to where the last fix was. It moves the
				// camera only, never the actor.
				back := nav.Choice{ID: "undo_turn", Description: "Turn the camera back to the view that last localized", Steps: []nav.Step{undo}}
				if err := io.Execute(ctx, back); err != nil {
					return out, legErrOr(ctx, fmt.Errorf("execute undo_turn: %w", err))
				}
				record.Command, undo = back.ID, nav.Step{}
				last = ""
			}
			out.Steps = append(out.Steps, record)
			if onStep != nil {
				onStep(record)
			}
			if lost++; lost >= p.lostLimit() {
				return out, fmt.Errorf("%w (%d) toward %s: %s", ErrLegLost, lost, target.ID, firstNonBlank(record.Miss, "the localizer found nothing"))
			}
			continue
		}
		cmd, ok := steering.Next(nav.Situation{View: view, ArrivalRadius: p.ArrivalRadius, Speed: tracker.Speed, Yaw: tracker.Yaw, Pitch: tracker.PitchGain})
		if !ok {
			return out, fmt.Errorf("steering has no command toward %s", target.ID)
		}
		record.Command = cmd.Choice.ID
		out.Steps = append(out.Steps, record)
		if onStep != nil {
			onStep(record)
		}
		if err := io.Execute(ctx, cmd.Choice); err != nil {
			return out, legErrOr(ctx, fmt.Errorf("execute %s: %w", cmd.Choice.ID, err))
		}
		undo = nav.Step{Action: "mouse_move_rel", DurationMS: 180}
		for _, s := range cmd.Choice.Steps {
			switch s.Action {
			case "key_down":
				held[s.Key] = true
			case "key_up":
				delete(held, s.Key)
			case "mouse_move_rel":
				undo.DX, undo.DY = undo.DX-s.DX, undo.DY-s.DY
			}
		}
		last = cmd.Choice.ID
		if strings.HasPrefix(cmd.Choice.ID, "unstuck_") {
			tracker.ClearStuck()
		}
		if cmd.Synthesized {
			tracker.Commanded(cmd.YawPx, cmd.WalkMS)
			tracker.CommandedPitch(cmd.PitchInput)
		}
	}
	return out, fmt.Errorf("%w (%d) before %s", ErrLegSteps, p.MaxSteps, waypoints[index].ID)
}

// legLocalization is the leg's localizer with what it implies: the readings
// it observes, the units of its fixes, whether they carry an altitude and
// the tracker's initial chirality.
type legLocalization struct {
	localizer nav.Localizer
	readings  []Reading
	units     string
	// planar fixes have no altitude, so the waypoints' z is ignored.
	planar    bool
	chirality float64
	// target and steering are the kinds the status reports.
	target, steering string
}

func (p NavigateParams) localization(ctx context.Context, route Route, io LegIO) (legLocalization, error) {
	switch p.Localizer.Kind {
	case LocalizerMinimap:
		return minimapLocalization(*p.Localizer.Minimap, route, io)
	case LocalizerMap3D:
		return map3dLocalization(ctx, *p.Localizer.Map3D, io)
	}
	coords := *p.Localizer.Coords
	return legLocalization{localizer: nav.HUDCoords{ROI: coords.Name}, readings: []Reading{coords}, units: "world", chirality: 1}, nil
}

// legView is the tracker's state against one goal.
func legView(t *nav.Tracker, goal nav.Point, id string, radius, prevError float64, loc legLocalization) nav.View {
	v := nav.View{Position: t.Position, PositionKnown: t.PositionKnown, Heading: t.Heading, HeadingKnown: t.HeadingKnown, Chirality: t.Chirality, Stuck: t.Stuck, Noisy: t.Noisy, ArrivalRadius: radius, AngleError: prevError}
	v.Distance = nav.Distance(t.Position, goal)
	v.DistanceKnown = t.PositionKnown
	v.Elevation = goal.Z - t.Position.Z
	if t.HeadingKnown {
		v.AngleError = nav.BearingError(t.Position, t.Heading, t.Chirality, goal)
	}
	if t.PitchKnown && t.PositionKnown {
		// the goal's elevation angle from here, less where the camera looks
		up := math.Atan2(goal.Z-t.Position.Z, math.Hypot(goal.X-t.Position.X, goal.Y-t.Position.Y)) * 180 / math.Pi
		v.Pitch, v.PitchKnown, v.CameraPitch = up-t.Pitch, true, t.Pitch
	}
	target, steering := firstNonBlank(loc.target, TargetRouteWaypoint), firstNonBlank(loc.steering, nav.SteeringGround)
	v.Status = nav.Status{Localizer: loc.localizer.Name(), Target: target, Steering: steering, TargetID: id, Units: loc.units,
		Arrived: v.DistanceKnown && !v.Noisy && v.Distance <= radius, BearingKnown: t.HeadingKnown, YawPxPerDegree: t.Yaw.PerDegree}
	if v.PitchKnown {
		v.Status.PitchErrorDeg = v.Pitch
	}
	return v
}

func firstNonBlank(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func legErr(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrLegTimeout
	}
	return ctx.Err()
}

func legErrOr(ctx context.Context, err error) error {
	if e := legErr(ctx); e != nil {
		return fmt.Errorf("%w: %v", e, err)
	}
	return err
}
