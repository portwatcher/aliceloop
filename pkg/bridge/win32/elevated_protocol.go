package win32

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"sync"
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
	// Notches turns the wheel; At places the cursor at X, Y first.
	Notches int  `json:",omitempty"`
	At      bool `json:",omitempty"`
}

type controllerResponse struct {
	ID           uint64 `json:"id"`
	Kind         string `json:"kind"`
	Error        string `json:"error,omitempty"`
	PNG          []byte `json:"png,omitempty"`
	operationErr error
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
	reap           func()
	once           sync.Once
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
func (d *elevatedController) KeyHold(ctx context.Context, key string, ms int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "key", Key: key, Milliseconds: ms})
	return err
}
func (d *elevatedController) KeyDown(ctx context.Context, key string) error {
	_, err := d.call(ctx, controllerRequest{Operation: "key_down", Key: key})
	return err
}
func (d *elevatedController) KeyUp(ctx context.Context, key string) error {
	_, err := d.call(ctx, controllerRequest{Operation: "key_up", Key: key})
	return err
}
func (d *elevatedController) MouseMoveRel(ctx context.Context, x, y int) error {
	_, err := d.call(ctx, controllerRequest{Operation: "mouse", X: x, Y: y})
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
func (d *elevatedController) Close() error {
	d.once.Do(func() {
		d.connection.Close()
		if d.reap != nil {
			d.reap()
		}
	})
	return nil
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
	case "ready":
	case "capture":
		_, response.PNG, err = driver.Screencap(ctx)
	case "tap":
		if foreground, ok := driver.(interface {
			controllerForegroundTap(context.Context, int, int) error
		}); ok && r.Milliseconds == 1 {
			err = foreground.controllerForegroundTap(ctx, r.X, r.Y)
		} else {
			err = driver.Tap(ctx, r.X, r.Y)
		}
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
