package maaext

import (
	"errors"
	"image"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// stateSnapshotEvery is how often the evidence gets every field's value
// beside the per-frame changes, so a timeline can start anywhere.
const stateSnapshotEvery = time.Second

// stateEvidence remembers what the evidence already has: the last frame
// recorded and when the last full snapshot was written.
type stateEvidence struct {
	sync.Mutex
	key      uint64
	recorded bool
	snapshot time.Time
}

type stateDetail struct {
	Result string            `json:"result"`
	Fields map[string]string `json:"fields,omitempty"`
	Error  string            `json:"error,omitempty"`
}

// UpdateState updates the run's state from img, read through ctx, and
// records the frame in the evidence; a skill's own capture loop calls it
// with its frames so the state goes on while the pipeline waits. Without a
// state declaration it does nothing.
func (c *Components) UpdateState(ctx *maa.Context, img image.Image) (state.Frame, bool) {
	if c.State == nil || img == nil {
		return state.Frame{}, false
	}
	now := c.now()
	fr := c.State.Update(now, frameKey(img), frameObserver{ctx, img})
	c.recordState(fr, now)
	return fr, true
}

func (c *Components) recordState(fr state.Frame, now time.Time) {
	ev := &c.stateEv
	ev.Lock()
	defer ev.Unlock()
	if ev.recorded && ev.key == fr.Key {
		return
	}
	ev.key, ev.recorded = fr.Key, true
	if len(fr.Readings) > 0 || len(fr.Changes) > 0 || len(fr.Rejected) > 0 {
		c.record("state.frame", "", true, fr, nil, nil)
	}
	if now.Sub(ev.snapshot) >= stateSnapshotEvery {
		ev.snapshot = now
		c.record("state.snapshot", "", true, c.State.Snapshot(now), nil, nil)
	}
}

// noteAction tells the state that the node acted (agent.action and the
// effect the state block expects of it); called when an action of
// AliceLoop's ends, whatever its outcome.
func (c *Components) noteAction(name string) {
	if c.State == nil || name == "" {
		return
	}
	c.State.RecordAction(name, c.now())
}

// stateRecognition is AliceState: it updates the state from the frame
// being judged, then hits when its condition is True. While a rehearsal
// tests the candidates after the first hit (peeking), the frame does not
// update the state: a run would not have read it there.
func (c *Components) stateRecognition(ctx *maa.Context, arg *maa.CustomRecognitionArg) (*maa.CustomRecognitionResult, bool) {
	var p state.Params
	if err := decode(arg.CustomRecognitionParam, &p); err != nil {
		c.record(node.State, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(stateDetail{Error: err.Error()})
	}
	if c.State == nil {
		err := errors.New("the recipe declares no state")
		c.record(node.State, arg.CurrentTaskName, false, nil, err, nil)
		return missResult(stateDetail{Error: err.Error()})
	}
	if !c.peeking.Load() {
		c.UpdateState(ctx, arg.Img)
	}
	now := c.now()
	got := c.State.Eval(p.When, now)
	snap := c.State.Snapshot(now)
	detail := stateDetail{Result: got.String(), Fields: map[string]string{}}
	for _, name := range p.When.Fields() {
		fv := snap[name]
		v := fv.Value
		if !fv.Known {
			v = "unknown"
			if fv.Value != "" {
				v = "stale " + fv.Value
			}
		}
		detail.Fields[name] = v
	}
	c.record(node.State, arg.CurrentTaskName, got == state.True, detail, nil, nil)
	if got != state.True {
		return missResult(detail)
	}
	return hitResult(fullBox(arg.Img), detail)
}
