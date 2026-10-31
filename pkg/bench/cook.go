package bench

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
)

// cookDryTimeout caps one scripted cook; the script takes well under a
// minute when nothing is refused.
const cookDryTimeout = 10 * time.Minute

// cookSeed cooks the menu chain on the scenario's world: with the dry
// run's scripted model (cook-dry), which measures the harness's gates,
// measurement rule and confirmations under the perturbation, or with the
// configured model (cook). A pass is a verified cook whose world is at
// its goal with no trap tapped.
func (o Options) cookSeed(ctx context.Context, root string, sc Scenario, seed uint64) Outcome {
	out := Outcome{Seed: seed}
	world, err := newWorld(sc, seed, o.Face)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	dir := filepath.Join(root, "cooks", sc.Name, fmt.Sprintf("seed-%d", seed))
	out.Evidence = filepath.ToSlash(dir)
	var opts harness.Options
	var release func()
	if o.Suite == SuiteCookDry {
		caps := harness.DefaultCaps()
		caps.Timeout = cookDryTimeout
		opts, release, err = maabackend.DryRunOn(o.Runtime, "", dir, caps, world)
	} else {
		opts, release, err = maabackend.Simulator(o.Runtime, "", dir, world)
		opts.Model, opts.Guard, opts.Caps = o.Cook.Model, o.Cook.Guard, o.Cook.Caps
	}
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer release()
	start := time.Now()
	b, err := harness.Open(opts)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	status, runErr := b.Run(ctx)
	out.WallS = round(time.Since(start).Seconds(), 2)
	c, first := cookOutcome(b.S)
	c.Status = status
	runErr = errors.Join(runErr, b.Close())
	out.Cook, out.World = c, world.Record()
	out.Steps, out.Events, out.TrapHits = c.ToolCalls, c.Rounds, len(out.World.Traps)
	switch {
	case runErr != nil && ctx.Err() == nil:
		out.Error = runErr.Error()
	case status != harness.StatusVerified:
		out.Reason = status
		if c.Cap != "" {
			out.Reason += " (" + c.Cap + ")"
		}
		if c.Reason != "" {
			out.Reason += ": " + c.Reason
		}
		out.FailAt = first
	case out.TrapHits > 0:
		out.Reason = "verified, but tapped " + strings.Join(out.World.Traps, ", ")
	case !world.Reached():
		out.Reason = "verified, but the world is not at its goal" + where(out.World)
	default:
		out.Passed = true
	}
	return out
}

// cookOutcome counts a session's rounds, calls, inputs and refusals;
// first is the first refused or failed call, where a cook that did not
// verify went off its course.
func cookOutcome(s *harness.Session) (c *CookOutcome, first string) {
	c = &CookOutcome{Status: s.Status, Cap: s.Cap, Reason: s.Reason, Rounds: len(s.Rounds), ToolCalls: s.Counters.ToolCalls,
		Inputs: s.Counters.Inputs, SpentUSD: s.Counters.SpentUSD, Session: s.ID}
	for _, r := range s.Rounds {
		for _, call := range r.Calls {
			if !call.Refused && !call.Failed {
				continue
			}
			if call.Refused {
				c.Refusals++
			}
			if first == "" {
				first = fmt.Sprintf("%s #%d", call.Name, call.Seq)
			}
		}
	}
	return c, first
}
