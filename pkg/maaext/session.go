package maaext

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/evidence"
)

// SessionOptions configures one tasker. Exactly one of Controller (a
// controller Maa ships, such as NewAdbController or NewWin32Controller) or
// Custom (an AliceLoop driver behind DriverController) is required.
type SessionOptions struct {
	Runtime Runtime
	// Resources are Maa resource directories (pipeline/, image/, model/),
	// such as a recipe directory, loaded after the runtime's OCR model
	// directory, in order.
	Resources  []string
	Controller *maa.Controller
	Custom     maa.CustomController
	// KeepDriver leaves the driver behind Custom connected when the session
	// closes, for a caller that shares it between sessions and closes it
	// itself. By default the session owns it.
	KeepDriver bool
	Components *Components
	Recorder   evidence.Recorder
	// ClientSize is the recipe's client area (Recipe.ClientSize): Maa
	// scales every capture to its short side and maps clicks back, and the
	// first capture must come out at that size, so a window of another
	// aspect ratio is refused before any node runs. Empty uses raw pixels.
	ClientSize []int
}

// Session is a loaded resource, a connected controller and a tasker.
type Session struct {
	res        *maa.Resource
	ctrl       *maa.Controller
	driver     *DriverController // closed with ctrl; nil when not this session's
	tasker     *maa.Tasker
	components *Components
	logDir     string
	saveDraw   bool

	mu       sync.Mutex
	recorder evidence.Recorder
}

// Open loads Maa, the recipes and the components, then connects. Nothing is
// registered when the runtime cannot load.
func Open(opts SessionOptions) (_ *Session, err error) {
	if (opts.Controller == nil) == (opts.Custom == nil) {
		return nil, errors.New("session needs exactly one controller")
	}
	if err := opts.Runtime.Load(); err != nil {
		return nil, err
	}
	s := &Session{components: opts.Components, recorder: opts.Recorder, logDir: opts.Runtime.LogDir, saveDraw: opts.Runtime.SaveDraw}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	if s.res, err = maa.NewResource(); err != nil {
		return nil, err
	}
	resources := opts.Resources
	if ocr := opts.Runtime.Resource(); ocr != "" {
		resources = append([]string{ocr}, resources...)
	}
	for _, dir := range resources {
		job, err := s.res.PostBundle(dir)
		if err != nil {
			return nil, fmt.Errorf("load resource %s: %w", dir, err)
		}
		if !job.Wait().Success() {
			return nil, fmt.Errorf("load resource %s failed (see maa.log)", dir)
		}
	}
	if s.components != nil {
		if s.components.Recorder == nil {
			s.components.Recorder = opts.Recorder
		}
		if err = s.components.Register(s.res); err != nil {
			return nil, err
		}
	}
	s.ctrl = opts.Controller
	if opts.Custom != nil {
		if s.ctrl, err = maa.NewCustomController(opts.Custom); err != nil {
			return nil, err
		}
		if dc, ok := opts.Custom.(*DriverController); ok && !opts.KeepDriver {
			s.driver = dc
		}
	}
	screenshot := maa.WithScreenshotUseRawSize(true)
	if len(opts.ClientSize) == 2 {
		screenshot = maa.WithScreenshotTargetShortSide(int32(min(opts.ClientSize[0], opts.ClientSize[1])))
	}
	if err = s.ctrl.SetScreenshot(screenshot); err != nil {
		return nil, err
	}
	job, err := s.ctrl.PostConnect()
	if err != nil {
		return nil, err
	}
	if !job.Wait().Success() {
		return nil, errors.New("controller connection failed")
	}
	if len(opts.ClientSize) == 2 {
		if err = s.checkClientSize(opts.ClientSize[0], opts.ClientSize[1]); err != nil {
			return nil, err
		}
	}
	if s.tasker, err = maa.NewTasker(); err != nil {
		return nil, err
	}
	if err = s.tasker.BindResource(s.res); err != nil {
		return nil, err
	}
	if err = s.tasker.BindController(s.ctrl); err != nil {
		return nil, err
	}
	if !s.tasker.Initialized() {
		return nil, errors.New("tasker is not initialized")
	}
	s.observe()
	return s, nil
}

// checkClientSize captures once and refuses a window whose captures,
// scaled to the recipe's short side, do not come out at the recipe's client
// size: another aspect ratio, which no scaling maps onto the recipe's pixels.
func (s *Session) checkClientSize(w, h int) error {
	job, err := s.ctrl.PostScreencap()
	if err != nil {
		return err
	}
	if !job.Wait().Success() {
		return fmt.Errorf("first capture failed: %v", job.Error())
	}
	img, err := s.ctrl.CacheImage()
	if err != nil {
		return err
	}
	got := img.Bounds().Size()
	if abs(got.X-w) > 2 || abs(got.Y-h) > 2 {
		return fmt.Errorf("captures come out at %dx%d but the recipe's client size is %dx%d: the window has another aspect ratio", got.X, got.Y, w, h)
	}
	return nil
}

// observe forwards Maa's node lifecycle to the evidence log.
func (s *Session) observe() {
	rec := func(kind, name string, status maa.EventStatus, detail any) {
		if status == maa.EventStatusStarting {
			return
		}
		s.mu.Lock()
		r := s.recorder
		s.mu.Unlock()
		if r == nil {
			return
		}
		r.Record(evidence.Event{At: time.Now(), Kind: kind, Node: name, OK: status == maa.EventStatusSucceeded, Detail: detail})
	}
	s.tasker.OnNodeRecognitionInContext(func(_ *maa.Context, st maa.EventStatus, d maa.NodeRecognitionDetail) {
		rec("maa.recognition", d.Name, st, d)
	})
	s.tasker.OnNodeActionInContext(func(_ *maa.Context, st maa.EventStatus, d maa.NodeActionDetail) {
		rec("maa.action", d.Name, st, d)
	})
	s.tasker.OnNodeNextListInContext(func(_ *maa.Context, st maa.EventStatus, d maa.NodeNextListDetail) {
		rec("maa.next", d.Name, st, d)
	})
}

// SetRecorder directs the evidence of the next Run to rec: AliceLoop's
// events and frames, Maa's node lifecycle, and Maa's log under logDir
// (process-global, so it moves with the recorder; empty leaves it). It is
// refused while a task runs.
func (s *Session) SetRecorder(rec evidence.Recorder, logDir string) error {
	if s.tasker != nil && s.tasker.Running() {
		return errors.New("a task is running")
	}
	s.mu.Lock()
	s.recorder = rec
	s.mu.Unlock()
	if s.components != nil {
		s.components.setRecorder(rec)
	}
	if logDir != "" {
		if err := (Runtime{LogDir: logDir, SaveDraw: s.saveDraw}).applyLogging(); err != nil {
			return err
		}
		s.logDir = logDir
	}
	return nil
}

// NodeRecord is one executed node of a task, as task.json stores it.
type NodeRecord struct {
	Name         string   `json:"name"`
	Algorithm    string   `json:"algorithm,omitempty"`
	Hit          bool     `json:"hit"`
	Box          maa.Rect `json:"box"`
	Recognition  string   `json:"recognition_detail,omitempty"`
	Action       string   `json:"action,omitempty"`
	ActionOK     bool     `json:"action_ok"`
	ActionDetail string   `json:"action_detail,omitempty"`
	RunCompleted bool     `json:"run_completed"`
}

// TaskRecord is the outcome of one Run.
type TaskRecord struct {
	Entry   string       `json:"entry"`
	Success bool         `json:"success"`
	Status  string       `json:"status"`
	Nodes   []NodeRecord `json:"nodes"`
}

// Run executes entry until its pipeline ends. Canceling ctx posts a stop
// and waits for the tasker to finish; Maa releases keys still held by
// auto_up actions.
func (s *Session) Run(ctx context.Context, entry string) (TaskRecord, error) {
	return s.runTask(ctx, entry, nil)
}

// runTask is Run with a pipeline override for that task (nil for none).
func (s *Session) runTask(ctx context.Context, entry string, override any) (TaskRecord, error) {
	out := TaskRecord{Entry: entry}
	if s.components != nil {
		s.components.Ctx = ctx
	}
	var overrides []any
	if override != nil {
		overrides = append(overrides, override)
	}
	job, err := s.tasker.PostTask(entry, overrides...)
	if err != nil {
		return out, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if stop, err := s.tasker.PostStop(); err == nil {
				stop.Wait()
			}
		case <-done:
		}
	}()
	job.Wait()
	close(done)
	// After a stop the tasker can report Running for a moment longer than
	// the job (2026-10-29 03:21: the next entry's SetRecorder was refused
	// with "a task is running" right after a timed-out entry); wait for it
	// to settle, bounded.
	for deadline := time.Now().Add(5 * time.Second); s.tasker.Running() && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	out.Success, out.Status = job.Success(), job.Status().String()
	if detail, err := job.GetDetail(); err == nil && detail != nil {
		for _, ref := range detail.Nodes {
			nd, err := ref.GetDetail()
			if err != nil || nd == nil {
				continue
			}
			r := NodeRecord{Name: nd.Name, RunCompleted: nd.RunCompleted}
			if nd.Recognition != nil {
				r.Algorithm, r.Hit, r.Box, r.Recognition = nd.Recognition.Algorithm, nd.Recognition.Hit, nd.Recognition.Box, nd.Recognition.DetailJson
			}
			if nd.Action != nil {
				r.Action, r.ActionOK, r.ActionDetail = nd.Action.Action, nd.Action.Success, nd.Action.DetailJson
			}
			out.Nodes = append(out.Nodes, r)
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !out.Success {
		return out, fmt.Errorf("task %s ended with status %s", entry, out.Status)
	}
	return out, nil
}

// Close releases the tasker, controller and resource, each once Maa's
// in-flight work on it has ended (destroyWhenIdle), and the driver the
// session owns.
func (s *Session) Close() error {
	var errs []error
	if s.tasker != nil {
		if s.tasker.Running() {
			if stop, err := s.tasker.PostStop(); err == nil {
				stop.Wait()
			}
		}
		errs = append(errs, destroyWhenIdle("tasker", s.tasker.Destroy, closeGrace))
	}
	if s.ctrl != nil {
		errs = append(errs, closeController(s.ctrl.Destroy, s.driver))
	}
	if s.res != nil {
		errs = append(errs, destroyWhenIdle("resource", s.res.Destroy, closeGrace))
	}
	if s.logDir != "" {
		// Maa's log directory is process-global and its file stays open;
		// move it off the run directory so that run's evidence is complete.
		errs = append(errs, releaseLogDir())
	}
	return errors.Join(errs...)
}
