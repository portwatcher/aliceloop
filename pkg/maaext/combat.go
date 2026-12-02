package maaext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/combat"
	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// combatStep is a fight's state about twice a second, kept as evidence.
type combatStep struct {
	Elapsed  float64         `json:"elapsed_s"`
	Features combat.Features `json:"features"`
	Checks   combat.Checks   `json:"checks"`
	Status   combat.Status   `json:"status"`
	Presses  map[string]int  `json:"presses,omitempty"`
}

type combatDetail struct {
	Result combat.Result `json:"result"`
}

// combat is AliceCombat: the fight runs pkg/combat's loop on the session's
// driver (LiveInput, frames of the recipe's client size) while the
// pipeline waits, reading the recipe's Far, Unwanted, Close, Danger and
// Target nodes on a frame a few times a second and its Exit nodes on every
// frame.
func (c *Components) combat(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	defer c.noteAction(arg.CurrentTaskName)
	var byBlock struct {
		Fight *fight.Params `json:"fight"`
	}
	if json.Unmarshal([]byte(arg.CustomActionParam), &byBlock) == nil && byBlock.Fight != nil {
		return c.fightAction(ctx, arg, *byBlock.Fight)
	}
	var p node.CombatParams
	err := decode(arg.CustomActionParam, &p)
	if err == nil {
		if c.Calibration != nil {
			if changed := p.Calibrate(*c.Calibration); len(changed) > 0 {
				c.record(node.Combat+".calibration", arg.CurrentTaskName, true, map[string]any{"game": c.Calibration.Game, "changed": changed}, nil, nil)
			}
		}
		err = p.Validate()
	}
	io := &maaLeg{ctx: ctx, android: c.Android}
	var f *combat.Fighter
	if err == nil {
		f, err = combat.New(p.Spec, p.Params())
	}
	if err != nil {
		c.record(node.Combat, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	rctx, cancel := context.WithTimeout(c.context(), time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	live, err := c.liveFor(io)
	if err != nil {
		c.record(node.Combat, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	if !live.Foreground() {
		if err := live.Move(rctx, 0, 0); err != nil {
			c.record(node.Combat, arg.CurrentTaskName, false, nil, err, nil)
			return false
		}
	}
	c.fight.start()
	defer c.fight.stop()
	start := time.Now()
	var mu sync.Mutex // last and presses, between the two loops
	var last combat.Status
	var lastStep, lastFrame time.Time
	presses := map[string]int{}
	opts := combat.RunOptions{
		Serial:       live.Serial(),
		CheckEveryMS: p.CheckEveryMS,
		Check: func(_ context.Context, img image.Image) (combat.Checks, error) {
			var ch combat.Checks
			var err error
			if ch.Far, err = io.hits(img, p.Far); err != nil {
				return ch, err
			}
			if ch.Unwanted, err = io.hits(img, p.Unwanted); err != nil {
				return ch, err
			}
			if ch.Close, err = io.hits(img, p.Close); err != nil {
				return ch, err
			}
			if ch.Danger, err = io.hits(img, p.Danger); err != nil {
				return ch, err
			}
			if ch.Forbidden, err = io.hits(img, p.Forbid); err != nil {
				return ch, err
			}
			if ch.Hit, err = io.hits(img, p.Hit); err != nil {
				return ch, err
			}
			if p.Target != "" {
				ch.TargetRead = true
				if ch.Target, err = io.hits(img, p.Target); err != nil {
					return ch, err
				}
			}
			return ch, nil
		},
		Exit: func(_ context.Context, img image.Image) (bool, error) {
			for _, n := range p.Exit {
				if hit, err := io.hits(img, n); err != nil || hit {
					return hit, err
				}
			}
			return false, nil
		},
		OnTick: func(_ time.Time, d combat.Decision) {
			mu.Lock()
			defer mu.Unlock()
			last = d.Status
			if d.Press != "" {
				presses[d.Press]++
			}
		},
		OnFrame: func(img image.Image, ft combat.Features, ch combat.Checks, at time.Time) {
			io.lastFrame = img
			if at.Sub(lastStep) < 500*time.Millisecond {
				return
			}
			lastStep = at
			mu.Lock()
			step := combatStep{Elapsed: at.Sub(start).Seconds(), Features: ft, Checks: ch, Status: last, Presses: presses}
			presses = map[string]int{}
			mu.Unlock()
			// a frame a second with the steps: a boss's attacks are what
			// the next fight should dodge
			var frame image.Image
			if at.Sub(lastFrame) >= time.Second {
				frame, lastFrame = img, at
			}
			c.record(node.Combat+".step", arg.CurrentTaskName, true, step, nil, frame)
		},
	}
	res, err := combat.Run(rctx, f, combatLive{live}, opts)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s: no end to the fight within %d ms", node.Combat, p.TimeoutMS)
	}
	c.record(node.Combat, arg.CurrentTaskName, err == nil, combatDetail{Result: res}, err, io.lastFrame)
	return err == nil
}

// hits says whether the recipe node's recognition hits on img ("" never).
func (l *maaLeg) hits(img image.Image, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	d, err := l.ctx.RunRecognition(name, img)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return d != nil && d.Hit, nil
}

// combatLive is the session's driver as pkg/combat's IO (Foreground included).
type combatLive struct{ LiveInput }
