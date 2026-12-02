// Package sight talks to AliceLoop's local detection service: a detector's
// boxes on a frame, such as the name plates over a game's enemies.
//
// The detector is a neural network and runs outside the binary, in the
// Python environment the person configured (model_python), as its own
// process listening on loopback (server.py, embedded here): the core build
// stays CGO-free, and the detector does not share MaaFramework's
// recognition with its OCR, which may not run two recognitions at once
// (docs/sight.md). The service takes frames of the model's input size
// only; Fit scales and pads a frame to it here, in Go, and Boxes come back
// in the frame's own pixels.
package sight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Box is one thing a detector found: its class, the model's score and its
// place in the frame's pixels.
type Box struct {
	Class string
	Score float64
	// X, Y is the top left corner; W, H the size.
	X, Y, W, H float64
}

// Center is the box's middle.
func (b Box) Center() (x, y float64) { return b.X + b.W/2, b.Y + b.H/2 }

// Health is what the service says of itself.
type Health struct {
	Service  string   `json:"service"`
	Version  int      `json:"version"`
	Model    string   `json:"model"`
	Names    []string `json:"names"`
	Input    [2]int   `json:"input"` // width, height
	Provider string   `json:"provider"`
	Port     int      `json:"port"`
}

// Client calls a running service.
type Client struct {
	URL    string
	HTTP   *http.Client
	Health Health

	mu  sync.Mutex
	buf []byte // the last frame fitted: one detection at a time reuses it
}

// NewClient is a client of the service at url; Connect reads its health.
func NewClient(url string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Connect asks the service what model it runs, which Detect needs.
func (c *Client) Connect(ctx context.Context) error {
	var h Health
	if err := c.do(ctx, http.MethodGet, "/health", nil, &h); err != nil {
		return err
	}
	if h.Input[0] <= 0 || h.Input[1] <= 0 {
		return errors.New("sight service: it reported no input size")
	}
	c.Health = h
	return nil
}

// Detect is the boxes of at least score conf (0: the service's own
// threshold) the detector finds in part of img, in img's pixels, best
// score first. An empty part is the whole frame.
func (c *Client) Detect(ctx context.Context, img image.Image, part image.Rectangle, conf float64) ([]Box, time.Duration, error) {
	w, h := c.Health.Input[0], c.Health.Input[1]
	if w <= 0 || h <= 0 {
		return nil, 0, errors.New("sight: the client is not connected")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buf) != w*h*3 {
		c.buf = make([]byte, w*h*3)
	}
	fit := Fit(c.buf, w, h, img, part)
	path := fmt.Sprintf("/detect?w=%d&h=%d", w, h)
	if conf > 0 {
		path += fmt.Sprintf("&conf=%.3f", conf)
	}
	var out struct {
		Boxes [][6]float64 `json:"boxes"`
		MS    float64      `json:"ms"`
	}
	if err := c.do(ctx, http.MethodPost, path, c.buf, &out); err != nil {
		return nil, 0, err
	}
	boxes := make([]Box, 0, len(out.Boxes))
	for _, r := range out.Boxes {
		b := Box{Score: r[1]}
		if i := int(r[0]); i >= 0 && i < len(c.Health.Names) {
			b.Class = c.Health.Names[i]
		} else {
			b.Class = fmt.Sprint(i)
		}
		b.X, b.Y = fit.Back(r[2], r[3])
		x1, y1 := fit.Back(r[4], r[5])
		b.W, b.H = x1-b.X, y1-b.Y
		boxes = append(boxes, b)
	}
	return boxes, time.Duration(out.MS * float64(time.Millisecond)), nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("sight service: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("sight service: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return fmt.Errorf("sight service %s: %s", path, e.Error)
		}
		return fmt.Errorf("sight service %s: HTTP %d", path, resp.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("sight service %s: %w", path, err)
	}
	return nil
}

// Fitted says how a part of a frame was put into a model's input: scaled
// by Scale and set at OffX, OffY, the rest padded.
type Fitted struct {
	Part       image.Rectangle
	Scale      float64
	OffX, OffY float64
}

// Back takes a point of the model's input to the frame's pixels.
func (f Fitted) Back(x, y float64) (float64, float64) {
	return float64(f.Part.Min.X) + (x-f.OffX)/f.Scale, float64(f.Part.Min.Y) + (y-f.OffY)/f.Scale
}

// pad is the grey a detector's training pads its frames with.
const pad = 114

// Fit writes part of img (empty: all of it) into dst as w x h tightly
// packed RGB, keeping its shape: scaled to fit, centred, padded with grey,
// as the detector's training did. Each pixel of dst is the mean of the
// frame's pixels it covers when the frame is larger (a name plate is a
// few pixels tall after the scale; the nearest pixel alone would break
// its strokes), the nearest one otherwise.
func Fit(dst []byte, w, h int, img image.Image, part image.Rectangle) Fitted {
	src := rgba(img)
	if part.Empty() {
		part = src.Rect
	}
	part = part.Intersect(src.Rect)
	f := Fitted{Part: part, Scale: 1}
	for i := range dst {
		dst[i] = pad
	}
	pw, ph := part.Dx(), part.Dy()
	if pw <= 0 || ph <= 0 || len(dst) < w*h*3 {
		return f
	}
	f.Scale = min(float64(w)/float64(pw), float64(h)/float64(ph))
	ow, oh := min(w, int(float64(pw)*f.Scale+0.5)), min(h, int(float64(ph)*f.Scale+0.5))
	ox, oy := (w-ow)/2, (h-oh)/2
	f.OffX, f.OffY = float64(ox), float64(oy)
	// the columns each output column covers, once for every row
	x0 := make([]int, ow+1)
	for x := range x0 {
		x0[x] = part.Min.X + min(pw, int(float64(x)/f.Scale))
	}
	rows := func(from, to int) {
		for y := from; y < to; y++ {
			sy0 := part.Min.Y + min(ph-1, int(float64(y)/f.Scale))
			sy1 := max(sy0+1, part.Min.Y+min(ph, int(float64(y+1)/f.Scale)))
			o := ((oy+y)*w + ox) * 3
			for x := 0; x < ow; x++ {
				sx0 := min(x0[x], part.Max.X-1)
				sx1 := max(sx0+1, x0[x+1])
				var r, g, b, n int
				for sy := sy0; sy < sy1; sy++ {
					i := src.PixOffset(sx0, sy)
					for sx := sx0; sx < sx1; sx++ {
						r += int(src.Pix[i])
						g += int(src.Pix[i+1])
						b += int(src.Pix[i+2])
						i += 4
						n++
					}
				}
				dst[o], dst[o+1], dst[o+2] = byte(r/n), byte(g/n), byte(b/n)
				o += 3
			}
		}
	}
	// a 2560x1440 frame is 3.7 million pixels to average: in bands, a millisecond or two
	const bands = 4
	if oh < bands*8 {
		rows(0, oh)
		return f
	}
	var wg sync.WaitGroup
	for i := 0; i < bands; i++ {
		wg.Add(1)
		go func(from, to int) {
			defer wg.Done()
			rows(from, to)
		}(i*oh/bands, (i+1)*oh/bands)
	}
	wg.Wait()
	return f
}

func rgba(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	b := img.Bounds()
	r := image.NewRGBA(b)
	draw.Draw(r, b, img, b.Min, draw.Src)
	return r
}

// ErrNoPython means no interpreter is configured for the detection service.
var ErrNoPython = errors.New("sight: no model_python configured: set it in ~/.aliceloop/config.yaml to a Python environment with numpy and onnxruntime")
