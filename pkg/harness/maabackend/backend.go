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
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Backend implements harness.Backend.
type Backend struct {
	Runtime maaext.Runtime
	// NewController returns the controller of the window whose title
	// contains title: a custom one (an AliceLoop driver behind
	// maaext.DriverController) or one of Maa's own.
	NewController func(ctx context.Context, title string) (maa.CustomController, *maa.Controller, error)

	w      *maaext.Workbench
	loaded *recipe.Loaded
}

var _ harness.Backend = (*Backend)(nil)

func (b *Backend) Connect(ctx context.Context, title string) (harness.Window, error) {
	if b.NewController == nil {
		return harness.Window{}, errors.New("backend has no controller factory")
	}
	if b.w != nil {
		b.w.Close()
		b.w = nil
	}
	custom, ctrl, err := b.NewController(ctx, title)
	if err != nil {
		return harness.Window{}, err
	}
	w, err := maaext.OpenWorkbench(maaext.WorkbenchOptions{Runtime: b.Runtime, Controller: ctrl, Custom: custom})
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

func (b *Backend) Capture(context.Context) (image.Image, error) {
	if err := b.live(); err != nil {
		return nil, err
	}
	return b.w.Capture()
}

func (b *Backend) Click(_ context.Context, x, y int) error {
	if err := b.live(); err != nil {
		return err
	}
	return b.w.Click(x, y)
}

func (b *Backend) Key(_ context.Context, key string) error {
	if err := b.live(); err != nil {
		return err
	}
	code, err := win32.KeyCode(key)
	if err != nil {
		return err
	}
	return b.w.Key(code)
}

func (b *Backend) KeyHold(_ context.Context, key string, ms int) error {
	if err := b.live(); err != nil {
		return err
	}
	code, err := win32.KeyCode(key)
	if err != nil {
		return err
	}
	return b.w.HoldKey(code, time.Duration(ms)*time.Millisecond)
}

func (b *Backend) Scroll(ctx context.Context, x, y, notches int) error {
	if err := b.live(); err != nil {
		return err
	}
	return b.w.Scroll(ctx, x, y, notches)
}

func (b *Backend) Reload(_ context.Context, dir string) error {
	l, err := recipe.Load(dir)
	if err != nil {
		return err
	}
	l.SetAndroid(l.Game.Platform == recipe.PlatformAndroid)
	b.loaded = l
	if b.w == nil {
		return nil
	}
	return b.load()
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
		} else {
			continue
		}
		out = append(out, h)
	}
	return out
}

func box(r maa.Rect) [4]int { return [4]int{r.X(), r.Y(), r.Width(), r.Height()} }

func (b *Backend) Recognize(_ context.Context, img image.Image, r recipe.Recognition) (harness.Recognized, error) {
	if err := b.live(); err != nil {
		return harness.Recognized{}, err
	}
	res, err := b.w.Recognize(recipe.MaaRecognition(r), img)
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

func (b *Backend) TestNodes(_ context.Context, img image.Image, names []string) ([]harness.NodeResult, error) {
	if err := b.live(); err != nil {
		return nil, err
	}
	if b.loaded == nil {
		return nil, errors.New("no recipe is loaded")
	}
	results, err := b.w.RecognizeNodes(names, img)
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

func (b *Backend) Classify(_ context.Context, img image.Image) (string, error) {
	if err := b.live(); err != nil {
		return "", err
	}
	got, err := b.w.Classify(img)
	return got.Screen, err
}

func (b *Backend) RunEntry(ctx context.Context, entry string, stopOnBlocker bool, run *evidence.Run) (harness.EntryRun, error) {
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

func (b *Backend) Close() error {
	if b.w == nil {
		return nil
	}
	err := b.w.Close()
	b.w = nil
	return err
}
