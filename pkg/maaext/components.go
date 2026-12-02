package maaext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/sight"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Components are the dependencies of AliceLoop's custom nodes for one
// session. Register adds them to a loaded Maa resource; nothing is
// registered before the native library is loaded.
type Components struct {
	Catalog node.Catalog
	// Decider ranks two or more eligible AliceDecide candidates; nil makes
	// that case a recognition miss with an error in the evidence.
	Decider decider.Decider
	Store   *node.Store
	// Resolvers is the blocker chain AliceResolve runs. A nil Last uses the
	// default pause, which observes through the task's controller.
	Resolvers resolver.Chain
	// Recoveries are the recipe's recovery nodes, offered to the chain with
	// every blocker (resolver.Blocker.Recoveries).
	Recoveries []resolver.Recovery
	// resolving is set while AliceResolve runs the chain, so a blocker a
	// recovery sub-task raises is marked nested.
	resolving atomic.Bool
	// Android says the controller codes keys as Android key codes (the
	// recipe's platform); otherwise as Win32 virtual keys. The computer-use
	// resolver's key names are translated with it.
	Android bool
	// Notify receives pause notices besides the evidence log (the console
	// event stream, a push notification hook).
	Notify resolver.Notifier
	// Hold presses one key code for ms milliseconds and releases it
	// (AliceRequire hold_ms); nil uses Maa's LongPressKey.
	Hold func(code, ms int) error
	// Move sends one relative mouse movement (AliceRequire move) and Macro
	// one timed key sequence (AliceRequire macro) through the same driver;
	// nil sends them through Maa's controller and actions. An observed
	// macro (watch, repeat, until, aim) uses all three hooks when the
	// session has them, and otherwise the task controller's own key and
	// move posts.
	Move  func(dx, dy int) error
	Macro func(ctx context.Context, steps []node.MacroStep) error
	// Live is the driver's direct input for AliceNavigate's follow
	// steering; nil sends it through Maa's controller.
	Live LiveInput
	// Navigation supplies AliceNavigate's per-game data; nil refuses legs.
	Navigation NavigationData
	// Map3D serves map3d legs (3D route maps); nil refuses them.
	Map3D *map3d.Pool
	// Sight serves a combat block's sight (the detector of the enemies'
	// plates); nil refuses a block that has one.
	Sight *sight.Pool
	// Calibration is this machine's calibration of the game's controls
	// (pkg/calib): its values take the place of the recipe's in every
	// AliceNavigate and AliceCombat. nil leaves the recipe's.
	Calibration *calib.Profile
	// Recorder receives the events and frames; setRecorder swaps it between
	// the runs of a sequence.
	Recorder evidence.Recorder
	recMu    sync.RWMutex
	Clock    func() time.Time
	// trend keeps AliceCompare's past readings for its previous mode;
	// while peeking is set it is read without recording (RecognizeDispatch).
	trend   node.Trend
	peeking atomic.Bool
	// fight is set while AliceCombat runs: its state checks update only
	// the fields they judge.
	fight fightFields
	// Ctx bounds model calls, navigation legs and resolver waits; Maa's
	// callbacks carry no context. Session sets it to the run's context.
	Ctx context.Context

	probes probeSlot

	// State is the run's estimated state (pkg/state), nil when the recipe
	// declares none; stateEv keeps its evidence to one record a frame.
	State   *state.Store
	stateEv stateEvidence
	// Fight is the recipe's combat block (pkg/fight), nil when it has none;
	// FightClient is the client size its marker's boxes are measured in.
	Fight       *fight.Spec
	FightClient []int

	screenMemo struct {
		sync.Mutex
		key uint64
		got node.Classification
		ok  bool
		// last is the previous AliceScreen classification, for evidence.
		last string
		seen bool
	}
}

func (c *Components) context() context.Context {
	if c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

// Register adds every AliceLoop component to res.
func (c *Components) Register(res *maa.Resource) error {
	if c.Store == nil {
		c.Store = &node.Store{}
	}
	if len(c.Catalog.Screens) > 0 {
		if err := c.Catalog.Validate(); err != nil {
			return err
		}
	}
	recognitions := map[string]maa.CustomRecognitionFunc{node.Screen: c.screen, node.Compare: c.compare, node.Decide: c.decide, node.Heading: c.heading, node.Bearing: c.bearing, node.Absent: c.absent, node.State: c.stateRecognition}
	actions := map[string]maa.CustomActionFunc{node.Require: c.require, node.Snapshot: c.snapshot, node.VerifyDelta: c.verifyDelta, node.Navigate: c.navigate, node.Combat: c.combat, node.Resolve: c.resolve, probeAction: c.probe}
	for name, f := range recognitions {
		if err := res.RegisterCustomRecognition(name, f); err != nil {
			return fmt.Errorf("register %s: %w", name, err)
		}
	}
	for name, f := range actions {
		if err := res.RegisterCustomAction(name, f); err != nil {
			return fmt.Errorf("register %s: %w", name, err)
		}
	}
	return nil
}

func (c *Components) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Components) record(kind, nodeName string, ok bool, detail any, err error, frame image.Image) {
	rec := c.recorder()
	if rec == nil {
		return
	}
	e := evidence.Event{At: c.now(), Kind: kind, Node: nodeName, OK: ok, Detail: detail}
	if err != nil {
		e.Error = err.Error()
	}
	if frame != nil {
		if path, ferr := rec.SaveFrame(kind+"-"+nodeName, frame); ferr == nil {
			e.Frame = path
		} else if e.Error == "" {
			e.Error = "frame not saved: " + ferr.Error()
		}
	}
	rec.Record(e)
}

func (c *Components) recorder() evidence.Recorder {
	c.recMu.RLock()
	defer c.recMu.RUnlock()
	return c.Recorder
}

func (c *Components) setRecorder(rec evidence.Recorder) {
	c.recMu.Lock()
	defer c.recMu.Unlock()
	c.Recorder = rec
}

// decode rejects unknown fields, so a misspelled guard cannot silently
// weaken a check.
func decode(raw string, v any) error {
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("invalid parameters: %w", err)
	}
	return nil
}

// frameObserver runs recipe recognition nodes on one image.
type frameObserver struct {
	ctx *maa.Context
	img image.Image
}

func (f frameObserver) Observe(name string) (node.Observation, error) {
	d, err := f.ctx.RunRecognition(name, f.img)
	if err != nil {
		return node.Observation{}, err
	}
	return observation(d), nil
}

// observation keeps the filtered results: for OCR those matching expected,
// with their text; for other algorithms their boxes; for an Or its first
// branch that hit (orBranchBoxes), so an OCR branch keeps its text; for an
// And the combined box. A color match also carries its matched pixel
// count, hit or not.
func observation(d *maa.RecognitionDetail) node.Observation {
	if d == nil {
		return node.Observation{}
	}
	if !d.Hit {
		return node.Observation{Count: colorCount(d)}
	}
	obs := node.Observation{Hit: true, Count: colorCount(d)}
	if d.Results != nil {
		for _, r := range d.Results.Filtered {
			if b, ok := resultBox(r); ok {
				obs.Boxes = append(obs.Boxes, b)
			}
		}
	}
	if len(obs.Boxes) == 0 && d.Algorithm == string(maa.RecognitionTypeOr) {
		obs.Boxes, _ = orBranchBoxes(d.DetailJson)
	}
	if len(obs.Boxes) == 0 {
		obs.Boxes = []node.Box{rectBox(d.Box, "")}
	}
	return obs
}

// colorCount sums the matched pixels of a color match's results, all of
// them, so a count below the node's threshold still reads.
func colorCount(d *maa.RecognitionDetail) int {
	if d.Results == nil {
		return 0
	}
	n := 0
	for _, r := range d.Results.All {
		if v, ok := r.AsColorMatch(); ok {
			n += v.Count
		}
	}
	return n
}

func resultBox(r *maa.RecognitionResult) (node.Box, bool) {
	if v, ok := r.AsOCR(); ok {
		return rectBox(v.Box, v.Text), true
	}
	if v, ok := r.AsTemplateMatch(); ok {
		return rectBox(v.Box, ""), true
	}
	if v, ok := r.AsFeatureMatch(); ok {
		return rectBox(v.Box, ""), true
	}
	if v, ok := r.AsColorMatch(); ok {
		return rectBox(v.Box, ""), true
	}
	if v, ok := r.AsNeuralNetworkDetect(); ok {
		return rectBox(v.Box, v.Label), true
	}
	if v, ok := r.AsNeuralNetworkClassify(); ok {
		return rectBox(v.Box, v.Label), true
	}
	if v, ok := r.AsCustom(); ok {
		return rectBox(v.Box, customText(v.Detail)), true
	}
	return node.Box{}, false
}

// customText is the "text" a custom recognition put in its detail (an
// AliceHeading degree), so a reading of kind text or number can use it.
func customText(detail string) string {
	var d struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(detail), &d) != nil {
		return ""
	}
	return d.Text
}

func rectBox(r maa.Rect, text string) node.Box {
	return node.Box{X: r[0], Y: r[1], W: r[2], H: r[3], Text: text}
}

// freshFrame captures a new screenshot through the tasker's controller.
// Actions run after pre_delay, so the frame Maa recognized is already old.
func freshFrame(ctx *maa.Context) (image.Image, error) {
	t := ctx.GetTasker()
	if t == nil {
		return nil, errors.New("no tasker in context")
	}
	ctrl := t.GetController()
	if ctrl == nil {
		return nil, errors.New("no controller bound")
	}
	job, err := ctrl.PostScreencap()
	if err != nil {
		return nil, err
	}
	if !job.Wait().Success() {
		return nil, fmt.Errorf("screencap failed: %v", job.Error())
	}
	return ctrl.CacheImage()
}

// hitResult reports a custom recognition hit with its evidence as detail.
func hitResult(box node.Box, detail any) (*maa.CustomRecognitionResult, bool) {
	b, err := json.Marshal(detail)
	if err != nil {
		b = []byte(`{}`)
	}
	return &maa.CustomRecognitionResult{Box: maa.Rect{box.X, box.Y, box.W, box.H}, Detail: string(b)}, true
}

func fullBox(img image.Image) node.Box {
	if img == nil {
		return node.Box{}
	}
	r := img.Bounds()
	return node.Box{X: r.Min.X, Y: r.Min.Y, W: r.Dx(), H: r.Dy()}
}
