package maaext

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// scriptedCompiler stands in for the model-backed compiler: its first
// bundle carries a wrong screen signature, and it applies the attachment
// repair it is given.
type scriptedCompiler struct{ calls int }

func (c *scriptedCompiler) Compile(_ context.Context, req agent.CompileRequest) error {
	c.calls++
	b := bundle.MenuChain()
	if req.Repair == nil {
		for i := range b.Nodes {
			if b.Nodes[i].Name == "Sig.Source" {
				b.Nodes[i].Recognition.OCR.Expected = []string{"罪祸之终末"}
			}
		}
	}
	return b.Write(req.OutDir)
}

type scriptedRepairer struct{ failures []agent.Failure }

func (r *scriptedRepairer) Repair(_ context.Context, f agent.Failure, _ agent.CompileRequest) (agent.Repair, error) {
	r.failures = append(r.failures, f)
	return agent.Repair{Class: f.Class, Notes: "the source page reads 罪祸的终末; fix the Sig.Source label"}, nil
}

// The whole outer loop against the simulator through Maa: run, evidence,
// rule classification, data repair, rerun. No model is called.
func TestAgentLoopRepairsAWrongSignatureThroughMaa(t *testing.T) {
	root := t.TempDir()
	rt := testRuntime(t, filepath.Join(root, "probe"))
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	runner := &Runner{Runtime: rt, Decider: &preferDecider{label: "角色"}, Resolvers: resolver.Chain{Last: resolver.Stop{}},
		NewController: func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
			return &DriverController{Driver: menu, Ctx: ctx}, nil, nil
		}}
	repairer := &scriptedRepairer{}
	compiler := &scriptedCompiler{}
	loop := &agent.Loop{Compiler: compiler, Runner: runner, Classifier: agent.RuleClassifier{}, Repairer: repairer,
		Caps: agent.Caps{USD: 0.01, Wall: 3 * time.Minute, Attempts: 3}, EvidenceRoot: filepath.Join(root, "runs"), WorkDir: filepath.Join(root, "bundles")}
	out, err := loop.Run(context.Background(), agent.TaskBook{Name: "menu_chain", Text: "Teleport to the recommended artifact domain; never buy resin."})
	visits, _ := menu.Visits()
	if err != nil || out.Status != agent.Passed || len(out.Attempts) != 2 || compiler.calls != 2 {
		t.Fatalf("outcome %+v err %v visits %v", out, err, visits)
	}
	first := out.Attempts[0].Failure
	if first == nil || first.Class != agent.Attachment || first.Node != "Blocked" || len(repairer.failures) != 1 {
		t.Fatalf("first failure %+v", first)
	}
	if visits[len(visits)-1] != "teleported" {
		t.Fatalf("visits %v", visits)
	}
	t.Logf("attempt 1: %s at %s (%s); attempt 2 passed from page %q; visits %v", first.Class, first.Node, first.Summary, visits[len(visits)-2], visits)
}
