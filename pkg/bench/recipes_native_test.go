package bench

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestPatrolRecipeLeavesPickupMargin(t *testing.T) {
	rt, face := nativeBenchPrerequisites(t)
	world, err := sim.NewPatrolWorld(sim.Perturbations{}, 1, face)
	if err != nil {
		t.Fatal(err)
	}
	// The first pickup is (24, 0, 0). The actual distance is just over
	// four units, while the rounded HUD reports a distance just under four.
	// A recipe acting on that rounded boundary would press F too early.
	world.Position = nav.Point{X: 20.06, Y: 0.74}
	world.ObstacleTick = 0
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := writePatrol(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	run, err := evidence.Open(t.TempDir(), "pickup_margin", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	runner := maaext.Runner{Runtime: rt, NewController: func(ctx context.Context) (maa.CustomController, *maa.Controller, error) {
		return &maaext.DriverController{Driver: world, Ctx: ctx}, nil, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := runner.Run(ctx, agent.RunSpec{Recipe: loaded, Run: run})
	if err != nil || !report.Success || !world.Reached() {
		t.Fatalf("pickup result %+v, engine %+v, error %v", world.Record(), report, err)
	}
}
