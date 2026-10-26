package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/evidence"
)

// Run drives the loop until a run passes, an engine gap is found, or a cap
// is reached. Caps are checked before every paid step (compile, repair) and
// before every run; the wall cap also bounds each step's context, and
// dollars are read from the persistent ledger, so a component that spends
// cannot exceed the loop's share without the next check stopping it.
func (l *Loop) Run(ctx context.Context, book TaskBook) (Outcome, error) {
	var out Outcome
	if err := l.Caps.validate(); err != nil {
		return out, err
	}
	if l.Compiler == nil || l.Runner == nil || l.Classifier == nil || l.Repairer == nil {
		return out, errors.New("agent loop needs a compiler, runner, classifier and repairer")
	}
	evidenceRoot, err := defaultDir(l.EvidenceRoot, "runs")
	if err != nil {
		return out, err
	}
	workDir, err := defaultDir(l.WorkDir, "bundles")
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, l.Caps.Wall)
	defer cancel()
	base := 0.0
	if l.Spend != nil {
		s, err := l.Spend.Snapshot(ctx)
		if err != nil {
			return out, fmt.Errorf("read spend ledger: %w", err)
		}
		base = s.ChargedUSD
	}
	capped := func() (string, error) {
		spent, err := l.spent(ctx, base)
		out.SpentUSD = spent
		switch {
		case err != nil:
			return "", err
		case spent >= l.Caps.USD:
			return CapUSD, nil
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return CapWall, nil
		case ctx.Err() != nil:
			return "", ctx.Err()
		}
		return "", nil
	}
	req := CompileRequest{Book: book}
	for n := 1; ; n++ {
		if n > l.Caps.Attempts {
			out.Status = CapAttempts
			return out, nil
		}
		if status, err := capped(); status != "" || err != nil {
			out.Status = status
			return out, err
		}
		a := Attempt{N: n, Started: l.now()}
		id := evidence.NewRunID(a.Started)
		req.OutDir = filepath.Join(workDir, book.Name, id)
		if err := l.Compiler.Compile(ctx, req); err != nil {
			if status, cerr := capped(); status != "" {
				out.Status = status
				return out, cerr
			}
			return out, fmt.Errorf("attempt %d: compile: %w", n, err)
		}
		loaded, err := bundle.Load(req.OutDir)
		if err != nil {
			return out, fmt.Errorf("attempt %d: compiled bundle is invalid: %w", n, err)
		}
		if status, err := capped(); status != "" || err != nil {
			out.Status = status
			return out, err
		}
		run, err := evidence.Open(evidenceRoot, book.Name, id)
		if err != nil {
			return out, err
		}
		a.RunID, a.Dir, a.Bundle = run.ID, run.Dir, req.OutDir
		before := l.ledger(ctx)
		report, runErr := l.Runner.Run(ctx, RunSpec{Bundle: loaded, Run: run, Attempt: n})
		if before != nil {
			if err := run.WriteJSON("spend.json", map[string]any{"before": before, "after": l.ledger(ctx)}); err != nil {
				run.Close()
				return out, err
			}
		}
		report.RunID, report.Dir = run.ID, run.Dir
		if runErr != nil && report.Error == "" {
			report.Error = runErr.Error()
		}
		a.Success = report.Success && runErr == nil
		if !a.Success {
			f, err := l.Classifier.Classify(ctx, report)
			if err != nil {
				run.Close()
				return out, fmt.Errorf("attempt %d: classify: %w", n, err)
			}
			a.Failure = &f
		}
		a.Finished = l.now()
		a.SpentUSD, _ = l.spent(ctx, base)
		if err := errors.Join(run.WriteJSON("run.json", struct {
			Attempt
			Book   string    `json:"task"`
			Report RunReport `json:"report"`
		}{a, book.Name, report}), run.Close()); err != nil {
			return out, err
		}
		out.Attempts = append(out.Attempts, a)
		switch {
		case a.Success:
			out.Status = Passed
			out.SpentUSD = a.SpentUSD
			return out, nil
		case a.Failure.Class == EngineGap:
			out.Status, out.Gap, out.SpentUSD = StoppedGap, a.Failure, a.SpentUSD
			return out, nil
		case a.Failure.Class != TaskBookFact && a.Failure.Class != Attachment:
			return out, fmt.Errorf("attempt %d: unknown failure class %q", n, a.Failure.Class)
		}
		if n == l.Caps.Attempts {
			out.Status = CapAttempts
			return out, nil
		}
		if status, err := capped(); status != "" || err != nil {
			out.Status = status
			return out, err
		}
		repair, err := l.Repairer.Repair(ctx, *a.Failure, req)
		if err != nil {
			if status, cerr := capped(); status != "" {
				out.Status = status
				return out, cerr
			}
			return out, fmt.Errorf("attempt %d: repair: %w", n, err)
		}
		if repair.Class != a.Failure.Class {
			return out, fmt.Errorf("attempt %d: repair for %s answered %s", n, a.Failure.Class, repair.Class)
		}
		out.Attempts[len(out.Attempts)-1].Repair = &repair
		if err := run.WriteJSON("repair.json", repair); err != nil {
			return out, err
		}
		previous := loaded.Bundle
		req.Previous, req.Repair = &previous, &repair
		if repair.TaskBook != "" {
			req.Book.Text = repair.TaskBook
		}
	}
}
