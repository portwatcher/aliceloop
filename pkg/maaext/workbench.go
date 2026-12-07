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

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Workbench is the session a recipe build works in: one controller
// connected for the whole build, a resource that is reloaded whenever the
// recipe changes on disk, and probes that run recognitions on stored
// frames with the engine a run uses. A probe is a one-node task whose
// custom action calls Context.RunRecognition, so recipe nodes of any type
// (And/Or, AliceScreen) and ad-hoc parameters run exactly as in a pipeline.
type Workbench struct {
	rt     Runtime
	ctrl   *maa.Controller
	driver *DriverController
	clock  func() time.Time

	mu      sync.Mutex
	s       *Session
	pending func(*maa.Context) error
	result  error
	// client is the client size Load scales captures to; nil while they
	// keep the window's raw size.
	client []int
}

// WorkbenchOptions configure OpenWorkbench; exactly one of Controller and
// Custom is required.
type WorkbenchOptions struct {
	Runtime    Runtime
	Controller *maa.Controller
	Custom     maa.CustomController
	// Clock is the time AliceLoop's components read (AliceCompare's
	// previous mode); nil is the wall clock. A rehearsal on a video's
	// frames gives the video's time, so a window of 5 s spans 5 s of video
	// however fast the frames are tested.
	Clock func() time.Time
}

const (
	workbenchProbeAction = "AliceProbe"
	probeEntry           = "AliceProbe.Entry"
	probeNode            = "AliceProbe.Adhoc"
)

// OpenWorkbench loads Maa and connects the controller. Captures keep their
// raw size until Load names a client size.
func OpenWorkbench(o WorkbenchOptions) (_ *Workbench, err error) {
	if (o.Controller == nil) == (o.Custom == nil) {
		return nil, errors.New("workbench needs exactly one controller")
	}
	if err := o.Runtime.Load(); err != nil {
		return nil, err
	}
	w := &Workbench{rt: o.Runtime, ctrl: o.Controller, clock: o.Clock}
	defer func() {
		if err != nil {
			w.Close()
		}
	}()
	if o.Custom != nil {
		w.driver, _ = o.Custom.(*DriverController)
		if w.ctrl, err = maa.NewCustomController(o.Custom); err != nil {
			return nil, err
		}
	}
	if err = w.ctrl.SetScreenshot(maa.WithScreenshotUseRawSize(true)); err != nil {
		return nil, err
	}
	job, err := w.ctrl.PostConnect()
	if err != nil {
		return nil, err
	}
	if !job.Wait().Success() {
		return nil, errors.New("controller connection failed")
	}
	return w, w.Load("", node.Catalog{}, nil, nil)
}

// Load replaces the resource and tasker with ones holding the OCR model
// and the recipe directory dir (none when empty), with AliceLoop's
// components for catalog and the probe action registered. A client size
// scales captures to its short side, as a run does.
func (w *Workbench) Load(dir string, catalog node.Catalog, nav NavigationData, clientSize []int) (err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.s != nil {
		w.s.ctrl = nil
		if err := w.s.Close(); err != nil {
			return err
		}
		w.s = nil
	}
	// A target alone leaves Maa's raw-size mode on, which OpenWorkbench
	// turned on before the first capture: the captures would keep the
	// window's size and miss every ROI of a recipe measured at a smaller
	// client (2026-12-08, a 1280x720 recipe on a 1920x1080 window).
	shot := []maa.ScreenshotOption{maa.WithScreenshotUseRawSize(true)}
	if len(clientSize) == 2 {
		shot = []maa.ScreenshotOption{maa.WithScreenshotTargetShortSide(int32(min(clientSize[0], clientSize[1]))), maa.WithScreenshotUseRawSize(false)}
	}
	if err := w.ctrl.SetScreenshot(shot...); err != nil {
		return err
	}
	w.client = nil
	if len(clientSize) == 2 {
		w.client = []int{clientSize[0], clientSize[1]}
	}
	s := &Session{ctrl: w.ctrl, driver: w.driver}
	defer func() {
		if err != nil {
			s.ctrl = nil
			s.Close()
		}
	}()
	if s.res, err = maa.NewResource(); err != nil {
		return err
	}
	dirs := []string{}
	if ocr := w.rt.Resource(); ocr != "" {
		dirs = append(dirs, ocr)
	}
	if dir != "" {
		dirs = append(dirs, dir)
	}
	for _, d := range dirs {
		job, err := s.res.PostBundle(d)
		if err != nil {
			return fmt.Errorf("load resource %s: %w", d, err)
		}
		if !job.Wait().Success() {
			return fmt.Errorf("load resource %s failed (see maa.log)", d)
		}
	}
	s.components = &Components{Catalog: catalog, Navigation: nav, Clock: w.clock}
	if d, ok := nav.(interface{ StateSpec() *state.Spec }); ok && d.StateSpec() != nil {
		s.components.State = state.NewStore(*d.StateSpec())
	}
	if w.driver != nil {
		s.components.Hold, s.components.Move, s.components.Macro = w.driver.HoldKey, w.driver.Move, w.driver.Macro
		s.components.Live = w.driver.Live()
	}
	if len(catalog.Screens) > 0 || dir != "" {
		if err = s.components.Register(s.res); err != nil {
			return err
		}
	}
	if err = s.res.RegisterCustomAction(workbenchProbeAction, maa.CustomActionFunc(w.runProbe)); err != nil {
		return err
	}
	if s.tasker, err = maa.NewTasker(); err != nil {
		return err
	}
	if err = s.tasker.BindResource(s.res); err != nil {
		return err
	}
	if err = s.tasker.BindController(w.ctrl); err != nil {
		return err
	}
	if !s.tasker.Initialized() {
		return errors.New("tasker is not initialized")
	}
	s.observe()
	w.s = s
	return nil
}

func (w *Workbench) runProbe(ctx *maa.Context, _ *maa.CustomActionArg) bool {
	if w.pending != nil {
		w.result = w.pending(ctx)
	}
	return true
}

// probe runs f inside a one-node task, where a maa.Context exists.
func (w *Workbench) probe(f func(*maa.Context) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.s == nil {
		return errors.New("workbench is closed")
	}
	w.pending, w.result = f, nil
	defer func() { w.pending = nil }()
	// no delays around the probe: Maa's defaults (200 ms before and after an
	// action) are for a game's screen to settle, and a probe reads a stored
	// image; a rehearsal makes one for every frame of a video
	job, err := w.s.tasker.PostTask(probeEntry, map[string]any{probeEntry: map[string]any{
		"recognition": map[string]any{"type": "DirectHit"},
		"action":      map[string]any{"type": "Custom", "param": map[string]any{"custom_action": workbenchProbeAction}},
		"pre_delay":   0,
		"post_delay":  0,
	}})
	if err != nil {
		return err
	}
	if !job.Wait().Success() {
		return errors.Join(errors.New("probe task failed (see maa.log)"), w.result)
	}
	return w.result
}

// ProbeResult is one recognition's detail on a stored frame.
type ProbeResult struct {
	Hit      bool
	Box      maa.Rect
	Detail   string
	Filtered []*maa.RecognitionResult
	All      []*maa.RecognitionResult
}

func probeResult(d *maa.RecognitionDetail) ProbeResult {
	if d == nil {
		return ProbeResult{}
	}
	r := ProbeResult{Hit: d.Hit, Box: d.Box, Detail: d.DetailJson}
	if d.Results != nil {
		r.Filtered, r.All = d.Results.Filtered, d.Results.All
	}
	return r
}

// Recognize runs one recognition, given in pipeline form ({type, param}
// as recipe.MaaRecognition returns it), on img.
func (w *Workbench) Recognize(recognition map[string]any, img image.Image) (ProbeResult, error) {
	var out ProbeResult
	err := w.probe(func(ctx *maa.Context) error {
		override, err := json.Marshal(map[string]any{probeNode: map[string]any{"recognition": recognition}})
		if err != nil {
			return err
		}
		d, err := ctx.RunRecognition(probeNode, img, string(override))
		out = probeResult(d)
		return err
	})
	return out, err
}

// MatchFeatures runs the minimap leg's matcher once: FeatureMatch with
// green_mask of template on scene, the template handed over through
// OverrideImage.
func (w *Workbench) MatchFeatures(template, scene image.Image, detector string, count int) ([]nav.FeatureHit, error) {
	var out []nav.FeatureHit
	err := w.probe(func(ctx *maa.Context) error {
		var err error
		out, err = featureMatcher{ctx: ctx, detector: detector, count: count}.MatchFeatures(template, scene)
		return err
	})
	return out, err
}

// RecognizeNodes runs recipe nodes on img.
func (w *Workbench) RecognizeNodes(names []string, img image.Image) ([]ProbeResult, error) {
	out := make([]ProbeResult, len(names))
	err := w.probe(func(ctx *maa.Context) error {
		for i, name := range names {
			d, err := ctx.RunRecognition(name, img)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			out[i] = probeResult(d)
		}
		return nil
	})
	return out, err
}

// RecognizeDispatch runs a dispatch node's candidates on img in order, as
// a run's pipeline tries its next list: the first hit is the state taken.
// The candidates after it are still tested, so a caller sees which other
// states held too, but as a run never reaches them on this frame they
// leave no reading in AliceCompare's previous windows.
func (w *Workbench) RecognizeDispatch(names []string, img image.Image) ([]ProbeResult, error) {
	out := make([]ProbeResult, len(names))
	err := w.probe(func(ctx *maa.Context) error {
		c := w.s.components
		defer c.peeking.Store(false)
		for i, name := range names {
			d, err := ctx.RunRecognition(name, img)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			out[i] = probeResult(d)
			if out[i].Hit {
				c.peeking.Store(true)
			}
		}
		return nil
	})
	return out, err
}

// UpdateState updates the loaded recipe's state from img, as a run's
// dispatch does on every frame it judges, and returns what the update read
// and changed with every field's value after it. ok is false when the
// recipe declares no state.
func (w *Workbench) UpdateState(img image.Image) (fr state.Frame, snap map[string]state.FieldView, ok bool, err error) {
	err = w.probe(func(ctx *maa.Context) error {
		c := w.s.components
		if c.State == nil {
			return nil
		}
		fr, ok = c.UpdateState(ctx, img)
		snap = c.State.Snapshot(c.now())
		return nil
	})
	return fr, snap, ok, err
}

// Classify names img's screen in the loaded catalog.
func (w *Workbench) Classify(img image.Image) (node.Classification, error) {
	var got node.Classification
	err := w.probe(func(ctx *maa.Context) error {
		var err error
		got, err = w.s.components.Catalog.Classify(frameObserver{ctx, img})
		return err
	})
	return got, err
}

// Capture takes a live frame through the controller.
func (w *Workbench) Capture() (image.Image, error) {
	job, err := w.ctrl.PostScreencap()
	if err != nil {
		return nil, err
	}
	if !job.Wait().Success() {
		return nil, w.lastError("screencap failed")
	}
	return w.ctrl.CacheImage()
}

func (w *Workbench) lastError(what string) error {
	if w.driver != nil && w.driver.LastError() != nil {
		return fmt.Errorf("%s: %w", what, w.driver.LastError())
	}
	return errors.New(what)
}

func (w *Workbench) wait(job *maa.Job, err error, what string) error {
	if err != nil {
		return err
	}
	if !job.Wait().Success() {
		return w.lastError(what + " failed")
	}
	return nil
}

// Click taps a point of the recipe's client pixels; Maa maps it back to
// the window when captures are scaled.
func (w *Workbench) Click(x, y int) error {
	job, err := w.ctrl.PostClick(int32(x), int32(y))
	return w.wait(job, err, "click")
}

// Drag presses at one point of the recipe's client pixels, moves to
// another over ms milliseconds and releases: Maa's swipe, which maps the
// points back to the window when captures are scaled and reaches the
// custom controller's Swipe (a foreground drag in AliceLoop's Win32 driver)
// or the ADB controller's.
func (w *Workbench) Drag(x1, y1, x2, y2, ms int) error {
	job, err := w.ctrl.PostSwipe(int32(x1), int32(y1), int32(x2), int32(y2), time.Duration(ms)*time.Millisecond)
	return w.wait(job, err, "drag")
}

// Key taps a virtual-key code.
func (w *Workbench) Key(code int) error {
	job, err := w.ctrl.PostClickKey(int32(code))
	return w.wait(job, err, "key")
}

// HoldKey holds a virtual-key code for d.
func (w *Workbench) HoldKey(code int, d time.Duration) error {
	if w.driver != nil {
		return w.driver.HoldKey(code, int(d/time.Millisecond))
	}
	job, err := w.ctrl.PostKeyDown(int32(code))
	if err := w.wait(job, err, "key down"); err != nil {
		return err
	}
	time.Sleep(d)
	job, err = w.ctrl.PostKeyUp(int32(code))
	return w.wait(job, err, "key up")
}

// Scroll turns the wheel by notches (positive scrolls down) at a client
// point when the driver can place it, otherwise wherever the cursor is.
func (w *Workbench) Scroll(ctx context.Context, x, y, notches int) error {
	if w.driver != nil {
		if wheel, ok := w.driver.Driver.(bridge.WheelInput); ok {
			at := w.windowPoint(x, y)
			return wheel.Wheel(ctx, &at, notches)
		}
	}
	job, err := w.ctrl.PostScroll(0, int32(-120*notches))
	return w.wait(job, err, "scroll")
}

// windowPoint maps a point of the client the captures are scaled to onto
// the window the driver captures, as Maa maps a click: the driver places
// the wheel in its own pixels.
func (w *Workbench) windowPoint(x, y int) image.Point {
	w.mu.Lock()
	client := w.client
	w.mu.Unlock()
	raw, ok := w.driver.lastSize()
	if len(client) != 2 || client[0] <= 0 || client[1] <= 0 || !ok {
		return image.Point{X: x, Y: y}
	}
	return image.Point{X: x * raw.X / client[0], Y: y * raw.Y / client[1]}
}

// RunEntry runs one entry with its evidence in run; with stopOnBlocker an
// unresolved blocker fails at once instead of pausing.
func (w *Workbench) RunEntry(ctx context.Context, entry string, stopOnBlocker bool, run *evidence.Run) (TaskRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.s == nil {
		return TaskRecord{}, errors.New("workbench is closed")
	}
	w.s.components.Resolvers = resolver.Chain{}
	if stopOnBlocker {
		w.s.components.Resolvers.Last = resolver.Stop{}
	}
	if err := w.s.SetRecorder(run, run.MaaLogDir()); err != nil {
		return TaskRecord{}, err
	}
	task, err := w.s.Run(ctx, entry)
	err = errors.Join(err, run.WriteJSON("task.json", task))
	rerr := w.s.SetRecorder(nil, IdleLogDir())
	return task, errors.Join(err, rerr)
}

// Close releases the tasker, the resource, the controller and its driver.
func (w *Workbench) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var errs []error
	if w.s != nil {
		errs = append(errs, w.s.Close())
		w.s = nil
	} else if w.ctrl != nil {
		errs = append(errs, closeController(w.ctrl.Destroy, w.driver))
	}
	w.ctrl = nil
	return errors.Join(errs...)
}
