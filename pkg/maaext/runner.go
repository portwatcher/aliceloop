package maaext

import (
	"context"
	"errors"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// Runner runs a verified bundle through Maa's Tasker for the agent loop:
// one session per run, Maa's log in the run's evidence directory, the task
// detail as task.json, and the last failing AliceLoop node in the report.
type Runner struct {
	Runtime Runtime
	// NewController returns the run's controller: a custom one wrapping an
	// AliceLoop driver, or a Maa controller.
	NewController func(ctx context.Context) (custom maa.CustomController, ctrl *maa.Controller, err error)
	Decider       decider.Decider
	Resolvers     resolver.Chain
	Notify        resolver.Notifier
	SaveDraw      bool
}

var _ agent.Runner = (*Runner)(nil)

func (r *Runner) Run(ctx context.Context, spec agent.RunSpec) (agent.RunReport, error) {
	report := agent.RunReport{RunID: spec.Run.ID, Dir: spec.Run.Dir}
	if r.NewController == nil {
		return report, errors.New("runner has no controller factory")
	}
	custom, ctrl, err := r.NewController(ctx)
	if err != nil {
		return report, err
	}
	rt := r.Runtime
	rt.LogDir, rt.SaveDraw = spec.Run.MaaLogDir(), r.SaveDraw
	components := &Components{Catalog: spec.Bundle.Catalog(), Decider: r.Decider, Resolvers: r.Resolvers, Notify: r.Notify, Navigation: spec.Bundle}
	if dc, ok := custom.(*DriverController); ok {
		components.Hold = dc.HoldKey
		components.Move = dc.Move
		components.Macro = dc.Macro
	}
	s, err := Open(SessionOptions{Runtime: rt, Bundles: []string{spec.Bundle.Dir}, Custom: custom, Controller: ctrl, Components: components, Recorder: spec.Run})
	if err != nil {
		return report, err
	}
	task, runErr := s.Run(ctx, spec.Bundle.Entry)
	err = errors.Join(runErr, spec.Run.WriteJSON("task.json", task), s.Close())
	report.Success = runErr == nil && task.Success
	if err != nil {
		report.Error = err.Error()
	}
	if e, ok := agent.LastFailure(spec.Run.Dir); ok && !report.Success {
		report.FailedNode, report.FailedKind, report.FailedText = e.Node, e.Kind, e.Error
	}
	return report, nil
}
