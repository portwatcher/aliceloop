package recipe

import "fmt"

// Escalation defines the local, deterministic triggers that stop a stage and
// hand one bounded request to the slow planner. No model decides whether the
// run is stuck; the triggers do, and the planner only answers.
type Escalation struct {
	// StageTimeoutMS is an absolute limit per stage, ordered task, or goal run.
	// Live runs cancel all stage work at the wall deadline; simulations use ticks.
	StageTimeoutMS int `yaml:"stage_timeout_ms,omitempty" json:"stage_timeout_ms,omitempty"`
	// ProgressTimeoutMS is a separate no-progress deadline. Only a fresh,
	// accepted navigation distance improving its historical best renews it.
	// Zero disables it; stages without reliable distances keep the initial bound.
	ProgressTimeoutMS int `yaml:"progress_timeout_ms,omitempty" json:"progress_timeout_ms,omitempty"`
	// NoChangeRepeats bounds repeated actions without observed progress and
	// consecutive unchanged, unsatisfied wait_until samples (first sample = 1).
	NoChangeRepeats int `yaml:"no_change_repeats,omitempty" json:"no_change_repeats,omitempty"`
	// UnknownScreenMS triggers when no guarded choice, stage condition, or
	// anomaly has matched and no fresh navigation fix was accepted for this long.
	UnknownScreenMS int `yaml:"unknown_screen_ms,omitempty" json:"unknown_screen_ms,omitempty"`
	// MaxPerStage caps planner requests per stage (default 2); the next trigger stops the run.
	MaxPerStage int `yaml:"max_per_stage,omitempty" json:"max_per_stage,omitempty"`
	// MaxTotal caps planner requests per run (default 3).
	MaxTotal int `yaml:"max_total,omitempty" json:"max_total,omitempty"`
	// StopOnly makes every trigger stop the run for the user instead of asking
	// the planner, while tactical decisions stay enabled. `run --no-recovery`
	// forces the same policy from the command line.
	StopOnly  bool      `yaml:"stop_only,omitempty" json:"stop_only,omitempty"`
	Anomalies []Anomaly `yaml:"anomalies,omitempty" json:"anomalies,omitempty"`
}

// Anomaly names an observed screen that the recipe cannot handle. NeedsUser
// stops immediately without a planner request; captchas belong here.
type Anomaly struct {
	ID        string    `yaml:"id" json:"id"`
	When      Condition `yaml:"when" json:"when"`
	NeedsUser bool      `yaml:"needs_user,omitempty" json:"needs_user,omitempty"`
}

const (
	DefaultEscalationPerStage = 2
	DefaultEscalationTotal    = 3
)

// Effective returns the configured limits with defaults applied. A nil
// escalation keeps the legacy behavior: three planner requests per run and no
// per-stage cap or timing triggers.
func (e *Escalation) Effective() Escalation {
	var out Escalation
	if e != nil {
		out = *e
	}
	if out.MaxTotal == 0 {
		out.MaxTotal = DefaultEscalationTotal
	}
	if out.MaxPerStage == 0 {
		if e == nil {
			out.MaxPerStage = out.MaxTotal
		} else {
			out.MaxPerStage = DefaultEscalationPerStage
		}
	}
	return out
}

func (r Recipe) validateEscalation() error {
	e := r.Escalation
	if e == nil {
		return nil
	}
	for name, v := range map[string]int{"stage_timeout_ms": e.StageTimeoutMS, "progress_timeout_ms": e.ProgressTimeoutMS, "unknown_screen_ms": e.UnknownScreenMS} {
		if v < 0 || v > 3600000 {
			return fmt.Errorf("escalation.%s must be 0–3600000", name)
		}
	}
	for name, v := range map[string]int{"no_change_repeats": e.NoChangeRepeats, "max_per_stage": e.MaxPerStage, "max_total": e.MaxTotal} {
		if v < 0 || v > 100 {
			return fmt.Errorf("escalation.%s must be 0–100", name)
		}
	}
	ids := map[string]bool{}
	for _, a := range e.Anomalies {
		if a.ID == "" || len(a.ID) > 64 || ids[a.ID] {
			return fmt.Errorf("invalid or duplicate anomaly ID %q", a.ID)
		}
		ids[a.ID] = true
		if err := a.When.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("anomaly %s: %w", a.ID, err)
		}
	}
	return nil
}
