package win32

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// The elevated process exposes only these window operations, never a shell,
// configuration, recipes, file paths, or an HTTP listener.
type controllerRequest struct {
	ID           uint64 `json:"id"`
	Operation    string `json:"op"`
	X, Y, X2, Y2 int
	Milliseconds int
	Key          string
	Text         string `json:",omitempty"`
	// Notches turns the wheel; At places the cursor at X, Y first.
	Notches int  `json:",omitempty"`
	At      bool `json:",omitempty"`
}

type controllerResponse struct {
	ID    uint64 `json:"id"`
	Kind  string `json:"kind"`
	Error string `json:"error,omitempty"`
	PNG   []byte `json:"png,omitempty"`
	// Width and Height announce a raw RGBA frame of that size following
	// the packet (capture_raw); raw holds it on either side of the pipe.
	Width, Height int `json:",omitempty"`
	// Stopped says the player pressed the stop key: the helper refuses
	// input from then on.
	Stopped      bool `json:"stopped,omitempty"`
	raw          []byte
	operationErr error
}

// writeFrame and readFrame carry a raw frame after a response that
// announces one: a length prefix and the pixels, no encoding.
func writeFrame(w io.Writer, pix []byte) error {
	if err := binary.Write(w, binary.LittleEndian, uint32(len(pix))); err != nil {
		return err
	}
	_, err := w.Write(pix)
	return err
}

func readFrame(r io.Reader, width, height int, limit uint32) ([]byte, error) {
	var size uint32
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return nil, err
	}
	if size == 0 || size > limit || width <= 0 || height <= 0 || uint64(size) != uint64(width)*uint64(height)*4 {
		return nil, fmt.Errorf("invalid controller frame: %dx%d, %d bytes", width, height, size)
	}
	pix := make([]byte, size)
	_, err := io.ReadFull(r, pix)
	return pix, err
}

// packRGBA returns img with its pixels tightly packed from the origin, as
// the pipe carries them; a tight RGBA image is returned as is.
func packRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok && rgba.Rect.Min == (image.Point{}) && rgba.Stride == 4*rgba.Rect.Dx() {
		return rgba
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
}

func writePacket(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = binary.Write(w, binary.LittleEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = io.Copy(w, bytes.NewReader(b))
	return err
}

func readPacket(r io.Reader, v any, limit uint32) error {
	var size uint32
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return err
	}
	if size == 0 || size > limit {
		return fmt.Errorf("invalid controller packet size: %d", size)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

type elevatedController struct {
	connection     net.Conn
	gateOnce       sync.Once
	gate           chan struct{}
	nextID         uint64
	cleanupTimeout time.Duration
	// reap ends the helper process after the pipe closed; it reports
	// whether it had to terminate it (a stalled helper never released).
	reap   func() (terminated bool)
	once   sync.Once
	closed atomic.Bool
	// onStop is called once when a response says the stop key was pressed.
	onStop   func()
	stopOnce sync.Once
	// ledger is the run's account of the input the helper holds, released
	// through orphanRelease when the helper dies without releasing it.
	ledger        parentLedger
	orphanRelease orphanRelease
	orphanMu      sync.Mutex
	orphanErr     error
}

func (d *elevatedController) Name() string { return "win32 elevated controller" }
func (d *elevatedController) Connect(ctx context.Context) error {
	_, err := d.call(ctx, controllerRequest{Operation: "ready"})
	return err
}
func (d *elevatedController) Screencap(ctx context.Context) (image.Image, []byte, error) {
	r, err := d.call(ctx, controllerRequest{Operation: "capture"})
	if err != nil {
		return nil, nil, err
	}
	img, err := png.Decode(bytes.NewReader(r.PNG))
	return img, r.PNG, err
}

// CaptureRaw asks the helper for the frame as raw pixels: no PNG on either
// side of the pipe.
func (d *elevatedController) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	r, err := d.call(ctx, controllerRequest{Operation: "capture_raw"})
	if err != nil {
		return nil, err
	}
	if r.raw == nil {
		return nil, fmt.Errorf("Windows controller returned no frame")
	}
	return &image.RGBA{Pix: r.raw, Stride: 4 * r.Width, Rect: image.Rect(0, 0, r.Width, r.Height)}, nil
}
func (d *elevatedController) RecognizeROI(ctx context.Context, img image.Image, roi [4]float64, kind string) (string, []bridge.TextBlock, error) {
	return (bridge.NoOCR{}).RecognizeROI(ctx, img, roi, kind)
}
func (d *elevatedController) Tap(ctx context.Context, x, y int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "tap", X: x, Y: y})
	return err
}
func (d *elevatedController) Swipe(ctx context.Context, x, y, x2, y2, ms int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "swipe", X: x, Y: y, X2: x2, Y2: y2, Milliseconds: ms})
	return err
}
func (d *elevatedController) KeyTap(ctx context.Context, key string) error {
	return d.KeyHold(ctx, key, 40)
}
func (d *elevatedController) InputText(ctx context.Context, text string) error {
	if err := validateText(text); err != nil {
		return err
	}
	_, err := d.call(ctx, controllerRequest{Operation: "text", Text: text})
	return err
}
func (d *elevatedController) KeyHold(ctx context.Context, key string, ms int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "key", Key: key, Milliseconds: ms})
	return err
}
func (d *elevatedController) KeyDown(ctx context.Context, key string) error {
	_, err := d.call(ctx, controllerRequest{Operation: "key_down", Key: key})
	return err
}

// KeyUp is delivered even when ctx has ended: a release must not depend
// on its caller remembering context.WithoutCancel (the local driver's
// KeyUp ignores ctx too). It has a deadline of its own instead.
func (d *elevatedController) KeyUp(ctx context.Context, key string) error {
	timeout := d.cleanupTimeout
	if timeout <= 0 {
		timeout = controllerCleanupTimeout
	}
	release, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	_, err := d.call(release, controllerRequest{Operation: "key_up", Key: key})
	return err
}
func (d *elevatedController) MouseMoveRel(ctx context.Context, x, y int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "mouse", X: x, Y: y})
	return err
}

// MouseGlide has the helper move the mouse by x, y spread over ms
// milliseconds on its own, the call returning at once (glide.go).
func (d *elevatedController) MouseGlide(ctx context.Context, x, y, ms int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "glide", X: x, Y: y, Milliseconds: ms})
	return err
}

// StopApp has the helper terminate the target process, which the elevated
// game lets only an elevated process do.
func (d *elevatedController) StopApp(ctx context.Context) error {
	_, err := d.call(ctx, controllerRequest{Operation: "stop_app"})
	return err
}
func (d *elevatedController) Wheel(ctx context.Context, at *image.Point, notches int) error {
	request := controllerRequest{Operation: "wheel", Notches: notches}
	if at != nil {
		request.X, request.Y, request.At = at.X, at.Y, true
	}
	_, err := d.call(ctx, request)
	return err
}

// Close ends the session: the helper releases what it holds and exits.
// A helper that had to be terminated, or that had died before, could not:
// the run releases its ledger itself, and Close reports when that failed.
func (d *elevatedController) Close() error {
	d.once.Do(func() {
		d.closed.Store(true)
		d.connection.Close()
		if d.reap != nil && d.reap() {
			d.releaseOrphaned()
		}
	})
	d.orphanMu.Lock()
	defer d.orphanMu.Unlock()
	return d.orphanErr
}

func controllerOperation(ctx context.Context, driver bridge.TargetDriver, r controllerRequest) controllerResponse {
	var response controllerResponse
	var err error
	if err := ctx.Err(); err != nil {
		return controllerResponse{Error: err.Error(), operationErr: err}
	}
	if r.Milliseconds < 0 || r.Milliseconds > 360000 || len(r.Key) > 16 || r.Notches < -maxWheelNotches || r.Notches > maxWheelNotches {
		return controllerResponse{Error: "invalid controller input"}
	}
	switch r.Operation {
	case "text":
		if err = validateText(r.Text); err != nil {
			break
		}
		if input, ok := driver.(bridge.TextInput); ok {
			err = input.InputText(ctx, r.Text)
		} else {
			err = fmt.Errorf("controller does not support text input")
		}
	case "ready":
		if ready, ok := driver.(interface{ controllerReady() error }); ok {
			err = ready.controllerReady()
		}
	case "capture":
		_, response.PNG, err = driver.Screencap(ctx)
	case "capture_raw":
		rc, ok := driver.(bridge.RawCapturer)
		if !ok {
			err = fmt.Errorf("controller does not support raw capture")
			break
		}
		var img *image.RGBA
		if img, err = rc.CaptureRaw(ctx); err == nil {
			img = packRGBA(img)
			response.Width, response.Height, response.raw = img.Rect.Dx(), img.Rect.Dy(), img.Pix
		}
	case "tap":
		err = driver.Tap(ctx, r.X, r.Y)
	case "swipe":
		err = driver.Swipe(ctx, r.X, r.Y, r.X2, r.Y2, r.Milliseconds)
	case "key":
		err = driver.KeyHold(ctx, r.Key, r.Milliseconds)
	case "key_down":
		if kt, ok := driver.(bridge.KeyToggle); ok {
			err = kt.KeyDown(ctx, r.Key)
		} else {
			err = driver.KeyTap(ctx, r.Key)
		}
	case "key_up":
		if kt, ok := driver.(bridge.KeyToggle); ok {
			err = kt.KeyUp(ctx, r.Key)
		}
	case "mouse":
		err = driver.MouseMoveRel(ctx, r.X, r.Y)
	case "glide":
		if g, ok := driver.(mouseGlider); ok {
			err = g.MouseGlide(ctx, r.X, r.Y, r.Milliseconds)
		} else {
			err = driver.MouseMoveRel(ctx, r.X, r.Y)
		}
	case "stop_app":
		s, ok := driver.(bridge.AppStopper)
		if !ok {
			err = fmt.Errorf("controller cannot stop the target")
			break
		}
		err = s.StopApp(ctx)
	case "wheel":
		w, ok := driver.(bridge.WheelInput)
		if !ok {
			err = fmt.Errorf("controller does not support wheel")
			break
		}
		var at *image.Point
		if r.At {
			at = &image.Point{X: r.X, Y: r.Y}
		}
		err = w.Wheel(ctx, at, r.Notches)
	default:
		err = fmt.Errorf("unknown controller operation %q", r.Operation)
	}
	if err != nil {
		response.Error = err.Error()
		response.operationErr = err
	}
	return response
}
