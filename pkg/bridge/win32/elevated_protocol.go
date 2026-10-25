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
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// The elevated process exposes only these window operations, never a shell,
// configuration, recipes, file paths, or an HTTP listener.
type controllerRequest struct {
	Operation    string `json:"op"`
	X, Y, X2, Y2 int
	Milliseconds int
	Key          string
	// Notches turns the wheel; At places the cursor at X, Y first.
	Notches int  `json:",omitempty"`
	At      bool `json:",omitempty"`
}

type controllerResponse struct {
	Error            string              `json:"error,omitempty"`
	PNG              []byte              `json:"png,omitempty"`
	Events           []bridge.InputEvent `json:"events,omitempty"`
	RecordingDone    bool                `json:"recording_done,omitempty"`
	RecordingError   string              `json:"recording_error,omitempty"`
	RecordingStarted time.Time           `json:"recording_started,omitempty"`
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
	connection net.Conn
	mu         sync.Mutex
	reap       func()
	once       sync.Once
}

func (d *elevatedController) call(ctx context.Context, request controllerRequest) (controllerResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var response controllerResponse
	if err := ctx.Err(); err != nil {
		return response, err
	}
	// Closing a pipe also cancels the worker's context, including held input.
	stop := context.AfterFunc(ctx, func() { d.connection.Close() })
	defer stop()
	if err := writePacket(d.connection, request); err != nil {
		return response, err
	}
	if err := readPacket(d.connection, &response, 192<<20); err != nil {
		if ctx.Err() != nil {
			return response, ctx.Err()
		}
		return response, fmt.Errorf("Windows controller disconnected: %w", err)
	}
	if response.Error != "" {
		return response, fmt.Errorf("Windows controller: %s", response.Error)
	}
	return response, nil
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
	if r.Milliseconds < 0 || r.Milliseconds > 360000 || len(r.Key) > 16 || r.Notches < -maxWheelNotches || r.Notches > maxWheelNotches {
		return controllerResponse{Error: "invalid controller input"}
	}
	switch r.Operation {
	case "ready":
	case "capture":
		_, response.PNG, err = driver.Screencap(ctx)
	case "tap":
		if w, ok := driver.(*Driver); ok && r.Milliseconds == 1 {
			w.InputMethod = 1
		}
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
	}
	return response
}

func serveController(ctx context.Context, connection net.Conn, driver bridge.TargetDriver, validate func() error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer driver.Close()
	defer connection.Close()
	var recording controllerRecording
	defer recording.stop()
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	requests := make(chan controllerRequest)
	// Keep reading during key holds so disconnect/Stop releases keys immediately.
	go func() {
		defer cancel()
		for {
			var r controllerRequest
			if readPacket(connection, &r, 64<<10) != nil {
				return
			}
			select {
			case requests <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case request := <-requests:
			if err := validate(); err != nil {
				return err
			}
			var response controllerResponse
			if strings.HasPrefix(request.Operation, "record_") {
				response = recording.operation(ctx, driver, request)
			} else {
				response = controllerOperation(ctx, driver, request)
			}
			connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := writePacket(connection, response); err != nil {
				return err
			}
		}
	}
}
