package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

type fakeCompiler struct {
	calls    int
	repairs  []*Repair
	spendUSD float64
	meter    *fakeMeter
}

func (c *fakeCompiler) Compile(_ context.Context, req CompileRequest) error {
	c.calls++
	c.repairs = append(c.repairs, req.Repair)
	if c.meter != nil {
		c.meter.usd += c.spendUSD
	}
	return bundle.MenuChain().Write(req.OutDir)
}

type fakeRunner struct {
	reports []RunReport
	block   bool
	runs    int
}

func (r *fakeRunner) Run(ctx context.Context, spec RunSpec) (RunReport, error) {
	r.runs++
	if spec.Bundle == nil || spec.Run == nil || spec.Attempt != r.runs {
		return RunReport{}, errors.New("bad spec")
	}
	if r.block {
		<-ctx.Done()
		return RunReport{}, ctx.Err()
	}
	if r.runs > len(r.reports) {
		return r.reports[len(r.reports)-1], nil
	}
	return r.reports[r.runs-1], nil
}

type fakeRepairer struct{ calls int }

func (r *fakeRepairer) Repair(_ context.Context, f Failure, _ CompileRequest) (Repair, error) {
	r.calls++
	return Repair{Class: f.Class, Notes: "re-anchor the source page signature"}, nil
}

type fakeMeter struct{ usd float64 }

func (m *fakeMeter) Snapshot(context.Context) (spend.Snapshot, error) {
	return spend.Snapshot{ChargedUSD: m.usd, BudgetUSD: 18}, nil
}

func newLoop(t *testing.T, c Compiler, r Runner, rep Repairer, caps Caps) *Loop {
	dir := t.TempDir()
	return &Loop{Compiler: c, Runner: r, Classifier: RuleClassifier{}, Repairer: rep, Caps: caps,
		EvidenceRoot: filepath.Join(dir, "runs"), WorkDir: filepath.Join(dir, "bundles")}
}

var caps = Caps{USD: 1, Wall: time.Minute, Attempts: 3}

func TestLoopRepairsDataAndReruns(t *testing.T) {
	c, rep := &fakeCompiler{}, &fakeRepairer{}
	r := &fakeRunner{reports: []RunReport{
		{Error: "task Start ended with status failure", FailedNode: "Blocked", FailedKind: "AliceResolve", FailedText: "blocker unresolved: unknown_screen"},
		{Success: true},
	}}
	out, err := newLoop(t, c, r, rep, caps).Run(context.Background(), TaskBook{Name: "menu_chain", Text: "teleport"})
	if err != nil || out.Status != Passed || len(out.Attempts) != 2 || rep.calls != 1 {
		t.Fatalf("out %+v err %v repairs %d", out, err, rep.calls)
	}
	first := out.Attempts[0]
	if first.Failure.Class != Attachment || first.Repair == nil || c.repairs[1] == nil || c.repairs[1].Notes == "" {
		t.Fatalf("repair was not fed to the next compile: %+v %+v", first, c.repairs)
	}
	for _, f := range []string{"run.json", "repair.json", "events.jsonl"} {
		if _, err := os.Stat(filepath.Join(first.Dir, f)); err != nil {
			t.Errorf("first attempt lacks %s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(first.Bundle, bundle.ManifestFile)); err != nil {
		t.Errorf("bundle not kept: %v", err)
	}
}

func TestLoopStopsOnAnEngineGapWithoutRepair(t *testing.T) {
	rep := &fakeRepairer{}
	r := &fakeRunner{reports: []RunReport{{Error: "AliceNavigate localizer minimap: not implemented in this build", FailedNode: "Walk", FailedKind: "AliceNavigate"}}}
	out, err := newLoop(t, &fakeCompiler{}, r, rep, caps).Run(context.Background(), TaskBook{Name: "genshin_daily"})
	if err != nil || out.Status != StoppedGap || out.Gap == nil || out.Gap.Node != "Walk" || rep.calls != 0 {
		t.Fatalf("out %+v err %v repairs %d", out, err, rep.calls)
	}
}

func TestLoopCaps(t *testing.T) {
	failing := []RunReport{{Error: "failure", FailedNode: "Blocked", FailedKind: "AliceResolve", FailedText: "unresolved"}}
	out, err := newLoop(t, &fakeCompiler{}, &fakeRunner{reports: failing}, &fakeRepairer{}, caps).Run(context.Background(), TaskBook{Name: "t"})
	if err != nil || out.Status != CapAttempts || len(out.Attempts) != 3 {
		t.Fatalf("attempts: %+v %v", out, err)
	}
	meter := &fakeMeter{usd: 5}
	c := &fakeCompiler{meter: meter, spendUSD: 0.6}
	l := newLoop(t, c, &fakeRunner{reports: failing}, &fakeRepairer{}, caps)
	l.Spend = meter
	out, err = l.Run(context.Background(), TaskBook{Name: "t"})
	if err != nil || out.Status != CapUSD || c.calls != 2 || out.SpentUSD < 1 {
		t.Fatalf("usd: %+v %v compiles %d", out, err, c.calls)
	}
	if _, err := os.Stat(filepath.Join(out.Attempts[0].Dir, "spend.json")); err != nil {
		t.Fatalf("ledger evidence: %v", err)
	}
	wall := caps
	wall.Wall = 50 * time.Millisecond
	out, err = newLoop(t, &fakeCompiler{}, &fakeRunner{block: true}, &fakeRepairer{}, wall).Run(context.Background(), TaskBook{Name: "t"})
	if err != nil || out.Status != CapWall {
		t.Fatalf("wall: %+v %v", out, err)
	}
	if _, err := newLoop(t, &fakeCompiler{}, &fakeRunner{}, &fakeRepairer{}, Caps{USD: 1, Wall: time.Minute}).Run(context.Background(), TaskBook{Name: "t"}); err == nil {
		t.Fatal("a loop without an attempt cap ran")
	}
}
