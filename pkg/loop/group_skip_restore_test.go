package loop

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestGroupSkipDamagedProofFailsBeforeControllerConnect(t *testing.T) {
	for _, mode := range []string{"missing", "unknown", "from", "iteration", "count", "position", "false-proof", "absent-reading", "extra-reading", "numeric-baseline"} {
		t.Run(mode, func(t *testing.T) {
			d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
			d.items = "6"
			e := &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 5}
			if _, err := e.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
			p, err := recipe.LoadProgress(path)
			if err != nil {
				t.Fatal(err)
			}
			proof := p.GroupEntries["verify"]
			switch mode {
			case "missing":
				delete(p.GroupEntries, "verify")
			case "unknown":
				p.GroupEntries["unknown"] = proof
			case "from":
				proof.From = "consume"
			case "iteration":
				proof.Iteration = 2
			case "count":
				p.RepeatIterations["verify"] = 2
			case "position":
				p.StageIndex = 1
			case "false-proof":
				proof.Readings["items"] = "4"
			case "absent-reading":
				proof.Readings["items"] = ""
			case "extra-reading":
				proof.Readings["other"] = "7"
			case "numeric-baseline":
				p.NumericSnapshots = map[string]recipe.NumericSnapshot{"before": {Iteration: 1, Values: map[string]string{"owned": "10", "cost": "2.5", "count": "2", "items": "4"}}}
			}
			if mode != "missing" {
				p.GroupEntries["verify"] = proof
			}
			if err := recipe.SaveProgress(path, p); err != nil {
				t.Fatal(err)
			}
			d.connects = 0
			e = &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 5}
			res, err := e.Run(context.Background())
			if err == nil || res.Completed || d.connects != 0 || d.inputs != 0 {
				t.Fatalf("res=%+v err=%v connects=%d inputs=%d", res, err, d.connects, d.inputs)
			}
		})
	}
}
