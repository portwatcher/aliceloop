package loop

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type stalledMapDriver struct {
	*sim.MapWorld
	ignore string
	keys   []string
	holds  int
}

func (d *stalledMapDriver) KeyTap(ctx context.Context, key string) error {
	d.keys = append(d.keys, key)
	if key == d.ignore {
		return ctx.Err()
	}
	return d.MapWorld.KeyTap(ctx, key)
}

func (d *stalledMapDriver) KeyHold(ctx context.Context, key string, ms int) error {
	d.holds++
	return d.MapWorld.KeyHold(ctx, key, ms)
}

func TestMapWaitNavigationStopsBeforeMovingWhenMapStalls(t *testing.T) {
	for _, ignore := range []string{"M", "ESC"} {
		t.Run(ignore, func(t *testing.T) {
			r := MapWalkRecipe()
			r.Navigation.Map.Open = []recipe.Step{keyTap("M")}
			r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
			w, templates := NewMapWalkWorld()
			d := &stalledMapDriver{MapWorld: w, ignore: ignore}
			var engine *Engine
			result, events, err := runScenario(context.Background(), io.Discard, "stalled map", r, d, 2, func(e *Engine) {
				engine = e
				e.Realtime = true
				e.Templates = templates
			}, nil)
			want := "M"
			if ignore == "ESC" {
				want = "M,ESC"
			}
			if !errors.Is(err, ErrConditionNoProgress) || result.Completed || result.Recoveries != 0 || strings.Join(d.keys, ",") != want || d.holds != 0 || engine.inInterrupt {
				t.Fatalf("result=%+v err=%v keys=%v holds=%d interrupt=%t", result, err, d.keys, d.holds, engine.inInterrupt)
			}
			proofs := 0
			for _, event := range events {
				if strings.Contains(event.Message, "wait stopped without progress") {
					proofs++
					if !strings.Contains(event.Message, "after 3 unchanged observations") || event.State == nil {
						t.Fatalf("missing third-frame evidence: %+v", event)
					}
				}
			}
			if proofs != 1 {
				t.Fatalf("progress evidence count %d", proofs)
			}
		})
	}
}
