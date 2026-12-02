package maaext

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// Step is one entry of a run's sequence. SkipWhen and Until are recognition
// nodes judged on a fresh frame by the probe: a SkipWhen hit skips the
// entry; after the entry, an Until miss sends the run back to step From
// until Max passes ran.
type Step struct {
	Entry
	Optional bool
	SkipWhen *ProbeNode
	Until    *ProbeNode
	Max      int
	From     int
}

// Plan is a whole run: the screens the first entry may start from (none
// skips the check), how long an unaccepted screen may change on its own
// before it is a blocker (a game still loading), and the steps.
type Plan struct {
	StartScreens []string
	StartSettle  time.Duration
	Steps        []Step
}

// Step outcomes.
const (
	OutcomePassed  = "passed"
	OutcomeFailed  = "failed"
	OutcomeSkipped = "skipped"
)

// StepOutcome is one executed or skipped pass of a step.
type StepOutcome struct {
	Index    int              `json:"index"`
	Name     string           `json:"name"`
	Pass     int              `json:"pass"`
	Outcome  string           `json:"outcome"`
	Optional bool             `json:"optional,omitempty"`
	SkipWhen string           `json:"skip_when,omitempty"`
	Report   *agent.RunReport `json:"report,omitempty"`
	Error    string           `json:"error,omitempty"`
}

// RepeatOutcome is how a repeat block ended: its until node hit, or Max
// passes ran without it.
type RepeatOutcome struct {
	From   int    `json:"from"`
	To     int    `json:"to"`
	Until  string `json:"until"`
	Passes int    `json:"passes"`
	Hit    bool   `json:"until_hit"`
}

// StartOutcome is the start-screen check.
type StartOutcome struct {
	Want     []string `json:"want"`
	Screen   string   `json:"screen"`
	Accepted bool     `json:"accepted"`
	Polls    int      `json:"polls"`
	Blockers int      `json:"blockers,omitempty"`
}

// PlanReport is the outcome of RunPlan. Passed is true when every entry
// that is not optional passed or was skipped.
type PlanReport struct {
	Start *StartOutcome `json:"start,omitempty"`
	// SelfCalibration is the camera's calibration after the start check
	// (recipe.SelfCalibrate).
	SelfCalibration *SelfCalOutcome `json:"self_calibration,omitempty"`
	Entries         []StepOutcome   `json:"entries"`
	Repeats         []RepeatOutcome `json:"repeats,omitempty"`
	Passed          bool            `json:"passed"`
	Error           string          `json:"error,omitempty"`
}

const (
	probeTimeout      = time.Minute
	startPoll         = 2 * time.Second
	maxStartBlockers  = 10
	startBlockerKind  = resolver.KindStartScreen
	defaultStepTimout = 10 * time.Minute
)

// StepsFromRecipe turns the recipe's manifest entries into steps; an entry
// keeps its own timeout.
func StepsFromRecipe(b *recipe.Loaded) ([]Step, error) {
	if len(b.Entries) == 0 {
		return nil, errors.New("the recipe lists no entries")
	}
	inverse := map[string]bool{}
	for _, n := range b.Nodes {
		inverse[n.Name] = n.Inverse
	}
	cond := func(name string) *ProbeNode {
		if name == "" {
			return nil
		}
		return &ProbeNode{Name: name, Inverse: inverse[name]}
	}
	steps := make([]Step, len(b.Entries))
	for i, e := range b.Entries {
		d, err := e.Duration()
		if err != nil {
			return nil, err
		}
		steps[i] = Step{Entry: Entry{Name: e.Name, Timeout: d}, Optional: e.Optional, SkipWhen: cond(e.SkipWhen)}
		if e.Repeat != nil {
			steps[i].Until, steps[i].Max, steps[i].From = cond(e.Repeat.Until), e.Repeat.Max, b.RepeatFrom(i)
		}
	}
	return steps, nil
}

// MaxDuration is the longest the plan's entries can take: every step's
// timeout times the passes of its block. Probes and the start check come on
// top.
func (p Plan) MaxDuration() time.Duration {
	passes := make([]int, len(p.Steps))
	for i := range passes {
		passes[i] = 1
	}
	for i, s := range p.Steps {
		if s.Until != nil {
			for k := s.From; k <= i; k++ {
				passes[k] = s.Max
			}
		}
	}
	var total time.Duration
	for i, s := range p.Steps {
		total += time.Duration(passes[i]) * s.timeout()
	}
	return total
}

func (s Step) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return defaultStepTimout
}

// RunPlan runs a whole sequence through one session (one controller
// connection): the start-screen check, then each step. The probes and the
// start check record into seq; each pass of an entry gets its own evidence
// run from newRun, with run.json written and the run closed here. An
// optional entry that fails does not stop the sequence. Errors of the run
// itself are in the report; err is a session that could not open or close.
func (r *Runner) RunPlan(ctx context.Context, b *recipe.Loaded, plan Plan, seq *evidence.Run, newRun func(index int, entry string, pass int) (*evidence.Run, error)) (PlanReport, error) {
	report := PlanReport{Entries: []StepOutcome{}}
	s, err := r.open(ctx, b, seq)
	if err != nil {
		report.Error = err.Error()
		return report, err
	}
	report.Start, err = checkStart(ctx, s, plan)
	if err == nil {
		report.SelfCalibration, err = r.selfCalibrate(ctx, s, b, seq)
	}
	if err == nil {
		err = r.runSteps(ctx, s, plan.Steps, seq, newRun, &report)
	}
	if err != nil {
		report.Error = err.Error()
	}
	report.Passed = err == nil
	return report, s.Close()
}

func (r *Runner) runSteps(ctx context.Context, s *Session, steps []Step, seq *evidence.Run, newRun func(int, string, int) (*evidence.Run, error), report *PlanReport) error {
	// passes[end] counts the finished passes of the block ending at end.
	passes := map[int]int{}
	blockEnd := make([]int, len(steps))
	for i := range blockEnd {
		blockEnd[i] = -1
	}
	for i, st := range steps {
		if st.Until != nil {
			for k := st.From; k <= i; k++ {
				blockEnd[k] = i
			}
		}
	}
	for i := 0; i < len(steps); {
		if err := ctx.Err(); err != nil {
			return err
		}
		st := steps[i]
		out := StepOutcome{Index: i, Name: st.Name, Pass: 1, Optional: st.Optional}
		if end := blockEnd[i]; end >= 0 {
			out.Pass = passes[end] + 1
		}
		skip := false
		if st.SkipWhen != nil {
			out.SkipWhen = st.SkipWhen.Name
			hit, err := probeOne(ctx, s, seq, *st.SkipWhen)
			if err != nil {
				out.Outcome, out.Error = OutcomeFailed, "skip_when: "+err.Error()
				report.Entries = append(report.Entries, out)
				return fmt.Errorf("%s: %s", st.Name, out.Error)
			}
			skip = hit
		}
		if skip {
			out.Outcome = OutcomeSkipped
		} else {
			run, openErr := newRun(i, st.Name, out.Pass)
			rep, err := r.runStep(ctx, s, st, run, openErr)
			out.Report = &rep
			out.Outcome = OutcomePassed
			if err != nil || !rep.Success {
				out.Outcome, out.Error = OutcomeFailed, failureText(rep, err)
			}
			if err != nil && rep.Dir == "" {
				report.Entries = append(report.Entries, out)
				return fmt.Errorf("%s: %w", st.Name, err)
			}
		}
		report.Entries = append(report.Entries, out)
		if out.Outcome == OutcomeFailed && !st.Optional {
			return fmt.Errorf("%s failed: %s", st.Name, out.Error)
		}
		if st.Until != nil {
			passes[i]++
			hit, err := probeOne(ctx, s, seq, *st.Until)
			if err != nil {
				return fmt.Errorf("%s: repeat.until: %w", st.Name, err)
			}
			if !hit && passes[i] < st.Max {
				i = st.From
				continue
			}
			report.Repeats = append(report.Repeats, RepeatOutcome{From: st.From, To: i, Until: st.Until.Name, Passes: passes[i], Hit: hit})
		}
		i++
	}
	return nil
}

// runStep runs one pass of an entry into its own evidence run. err is only
// set when the run could not be opened or recorded.
func (r *Runner) runStep(ctx context.Context, s *Session, st Step, run *evidence.Run, openErr error) (agent.RunReport, error) {
	if openErr != nil {
		return agent.RunReport{}, openErr
	}
	if err := s.SetRecorder(run, run.MaaLogDir()); err != nil {
		return agent.RunReport{RunID: run.ID, Dir: run.Dir}, errors.Join(err, run.Close())
	}
	ectx, cancel := context.WithTimeout(ctx, st.timeout())
	report := r.runEntry(ectx, s, st.Name, run)
	cancel()
	return report, errors.Join(run.WriteJSON("run.json", report), run.Close())
}

// probeOne judges one condition node on a fresh frame, recorded into seq.
func probeOne(ctx context.Context, s *Session, seq *evidence.Run, n ProbeNode) (bool, error) {
	if err := s.SetRecorder(seq, seq.MaaLogDir()); err != nil {
		return false, err
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	got, err := s.Probe(pctx, []ProbeNode{n}, false)
	return got.Hits[n.Name], err
}

// checkStart classifies fresh frames until one shows a start screen. An
// unaccepted screen may change on its own for StartSettle (a game still
// loading); after that it is a blocker for the resolver chain: the stop
// resolver ends the run, the pause resolver waits until the screen changed
// and the check repeats.
func checkStart(ctx context.Context, s *Session, plan Plan) (*StartOutcome, error) {
	if len(plan.StartScreens) == 0 {
		return nil, nil
	}
	out := &StartOutcome{Want: plan.StartScreens}
	deadline := time.Now().Add(plan.StartSettle)
	for {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		got, err := s.Probe(pctx, nil, true)
		cancel()
		if err != nil {
			return out, fmt.Errorf("start screen: %w", err)
		}
		out.Screen = got.Screen
		out.Polls++
		if slices.Contains(plan.StartScreens, got.Screen) {
			out.Accepted = true
			return out, nil
		}
		if !time.Now().Before(deadline) {
			if out.Blockers == maxStartBlockers {
				return out, fmt.Errorf("start screen: still %s after %d blockers", got.Screen, out.Blockers)
			}
			out.Blockers++
			reason := fmt.Sprintf("the game shows %s; the recipe starts from %s", got.Screen, strings.Join(plan.StartScreens, " or "))
			if err := s.Block(ctx, startBlockerKind, reason); err != nil {
				return out, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(startPoll):
		}
	}
}

func failureText(rep agent.RunReport, err error) string {
	if err != nil {
		return err.Error()
	}
	if rep.FailedNode != "" {
		return fmt.Sprintf("at %s (%s): %s", rep.FailedNode, rep.FailedKind, firstNonEmpty(rep.FailedText, rep.Error))
	}
	return rep.Error
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
