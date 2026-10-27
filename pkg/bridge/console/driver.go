// Package console reuses an already connected local AliceLoop console through
// its public API. The console must be reserved for this driver while connected.
package console

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Driver executes one bounded ordered task for each primitive. It deliberately
// does not implement KeyToggle: the console releases keys at every run boundary
// and cannot publish fresh frames during a continuous held input.
// Target must exactly match the retained console's original target, including
// reference dimensions, or the console will reconnect to a different target.
type Driver struct {
	URL    string
	Target recipe.Target
	OCR    bridge.OCRRecognizer
	Client *http.Client
	// OnLog forwards remote failure diagnostics to the caller's evidence log.
	OnLog func(string)

	opMu   sync.Mutex
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	client *http.Client
	base   string
	size   image.Point
}

type status struct {
	Running  bool `json:"running"`
	ReadOnly bool `json:"read_only"`
	Latest   struct {
		Time    time.Time `json:"time"`
		Kind    string    `json:"kind"`
		Message string    `json:"message"`
		State   struct {
			LastAction string `json:"last_action"`
		} `json:"state"`
	} `json:"latest"`
}

func (d *Driver) Name() string { return "local console controller" }

func (d *Driver) Connect(ctx context.Context) error {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("controller URL must be a plain HTTP loopback origin")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("controller URL must use a loopback IP address")
	}
	d.base = strings.TrimSuffix(d.URL, "/")
	d.client = &http.Client{Timeout: 10 * time.Second}
	if d.Client != nil {
		copy := *d.Client
		d.client = &copy
	}
	d.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var current status
	if err := d.json(ctx, http.MethodGet, "/api/status", nil, &current); err != nil {
		return err
	}
	if current.ReadOnly || current.Running {
		return fmt.Errorf("controller console must be idle and writable")
	}
	if o, ok := d.OCR.(interface{ Connect(context.Context) error }); ok {
		if err := o.Connect(ctx); err != nil {
			return err
		}
	}
	d.mu.Lock()
	if d.cancel != nil {
		d.cancel()
	}
	d.ctx, d.cancel = context.WithCancel(ctx)
	d.mu.Unlock()
	return nil
}

// WaitConnected runs one capture bounded only by ctx. The console connects
// its target on the first run it executes, and an elevated target waits for
// the owner's permission prompt there. Primitives are bounded to seconds, so
// a first capture through them is cancelled while the prompt is still up and
// the retry starts another prompt; callers wait here once, before the first
// primitive. A console that is already connected answers with one frame.
func (d *Driver) WaitConnected(ctx context.Context) error {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.mu.Lock()
	connected := d.cancel != nil
	d.mu.Unlock()
	if !connected {
		return fmt.Errorf("console controller is not connected")
	}
	_, _, err := d.run(ctx, recipe.Step{Action: "wait", DurationMS: 1, Timing: "exact"})
	return err
}

func (d *Driver) Close() error {
	d.mu.Lock()
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.mu.Unlock()
	d.opMu.Lock()
	defer d.opMu.Unlock()
	// The remote console owns the retained controller. Closing this adapter
	// joins its last operation but never disconnects that shared controller.
	if o, ok := d.OCR.(interface{ Close() error }); ok {
		return o.Close()
	}
	return nil
}

func (d *Driver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if d.OCR == nil {
		return "", nil, fmt.Errorf("console controller requires a local OCR recognizer")
	}
	return d.OCR.RecognizeROI(ctx, img, rect, kind)
}

func (d *Driver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	return d.execute(ctx, recipe.Step{Action: "wait", DurationMS: 1}, false)
}
func (d *Driver) Tap(ctx context.Context, x, y int) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "tap", X: x, Y: y}, true)
	return err
}
func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "swipe", X1: x1, Y1: y1, X2: x2, Y2: y2, DurationMS: ms}, true)
	return err
}
func (d *Driver) KeyTap(ctx context.Context, key string) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "key_tap", Key: key}, false)
	return err
}
func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "key_hold", Key: key, DurationMS: ms}, false)
	return err
}
func (d *Driver) MouseMoveRel(ctx context.Context, dx, dy int) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "mouse_move_rel", DX: dx, DY: dy, DurationMS: 1}, false)
	return err
}
func (d *Driver) Wheel(ctx context.Context, at *image.Point, notches int) error {
	step := recipe.Step{Action: "wheel", DY: notches}
	if at != nil {
		step.X, step.Y = at.X, at.Y
	}
	_, _, err := d.execute(ctx, step, at != nil)
	return err
}
func (d *Driver) InputText(ctx context.Context, text string) error {
	_, _, err := d.execute(ctx, recipe.Step{Action: "text", Text: text}, false)
	return err
}

func (d *Driver) execute(ctx context.Context, step recipe.Step, capturedPixels bool) (image.Image, []byte, error) {
	if err := step.Validate(); err != nil {
		return nil, nil, err
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.mu.Lock()
	lifetime, connected := d.ctx, d.cancel != nil
	d.mu.Unlock()
	if !connected {
		return nil, nil, fmt.Errorf("console controller is not connected")
	}
	ctx, cancel := context.WithTimeout(ctx, primitiveTimeout(step))
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	if capturedPixels && d.size.X == 0 {
		if _, _, err := d.run(ctx, recipe.Step{Action: "wait", DurationMS: 1, Timing: "exact"}); err != nil {
			return nil, nil, err
		}
	}
	if capturedPixels {
		x := func(v int) int {
			if d.Target.ScreenWidth > 0 {
				return int(math.Round(float64(v*d.Target.ScreenWidth) / float64(d.size.X)))
			}
			return v
		}
		y := func(v int) int {
			if d.Target.ScreenHeight > 0 {
				return int(math.Round(float64(v*d.Target.ScreenHeight) / float64(d.size.Y)))
			}
			return v
		}
		step.X, step.Y = x(step.X), y(step.Y)
		step.X1, step.Y1, step.X2, step.Y2 = x(step.X1), y(step.Y1), x(step.X2), y(step.Y2)
	}
	step.Timing = "exact"
	return d.run(ctx, step)
}

func (d *Driver) run(ctx context.Context, step recipe.Step) (_ image.Image, _ []byte, err error) {
	return d.runSteps(ctx, []recipe.Step{step}, 0)
}

// runSteps posts one run. A positive budget makes it a timed batch: the
// console's own tick timestamp must follow within the budget and the run
// must finish within it after that tick.
func (d *Driver) runSteps(ctx context.Context, steps []recipe.Step, budget time.Duration) (_ image.Image, _ []byte, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer func() { err = batchContextError(ctx, err) }()
	var before status
	if err = d.json(ctx, http.MethodGet, "/api/status", nil, &before); err != nil {
		return nil, nil, err
	}
	if before.Running || before.ReadOnly {
		return nil, nil, fmt.Errorf("controller console is busy; refusing to replace another run")
	}
	var nonce [8]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, nil, err
	}
	id := "console_" + hex.EncodeToString(nonce[:])
	r := recipe.Recipe{Version: "1.0", Name: id, Target: d.Target,
		Perception: recipe.Perception{TickIntervalMS: 10, ROIs: map[string]recipe.ROI{}},
		Tasks:      []string{id}, Choices: []recipe.Choice{{ID: id, Description: "Execute bounded controller input", Steps: steps}},
		Escalation: &recipe.Escalation{StopOnly: true}}
	r.Defaults()
	r.Target = d.Target // Never change the retained connection's identity.
	if err = r.Validate(); err != nil {
		return nil, nil, fmt.Errorf("console primitive: %w", err)
	}
	observation, err := d.observe(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	defer observation.close()
	if budget > 0 {
		defer observation.watchInputDeadline(ctx, cancel, budget)()
	}
	defer func() {
		if err == nil {
			return
		}
		failure, lines := observation.result(true)
		if d.OnLog != nil {
			for _, line := range lines {
				d.OnLog("controller " + id + ": " + line)
			}
		}
		if failure != "" {
			err = fmt.Errorf("%w; controller cause: %s", err, failure)
		} else if len(lines) > 0 {
			err = fmt.Errorf("%w; controller log: %s", err, strings.Join(lines, "; "))
		}
	}()
	if err = d.json(ctx, http.MethodPost, "/api/recipe", r, nil); err != nil {
		return nil, nil, err
	}
	if err = d.json(ctx, http.MethodPost, "/api/run", map[string]any{"max_ticks": 2, "no_recovery": true}, nil); err != nil {
		// The console can accept a request whose response is lost on timeout or
		// cancellation. Stop only if its current tick identifies our unique task.
		var responseErr *httpError
		if !errors.As(err, &responseErr) {
			if stopErr := d.stopIdentifiedRun(id, before.Latest.Time); stopErr != nil {
				err = fmt.Errorf("%w; verify controller release: %v", err, stopErr)
			}
			err = errors.Join(err, observation.confirmCleanup())
		}
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			if stopErr := d.stopRun(); stopErr != nil {
				err = fmt.Errorf("%w; release controller input: %v", err, stopErr)
			}
			err = errors.Join(err, observation.confirmCleanup())
		}
	}()
	for {
		var current status
		if err = d.json(ctx, http.MethodGet, "/api/status", nil, &current); err != nil {
			return nil, nil, err
		}
		if !current.Running && current.Latest.Kind == "finished" && !current.Latest.Time.Equal(before.Latest.Time) {
			if !strings.Contains(current.Latest.Message, "completed=true") {
				return nil, nil, fmt.Errorf("console primitive failed: %s", current.Latest.Message)
			}
			break
		}
		if !current.Running {
			if failure, _ := observation.result(false); failure != "" {
				return nil, nil, fmt.Errorf("console primitive failed before its first frame")
			}
		}
		if err = bridge.Wait(ctx, 10*time.Millisecond); err != nil {
			return nil, nil, err
		}
	}
	finished, err := observation.success(ctx)
	if err != nil {
		return nil, nil, err
	}
	if budget > 0 {
		if err := observation.batchInputTiming(budget); err != nil {
			return nil, nil, err
		}
	}
	if budget > 0 || len(steps) != 1 || steps[0].Action != "wait" {
		// Action-run caches may precede the input if its optional final capture
		// failed. Only an explicit Screencap run returns image evidence.
		return nil, nil, nil
	}
	if err := d.confirmFinished(ctx, finished); err != nil {
		return nil, nil, err
	}
	data, err := d.request(ctx, http.MethodGet, "/frame.png", nil, 32<<20)
	if err != nil {
		return nil, nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("decode controller screenshot: %w", err)
	}
	if err := d.confirmFinished(ctx, finished); err != nil {
		return nil, nil, err
	}
	d.size = img.Bounds().Size()
	return img, data, nil
}

// The old native drivers return an encoded PNG on every successful capture.
// The console processes its tick frame before its finished snapshot. Together
// with the WS task identity, this proves the cache came from this no-input run
// even if its optional final capture failed. Never apply that inference to an
// action run, whose tick frame was captured before the action.
func (d *Driver) confirmFinished(ctx context.Context, finished finishReceipt) error {
	var current status
	if err := d.json(ctx, http.MethodGet, "/api/status", nil, &current); err != nil {
		return err
	}
	if current.Running || current.ReadOnly || current.Latest.Kind != "finished" || !current.Latest.Time.Equal(finished.Time) || current.Latest.Message != finished.Message || current.Latest.State.LastAction != finished.LastAction {
		return fmt.Errorf("controller screenshot no longer belongs to the completed capture run")
	}
	return nil
}

func (d *Driver) stopIdentifiedRun(id string, previous time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		var current status
		if err := d.json(ctx, http.MethodGet, "/api/status", nil, &current); err != nil {
			return err
		}
		if !current.Running {
			return nil
		}
		// Before its first tick the accepted run can be connecting or capturing.
		// The unchanged previous event identifies that pending start under this
		// adapter's required exclusive-console contract; cancel before it inputs.
		if (current.Latest.Kind == "tick" && current.Latest.Message == id) || current.Latest.Time.Equal(previous) {
			return d.stopRun()
		}
		if err := bridge.Wait(ctx, 10*time.Millisecond); err != nil {
			return fmt.Errorf("cannot identify ownership of active console run: %w", err)
		}
	}
}

func (d *Driver) stopRun() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var before status
	if err := d.json(ctx, http.MethodGet, "/api/status", nil, &before); err == nil && !before.Running {
		return nil
	}
	if err := d.json(ctx, http.MethodPost, "/api/stop", map[string]any{}, nil); err != nil {
		return err
	}
	for {
		var current status
		if err := d.json(ctx, http.MethodGet, "/api/status", nil, &current); err != nil {
			return err
		}
		if !current.Running {
			return nil
		}
		if err := bridge.Wait(ctx, 10*time.Millisecond); err != nil {
			return err
		}
	}
}

func (d *Driver) json(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	var err error
	if in != nil {
		body, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	data, err := d.request(ctx, method, path, body, 1<<20)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (d *Driver) request(ctx context.Context, method, path string, body []byte, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("console response exceeds size limit")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &httpError{path, resp.StatusCode, strings.TrimSpace(string(data))}
	}
	return data, nil
}

type httpError struct {
	path string
	code int
	body string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("console %s: HTTP %d: %.512s", e.path, e.code, e.body)
}
