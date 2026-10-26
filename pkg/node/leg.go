package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// LegIO is what a navigation leg needs from the controller. The Maa
// adapter implements it with the tasker's controller and bundle nodes; tests
// use the simulator directly.
type LegIO interface {
	// Observe captures a fresh frame and returns the leg's readings on it,
	// keyed by reading name, with the capture time.
	Observe(ctx context.Context, readings []Reading) (nav.Frame, time.Time, error)
	// Reflex runs the first reflex node whose recognition hits on the
	// frame, returning its name, or "" when none matched.
	Reflex(ctx context.Context, f nav.Frame, nodes []string) (string, error)
	// Execute sends one steering macro.
	Execute(ctx context.Context, c recipe.Choice) error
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
	Command  string  `json:"command,omitempty"`
	Reflex   string  `json:"reflex,omitempty"`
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
)

// RunLeg drives one leg to the last waypoint. It reuses pkg/nav: the
// hud_coords localizer, the tracker's differential heading, chirality and
// stuck detection, and ground steering's synthesized macros.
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
	tracker := nav.NewTracker(nav.TrackerConfig{StuckThreshold: p.StuckThreshold, StuckTicks: p.StuckObservations, MaxSpeed: p.MaxSpeed}, controls.YawPxPerDegree)
	coords := *p.Localizer.Coords
	localizer := nav.HUDCoords{ROI: coords.Name}
	var view nav.View
	last := ""
	best, bestAt := -1.0, time.Time{}
	index := 0
	for step := 1; step <= p.MaxSteps; step++ {
		if err := legErr(ctx); err != nil {
			return out, err
		}
		frame, at, err := io.Observe(ctx, []Reading{coords})
		if err != nil {
			return out, legErrOr(ctx, fmt.Errorf("observe: %w", err))
		}
		record := LegStep{Step: step, Waypoint: waypoints[index].ID}
		if handled, err := io.Reflex(ctx, frame, p.Reflexes); err != nil {
			return out, legErrOr(ctx, fmt.Errorf("reflex: %w", err))
		} else if handled != "" {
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
		goal := recipe.Point{X: target.X, Y: target.Y, Z: target.Z}
		fix, ok, err := localizer.Locate(frame)
		if err != nil {
			return out, legErrOr(ctx, err)
		}
		if ok {
			tracker.Observe(fix, nav.Observation{LastAction: last, Now: at, Target: &goal, PrevError: view.AngleError, PrevDistance: view.Distance, ArrivalRadius: p.ArrivalRadius})
		}
		view = legView(tracker, goal, target.ID, p.ArrivalRadius, view.AngleError)
		record.Distance, record.Known, record.Heading, record.Error, record.Stuck, record.Noisy = view.Distance, view.DistanceKnown, view.Heading, view.AngleError, view.Stuck, view.Noisy
		if view.DistanceKnown && !view.Noisy {
			if best < 0 || best-view.Distance >= max(p.StuckThreshold, 0.01) {
				best, bestAt = view.Distance, at
			}
		}
		if view.Status.Arrived {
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
		cmd, ok := steering.Next(nav.Situation{View: view, ArrivalRadius: p.ArrivalRadius, Speed: tracker.Speed, Yaw: tracker.Yaw})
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
		last = cmd.Choice.ID
		if strings.HasPrefix(cmd.Choice.ID, "unstuck_") {
			tracker.ClearStuck()
		}
		if cmd.Synthesized {
			tracker.Commanded(cmd.YawPx, cmd.WalkMS)
		}
	}
	return out, fmt.Errorf("%w (%d) before %s", ErrLegSteps, p.MaxSteps, waypoints[index].ID)
}

// legView is the tracker's state against one goal, as the legacy loop's
// trackedView computes it.
func legView(t *nav.Tracker, goal recipe.Point, id string, radius, prevError float64) nav.View {
	v := nav.View{Position: t.Position, PositionKnown: t.PositionKnown, Heading: t.Heading, HeadingKnown: t.HeadingKnown, Chirality: t.Chirality, Stuck: t.Stuck, Noisy: t.Noisy, ArrivalRadius: radius, AngleError: prevError}
	v.Distance = nav.Distance(t.Position, goal)
	v.DistanceKnown = t.PositionKnown
	v.Elevation = goal.Z - t.Position.Z
	if t.HeadingKnown {
		v.AngleError = nav.BearingError(t.Position, t.Heading, t.Chirality, goal)
	}
	v.Status = nav.Status{Localizer: LocalizerHUDCoords, Target: TargetRouteWaypoint, Steering: recipe.SteeringGround, TargetID: id, Units: "world",
		Arrived: v.DistanceKnown && !v.Noisy && v.Distance <= radius, BearingKnown: t.HeadingKnown, YawPxPerDegree: t.Yaw.PerDegree}
	return v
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
