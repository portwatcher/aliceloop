// Package agent is the outer loop around Maa: it compiles a task book and
// its attachments into a bundle, runs the bundle, reads the run's evidence,
// classifies a failure and repairs data — never engine code — before the
// next attempt. Hard caps on dollars, wall time and attempts bound the loop;
// a failure classified as an engine gap stops it with a report.
//
// Compile, run, classify and repair are interfaces. The model-backed
// compiler and repairer live elsewhere (pkg/planner); this package only
// sequences them, so the loop itself is deterministic and testable offline.
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// TaskBook is the natural-language source of a task and the per-game data
// files supplied with it.
type TaskBook struct {
	Name string `json:"name"`
	Text string `json:"text"`
	// Attachments are files the compiler may place in the bundle.
	Attachments []bundle.Attachment `json:"attachments,omitempty"`
	// AttachmentDir holds the attachment files.
	AttachmentDir string `json:"attachment_dir,omitempty"`
}

// CompileRequest asks for a bundle in OutDir. Previous and Repair are set
// after a failed attempt: the compiler applies the repair to data only.
type CompileRequest struct {
	Book     TaskBook
	Previous *bundle.Bundle
	Repair   *Repair
	OutDir   string
}

// Compiler produces a bundle directory (bundle.Bundle.Write).
type Compiler interface {
	Compile(ctx context.Context, req CompileRequest) error
}

// RunSpec is one execution of a verified bundle.
type RunSpec struct {
	Bundle  *bundle.Loaded
	Run     *evidence.Run
	Attempt int
}

// RunReport is what a run left behind, read from its evidence.
type RunReport struct {
	RunID   string `json:"run_id"`
	Dir     string `json:"dir"`
	Success bool   `json:"success"`
	// Error is the run's terminal error; FailedNode and FailedKind name the
	// last failing AliceLoop node event, when any.
	Error      string `json:"error,omitempty"`
	FailedNode string `json:"failed_node,omitempty"`
	FailedKind string `json:"failed_kind,omitempty"`
	FailedText string `json:"failed_text,omitempty"`
}

// Runner executes a bundle once and writes its evidence into spec.Run.
type Runner interface {
	Run(ctx context.Context, spec RunSpec) (RunReport, error)
}

// Class is where a failure's fix belongs.
type Class string

const (
	// TaskBookFact: the task book is missing or wrong about a fact of the
	// account or the task (a team slot, which domain, a preference).
	TaskBookFact Class = "task_book_fact"
	// Attachment: per-game data is wrong or missing (a template, a screen
	// signature, an OCR label, an ROI, a route coordinate, a key binding).
	Attachment Class = "attachment"
	// EngineGap: the need cannot be expressed in data with this binary (a
	// reserved node kind, an action Maa and AliceLoop lack). The loop stops
	// and reports it; it never patches the engine.
	EngineGap Class = "engine_gap"
)

// Failure is a classified run failure.
type Failure struct {
	Class   Class    `json:"class"`
	Node    string   `json:"node,omitempty"`
	Summary string   `json:"summary"`
	Files   []string `json:"evidence,omitempty"`
}

// Classifier reads a report (and its evidence directory) and classifies it.
type Classifier interface {
	Classify(ctx context.Context, r RunReport) (Failure, error)
}

// Repair is a data change for the next compile: a corrected or added task
// book fact, or replaced attachment files. It carries no code.
type Repair struct {
	Class Class `json:"class"`
	// TaskBook replaces the task book text when non-empty.
	TaskBook    string              `json:"task_book,omitempty"`
	Attachments []bundle.Attachment `json:"attachments,omitempty"`
	Notes       string              `json:"notes"`
}

// Repairer proposes a repair for a task-book or attachment failure.
type Repairer interface {
	Repair(ctx context.Context, f Failure, last CompileRequest) (Repair, error)
}

// SpendMeter reads the persistent API ledger; *spend.Guard implements it.
type SpendMeter interface {
	Snapshot(ctx context.Context) (spend.Snapshot, error)
}

// Caps bound the whole loop. All three are mandatory.
type Caps struct {
	USD      float64       `json:"usd"`
	Wall     time.Duration `json:"wall"`
	Attempts int           `json:"attempts"`
}

func (c Caps) validate() error {
	if !(c.USD > 0) || c.Wall <= 0 || c.Attempts < 1 || c.Attempts > 50 {
		return errors.New("agent caps need a positive dollar cap, a wall time and 1–50 attempts")
	}
	return nil
}

// Loop sequences the components. EvidenceRoot defaults to
// ~/.aliceloop/runs; WorkDir (bundle builds) defaults to
// ~/.aliceloop/bundles.
type Loop struct {
	Compiler     Compiler
	Runner       Runner
	Classifier   Classifier
	Repairer     Repairer
	Spend        SpendMeter
	Caps         Caps
	EvidenceRoot string
	WorkDir      string
	Clock        func() time.Time
}

// Outcome statuses.
const (
	Passed      = "passed"
	StoppedGap  = "engine_gap"
	CapUSD      = "cap_usd"
	CapWall     = "cap_wall"
	CapAttempts = "cap_attempts"
)

// Attempt is one compile-and-run.
type Attempt struct {
	N        int       `json:"attempt"`
	RunID    string    `json:"run_id"`
	Dir      string    `json:"dir"`
	Bundle   string    `json:"bundle"`
	Success  bool      `json:"success"`
	Failure  *Failure  `json:"failure,omitempty"`
	Repair   *Repair   `json:"repair,omitempty"`
	SpentUSD float64   `json:"spent_usd"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
}

// Outcome is the loop's result. Gap is set when it stopped on an engine
// gap: the report for the owner.
type Outcome struct {
	Status   string    `json:"status"`
	Attempts []Attempt `json:"attempts"`
	Gap      *Failure  `json:"engine_gap,omitempty"`
	SpentUSD float64   `json:"spent_usd"`
}

func (l *Loop) now() time.Time {
	if l.Clock != nil {
		return l.Clock()
	}
	return time.Now()
}

func defaultDir(dir, leaf string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".aliceloop", leaf), nil
}

// spent returns the dollars charged since base.
func (l *Loop) spent(ctx context.Context, base float64) (float64, error) {
	if l.Spend == nil {
		return 0, nil
	}
	s, err := l.Spend.Snapshot(ctx)
	if err != nil {
		return 0, fmt.Errorf("read spend ledger: %w", err)
	}
	return s.ChargedUSD - base, nil
}

// ledger is the spend ledger's snapshot for evidence; nil without a meter.
func (l *Loop) ledger(ctx context.Context) *spend.Snapshot {
	if l.Spend == nil {
		return nil
	}
	s, err := l.Spend.Snapshot(ctx)
	if err != nil {
		return nil
	}
	return &s
}
