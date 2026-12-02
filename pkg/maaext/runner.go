package maaext

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/sight"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Runner runs a verified recipe through Maa's Tasker for the agent loop:
// one session per run, Maa's log in the run's evidence directory, the task
// detail as task.json, and the last failing AliceLoop node in the report.
type Runner struct {
	Runtime Runtime
	// NewController returns the run's controller: a custom one wrapping an
	// AliceLoop driver, or a Maa controller. It receives the context of the
	// whole run or sequence, which bounds the driver's calls for as long as
	// the session lives.
	NewController func(ctx context.Context) (custom maa.CustomController, ctrl *maa.Controller, err error)
	// KeepDriver says NewController hands out a driver controller that
	// outlives the session and its caller closes (SessionOptions.KeepDriver).
	KeepDriver bool
	Decider    decider.Decider
	Resolvers  resolver.Chain
	Notify     resolver.Notifier
	SaveDraw   bool
	// Map3D serves AliceNavigate's map3d legs; the caller closes it.
	Map3D *map3d.Pool
	// Sight serves a combat block's sight; the caller closes it.
	Sight *sight.Pool
	// CalibrationDir holds the machines' calibration profiles (pkg/calib;
	// "": ~/.aliceloop/calibration). The recipe's game's profile, when there
	// is one, takes the place of the recipe's control values.
	CalibrationDir string
	// SelfCalibrate lets RunPlan measure the camera's mouse gain before the
	// first entry when the recipe asks for it (recipe.SelfCalibrate); `run`
	// sets it unless told not to.
	SelfCalibrate bool
}

var _ agent.Runner = (*Runner)(nil)

// Run executes the recipe's entry once in a session of its own. Errors of
// the run itself end up in the report; only a session that could not open
// is an error.
func (r *Runner) Run(ctx context.Context, spec agent.RunSpec) (agent.RunReport, error) {
	s, err := r.open(ctx, spec.Recipe, spec.Run)
	if err != nil {
		return agent.RunReport{RunID: spec.Run.ID, Dir: spec.Run.Dir}, err
	}
	report := r.runEntry(ctx, s, spec.Recipe.Entry, spec.Run)
	if err := s.Close(); err != nil {
		report.Error = strings.TrimPrefix(report.Error+"\n"+err.Error(), "\n")
	}
	return report, nil
}

// Entry is one stage of a sequence: the recipe node posted as the task and
// the wall cap of that run (none when zero).
type Entry struct {
	Name    string
	Timeout time.Duration
}

// RunSequence runs the entries in order through one session, so one
// controller connection (one permission prompt for an elevated game)
// serves them all. Each entry gets its own evidence run from newRun, with
// run.json written and the run closed here; Maa's log moves along with it.
// The sequence stops at the first entry that fails, and the reports are
// those of the entries that ran.
func (r *Runner) RunSequence(ctx context.Context, b *recipe.Loaded, entries []Entry, newRun func(entry string) (*evidence.Run, error)) ([]agent.RunReport, error) {
	if len(entries) == 0 {
		return nil, errors.New("no entries")
	}
	var reports []agent.RunReport
	var s *Session
	var err error
	for i, e := range entries {
		run, openErr := newRun(e.Name)
		if openErr != nil {
			err = openErr
			break
		}
		if i == 0 {
			s, err = r.open(ctx, b, run)
		} else {
			err = s.SetRecorder(run, run.MaaLogDir())
		}
		if err != nil {
			err = errors.Join(err, run.Close())
			break
		}
		ectx, cancel := ctx, context.CancelFunc(func() {})
		if e.Timeout > 0 {
			ectx, cancel = context.WithTimeout(ctx, e.Timeout)
		}
		report := r.runEntry(ectx, s, e.Name, run)
		cancel()
		err = errors.Join(run.WriteJSON("run.json", report), run.Close())
		reports = append(reports, report)
		if err != nil || !report.Success {
			break
		}
	}
	if s != nil {
		err = errors.Join(err, s.Close())
	}
	return reports, err
}

// open connects the controller and loads the recipe into a session whose
// evidence goes to run.
func (r *Runner) open(ctx context.Context, b *recipe.Loaded, run *evidence.Run) (*Session, error) {
	if r.NewController == nil {
		return nil, errors.New("runner has no controller factory")
	}
	// the machine's calibration of the game's controls, when it has one
	var prof *calib.Profile
	if b.Game.ID != "" {
		p, ok, err := calib.Load(r.CalibrationDir, b.Game.ID)
		if err != nil {
			return nil, fmt.Errorf("calibration profile: %w", err)
		}
		if ok {
			prof = &p
		}
	}
	custom, ctrl, err := r.NewController(ctx)
	if err != nil {
		return nil, err
	}
	rt := r.Runtime
	rt.LogDir, rt.SaveDraw = run.MaaLogDir(), r.SaveDraw
	components := &Components{Catalog: b.Catalog(), Decider: r.Decider, Resolvers: r.Resolvers, Notify: r.Notify, Navigation: b, Recoveries: recoveries(b.Recoveries),
		Android: b.Game.Platform == recipe.PlatformAndroid, Map3D: r.Map3D, Sight: r.Sight, Calibration: prof}
	if b.State != nil {
		components.State = state.NewStore(*b.State)
	}
	components.Fight, components.FightClient = b.Combat, b.ClientSize
	if dc, ok := custom.(*DriverController); ok {
		// The driver's own input keeps Maa's controller queue out of every
		// step; a Maa controller sends through its own key and move posts.
		components.Hold = dc.HoldKey
		components.Move = dc.Move
		components.Macro = dc.Macro
		components.Live = dc.Live()
	}
	return Open(SessionOptions{Runtime: rt, Resources: []string{b.Dir}, Custom: custom, Controller: ctrl, KeepDriver: r.KeepDriver, Components: components, Recorder: run, ClientSize: b.ClientSize})
}

// runEntry posts entry and reads its outcome from the evidence. Errors of
// the run itself go into the report; the caller owns the session.
func (r *Runner) runEntry(ctx context.Context, s *Session, entry string, run *evidence.Run) agent.RunReport {
	report := agent.RunReport{RunID: run.ID, Dir: run.Dir}
	task, runErr := s.Run(ctx, entry)
	err := errors.Join(runErr, run.WriteJSON("task.json", task))
	report.Success = runErr == nil && task.Success
	if err != nil {
		report.Error = err.Error()
	}
	if e, ok := agent.LastFailure(run.Dir); ok && !report.Success {
		report.FailedNode, report.FailedKind, report.FailedText = e.Node, e.Kind, e.Error
	}
	return report
}

// recoveries is the manifest's recovery list as the resolver chain takes it.
func recoveries(rs []recipe.Recovery) []resolver.Recovery {
	out := make([]resolver.Recovery, 0, len(rs))
	for _, r := range rs {
		out = append(out, resolver.Recovery{Node: r.Node, Description: r.Description})
	}
	return out
}
