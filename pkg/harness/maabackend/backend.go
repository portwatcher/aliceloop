// Package maabackend is the build harness's live backend on MaaFramework:
// a maaext.Workbench for capture, input, recognitions on stored frames and
// entry runs, so every observation the model makes goes through the engine
// the recipe will run on.
package maabackend

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Backend implements harness.Backend. Every operation runs on its own
// goroutine and is abandoned when its context ends or its bound passes
// (native.go).
type Backend struct {
	Runtime maaext.Runtime
	// NewController returns the controller of the window whose title
	// contains title: a custom one (an AliceLoop driver behind
	// maaext.DriverController) or one of Maa's own.
	NewController func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error)
	// ConnectTimeout and CallTimeout bound one operation; zero uses
	// DefaultConnectTimeout and DefaultCallTimeout, a negative value waits
	// for the context alone.
	ConnectTimeout, CallTimeout time.Duration
	// Clock is the time the recipe's components read; nil is the wall
	// clock (maaext.WorkbenchOptions.Clock).
	Clock func() time.Time

	mu sync.Mutex
	op *inflight

	w      *maaext.Workbench
	loaded *recipe.Loaded
}

var _ harness.Backend = (*Backend)(nil)

// Connect finds the window, opens the workbench and captures once, within
// ConnectTimeout. The controller keeps ctx, the cook's, for its life.
func (b *Backend) Connect(ctx context.Context, title string) (harness.Window, error) {
	if b.NewController == nil {
		return harness.Window{}, errors.New("backend has no controller factory")
	}
	return native(ctx, b, fmt.Sprintf("connecting to %q", title), b.connectTimeout(), func() (harness.Window, error) {
		return b.connect(ctx, title)
	})
}

func (b *Backend) connect(ctx context.Context, title string) (harness.Window, error) {
	if b.w != nil {
		b.w.Close()
		b.w = nil
	}
	custom, ctrl, err := b.NewController(ctx, title)
	if err != nil {
		return harness.Window{}, err
	}
	w, err := maaext.OpenWorkbench(maaext.WorkbenchOptions{Runtime: b.Runtime, Controller: ctrl, Custom: custom, Clock: b.Clock})
	if err != nil {
		return harness.Window{}, err
	}
	b.w = w
	if b.loaded != nil {
		if err := b.load(); err != nil {
			return harness.Window{}, err
		}
	}
	img, err := w.Capture()
	if err != nil {
		return harness.Window{}, err
	}
	return harness.Window{Title: title, Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}, nil
}

func (b *Backend) live() error {
	if b.w == nil {
		return harness.ErrNotConnected
	}
	return nil
}

func (b *Backend) Capture(ctx context.Context) (image.Image, error) {
	return native(ctx, b, "capture", b.callTimeout(), func() (image.Image, error) {
		if err := b.live(); err != nil {
			return nil, err
		}
		return b.w.Capture()
	})
}

func (b *Backend) Click(ctx context.Context, x, y int) error {
	return nativeErr(ctx, b, "click", b.callTimeout(), func() error {
		if err := b.live(); err != nil {
			return err
		}
		return b.w.Click(x, y)
	})
}

func (b *Backend) Key(ctx context.Context, key string) error {
	code, err := win32.KeyCode(key)
	if err != nil {
		return err
	}
	return nativeErr(ctx, b, "key "+key, b.callTimeout(), func() error {
		if err := b.live(); err != nil {
			return err
		}
		return b.w.Key(code)
	})
}

// KeyHold's bound adds the hold itself.
func (b *Backend) KeyHold(ctx context.Context, key string, ms int) error {
	code, err := win32.KeyCode(key)
	if err != nil {
		return err
	}
	hold := time.Duration(ms) * time.Millisecond
	limit := b.callTimeout()
	if limit > 0 {
		limit += hold
	}
	return nativeErr(ctx, b, "key_hold "+key, limit, func() error {
		if err := b.live(); err != nil {
			return err
		}
		return b.w.HoldKey(code, hold)
	})
}

// Drag's bound adds the drag itself.
func (b *Backend) Drag(ctx context.Context, x1, y1, x2, y2, ms int) error {
	limit := b.callTimeout()
	if limit > 0 {
		limit += time.Duration(ms) * time.Millisecond
	}
	return nativeErr(ctx, b, "drag", limit, func() error {
		if err := b.live(); err != nil {
			return err
		}
		return b.w.Drag(x1, y1, x2, y2, ms)
	})
}

func (b *Backend) Scroll(ctx context.Context, x, y, notches int) error {
	return nativeErr(ctx, b, "scroll", b.callTimeout(), func() error {
		if err := b.live(); err != nil {
			return err
		}
		return b.w.Scroll(ctx, x, y, notches)
	})
}

func (b *Backend) Reload(ctx context.Context, dir string) error {
	l, err := recipe.Load(dir)
	if err != nil {
		return err
	}
	l.SetAndroid(l.Game.Platform == recipe.PlatformAndroid)
	return nativeErr(ctx, b, "loading the recipe", b.callTimeout(), func() error {
		b.loaded = l
		if b.w == nil {
			return nil
		}
		return b.load()
	})
}

func (b *Backend) load() error {
	return b.w.Load(b.loaded.Dir, b.loaded.Catalog(), b.loaded, b.loaded.ClientSize)
}

func hits(results []*maa.RecognitionResult) []harness.Hit {
	var out []harness.Hit
	for _, r := range results {
		if r == nil {
			continue
		}
		var h harness.Hit
		if v, ok := r.AsOCR(); ok {
			h = harness.Hit{Box: box(v.Box), Text: v.Text, Score: v.Score}
		} else if v, ok := r.AsTemplateMatch(); ok {
			h = harness.Hit{Box: box(v.Box), Score: v.Score}
		} else if v, ok := r.AsColorMatch(); ok {
			h = harness.Hit{Box: box(v.Box), Count: v.Count}
		} else if v, ok := r.AsFeatureMatch(); ok {
			h = harness.Hit{Box: box(v.Box), Count: v.Count}
		} else if v, ok := r.AsNeuralNetworkClassify(); ok {
			h = harness.Hit{Box: box(v.Box), Text: v.Label, Score: v.Score}
		} else {
			continue
		}
		out = append(out, h)
	}
	return out
}

func box(r maa.Rect) [4]int { return [4]int{r.X(), r.Y(), r.Width(), r.Height()} }

func (b *Backend) Recognize(ctx context.Context, img image.Image, r recipe.Recognition) (harness.Recognized, error) {
	res, err := native(ctx, b, "recognition", b.callTimeout(), func() (maaext.ProbeResult, error) {
		if err := b.live(); err != nil {
			return maaext.ProbeResult{}, err
		}
		return b.w.Recognize(recipe.MaaRecognition(r), img)
	})
	if err != nil {
		return harness.Recognized{}, err
	}
	out := harness.Recognized{Hit: res.Hit, Hits: hits(res.Filtered)}
	// An OCR without expected reports every text it read.
	if r.Type == recipe.OCR && (r.OCR == nil || len(r.OCR.Expected) == 0) {
		out.Hits = hits(res.All)
		out.Hit = len(out.Hits) > 0
	}
	if out.Hit && len(out.Hits) == 0 {
		out.Hits = []harness.Hit{{Box: box(res.Box)}}
	}
	return out, nil
}

func (b *Backend) MatchFeatures(ctx context.Context, template, scene image.Image, detector string, count int) ([]nav.FeatureHit, error) {
	return native(ctx, b, "feature match", b.callTimeout(), func() ([]nav.FeatureHit, error) {
		if err := b.live(); err != nil {
			return nil, err
		}
		return b.w.MatchFeatures(template, scene, detector, count)
	})
}

func (b *Backend) TestNodes(ctx context.Context, img image.Image, names []string) ([]harness.NodeResult, error) {
	return native(ctx, b, "test_node", b.callTimeout(), func() ([]harness.NodeResult, error) {
		return b.testNodes(img, names, (*maaext.Workbench).RecognizeNodes)
	})
}

// TestDispatch tests a dispatch node's candidates on img in their order,
// as a run tries them: the candidates after the first hit are tested too
// but feed no reading into AliceCompare's previous windows
// (maaext.Workbench.RecognizeDispatch). A rehearsal decides frames so.
func (b *Backend) TestDispatch(ctx context.Context, img image.Image, names []string) ([]harness.NodeResult, error) {
	return native(ctx, b, "test_dispatch", b.callTimeout(), func() ([]harness.NodeResult, error) {
		return b.testNodes(img, names, (*maaext.Workbench).RecognizeDispatch)
	})
}

func (b *Backend) testNodes(img image.Image, names []string, recognize func(*maaext.Workbench, []string, image.Image) ([]maaext.ProbeResult, error)) ([]harness.NodeResult, error) {
	if err := b.live(); err != nil {
		return nil, err
	}
	if b.loaded == nil {
		return nil, errors.New("no recipe is loaded")
	}
	results, err := recognize(b.w, names, img)
	if err != nil {
		return nil, err
	}
	idx := map[string]recipe.Node{}
	for _, n := range b.loaded.Nodes {
		idx[n.Name] = n
	}
	out := make([]harness.NodeResult, len(names))
	for i, name := range names {
		r := results[i]
		out[i] = harness.NodeResult{Node: name, Hit: r.Hit, Hits: hits(r.Filtered)}
		if r.Hit && len(out[i].Hits) == 0 {
			out[i].Hits = []harness.Hit{{Box: box(r.Box)}}
		}
		if idx[name].Recognition.Type == node.Screen {
			got, err := b.w.Classify(img)
			if err != nil {
				out[i].Error = err.Error()
			}
			out[i].Screen = got.Screen
		}
	}
	return out, nil
}

// UpdateState updates the loaded recipe's state from img and returns the
// update's record and every field after it; ok is false without a state
// declaration (maaext.Workbench.UpdateState).
func (b *Backend) UpdateState(ctx context.Context, img image.Image) (state.Frame, map[string]state.FieldView, bool, error) {
	type out struct {
		fr   state.Frame
		snap map[string]state.FieldView
		ok   bool
	}
	got, err := native(ctx, b, "update_state", b.callTimeout(), func() (out, error) {
		if err := b.live(); err != nil {
			return out{}, err
		}
		fr, snap, ok, err := b.w.UpdateState(img)
		return out{fr, snap, ok}, err
	})
	return got.fr, got.snap, got.ok, err
}

func (b *Backend) Classify(ctx context.Context, img image.Image) (string, error) {
	return native(ctx, b, "classify", b.callTimeout(), func() (string, error) {
		if err := b.live(); err != nil {
			return "", err
		}
		got, err := b.w.Classify(img)
		return got.Screen, err
	})
}

// RunEntry is bounded by ctx alone (run_entry's timeout_s): the run stops
// its task when ctx ends, and the backend stops waiting when that stop
// does not return either.
func (b *Backend) RunEntry(ctx context.Context, entry string, stopOnBlocker bool, run *evidence.Run) (harness.EntryRun, error) {
	return native(ctx, b, "run_entry "+entry, -1, func() (harness.EntryRun, error) {
		return b.runEntry(ctx, entry, stopOnBlocker, run)
	})
}

func (b *Backend) runEntry(ctx context.Context, entry string, stopOnBlocker bool, run *evidence.Run) (harness.EntryRun, error) {
	if err := b.live(); err != nil {
		return harness.EntryRun{}, err
	}
	task, err := b.w.RunEntry(ctx, entry, stopOnBlocker, run)
	out := harness.EntryRun{Success: err == nil && task.Success, Status: task.Status}
	if err != nil {
		out.Error = err.Error()
	}
	for _, n := range task.Nodes {
		out.Nodes = append(out.Nodes, harness.EntryNode{Name: n.Name, Hit: n.Hit, Action: n.Action, ActionOK: n.ActionOK})
	}
	if e, ok := agent.LastFailure(run.Dir); ok && !out.Success {
		out.FailedNode, out.FailedKind, out.FailedText = e.Node, e.Kind, e.Error
	}
	if !out.Success && out.Error == "" {
		out.Error = fmt.Sprintf("task ended with status %s", task.Status)
	}
	return out, nil
}

// Close releases the workbench. While an abandoned operation is still in
// native code it returns at once with an error saying so, and the
// workbench is released when that operation returns (never, when it never
// does); later operations are refused until then.
func (b *Backend) Close() error {
	b.mu.Lock()
	prev := b.op
	op := &inflight{what: "closing", since: time.Now(), done: make(chan struct{})}
	if prev.running() {
		op.what = "closing after " + prev.what
	}
	b.op = op
	b.mu.Unlock()
	if !prev.running() {
		defer close(op.done)
		return b.close()
	}
	go func() {
		defer close(op.done)
		<-prev.done
		b.close()
	}()
	return fmt.Errorf("%s is still in native code (abandoned %s ago): the workbench is released when it returns", prev.what, time.Since(prev.since).Round(time.Second))
}

func (b *Backend) close() error {
	if b.w == nil {
		return nil
	}
	err := b.w.Close()
	b.w = nil
	return err
}
