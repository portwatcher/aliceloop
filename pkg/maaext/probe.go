package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// The probe is how a run judges a frame between entries without sending
// input: a one-node task, defined only in the task's pipeline override,
// whose custom action captures a fresh frame and runs recipe recognition
// nodes on it through Context.RunRecognition, as AliceScreen does. Recipes
// never name the action; recipe.Validate knows only the AliceLoop types.
const (
	probeAction = "AliceLoopProbe"
	probeTask   = "AliceLoop.Probe"
	blockerTask = "AliceLoop.Blocker"
)

type probeParams struct {
	Nodes    []ProbeNode `json:"nodes,omitempty"`
	Classify bool        `json:"classify,omitempty"`
}

// ProbeNode is a recognition node to judge and its pipeline inverse:
// Context.RunRecognition ignores a node's inverse (MaaFramework v5.14.3,
// TestProbeJudgesAFrameWithoutInput), so the probe applies it.
type ProbeNode struct {
	Name    string `json:"name"`
	Inverse bool   `json:"inverse,omitempty"`
}

// Probe is what one fresh frame showed: whether each named recognition node
// hit and, when asked, the screen catalog's classification.
type Probe struct {
	Hits    map[string]bool `json:"hits,omitempty"`
	Screen  string          `json:"screen,omitempty"`
	Matched []string        `json:"matched,omitempty"`
}

type probeSlot struct {
	sync.Mutex
	got Probe
	err error
	set bool
	// last is the previous recorded result: a frame is saved only when
	// the result changes (a start check polls a loading screen for minutes).
	last string
}

// probe is the AliceLoopProbe action. The frame is saved as evidence of the
// decision the run takes on it, unless the previous probe saw the same.
func (c *Components) probe(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p probeParams
	var out Probe
	var img image.Image
	err := decode(arg.CustomActionParam, &p)
	if err == nil {
		img, err = freshFrame(ctx)
	}
	if err == nil && len(p.Nodes) > 0 {
		out.Hits = make(map[string]bool, len(p.Nodes))
		for _, n := range p.Nodes {
			obs, oerr := (frameObserver{ctx, img}).Observe(n.Name)
			if oerr != nil {
				err = fmt.Errorf("%s: %w", n.Name, oerr)
				break
			}
			out.Hits[n.Name] = obs.Hit != n.Inverse
		}
	}
	if err == nil && p.Classify {
		var got node.Classification
		if got, err = c.classify(ctx, img); err == nil {
			out.Screen, out.Matched = got.Screen, got.Matched
		}
	}
	key := fmt.Sprintf("%v %+v %v", p, out, err)
	c.probes.Lock()
	c.probes.got, c.probes.err, c.probes.set = out, err, true
	if key == c.probes.last {
		img = nil
	}
	c.probes.last = key
	c.probes.Unlock()
	c.record("probe", arg.CurrentTaskName, err == nil, out, err, img)
	return err == nil
}

// Probe runs the recognition nodes, and with classify the screen catalog,
// on one fresh frame. It sends no input.
func (s *Session) Probe(ctx context.Context, nodes []ProbeNode, classify bool) (Probe, error) {
	if s.components == nil {
		return Probe{}, errors.New("session has no AliceLoop components")
	}
	if classify && len(s.components.Catalog.Screens) == 0 {
		return Probe{}, errors.New("the recipe has no screen catalog")
	}
	c := s.components
	c.probes.Lock()
	c.probes.set = false
	c.probes.Unlock()
	_, runErr := s.runTask(ctx, probeTask, oneNode(probeTask, probeAction, probeParams{Nodes: nodes, Classify: classify}))
	c.probes.Lock()
	got, err, set := c.probes.got, c.probes.err, c.probes.set
	c.probes.Unlock()
	switch {
	case set && err != nil:
		return got, err
	case !set && runErr == nil:
		return got, errors.New("probe did not run")
	case !set:
		return got, runErr
	}
	return got, nil
}

// Block hands a blocker the run found itself (not a pipeline node) to the
// session's resolver chain through AliceResolve, so it is notified and
// waited on or stopped exactly as a recipe's own blockers are. nil means a
// resolver resolved it.
func (s *Session) Block(ctx context.Context, kind, reason string) error {
	p := node.ResolveParams{Kind: kind, Reason: reason}
	if err := p.Validate(); err != nil {
		return err
	}
	if _, err := s.runTask(ctx, blockerTask, oneNode(blockerTask, node.Resolve, p)); err != nil {
		return fmt.Errorf("%s: %s", kind, reason)
	}
	return nil
}

// oneNode is a pipeline override defining a single DirectHit node whose
// action is the custom action named, with no delays and no next list.
func oneNode(task, action string, param any) map[string]any {
	return map[string]any{task: map[string]any{
		"recognition": map[string]any{"type": "DirectHit"},
		"action":      map[string]any{"type": "Custom", "param": map[string]any{"custom_action": action, "custom_action_param": param}},
		"pre_delay":   0, "post_delay": 0, "rate_limit": 0,
	}}
}
