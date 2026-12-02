// Package map3d localizes live frames in a 3D route map through AliceLoop's
// local model service (docs/video-route.md §5, §12).
//
// The service is server.py, embedded here and run by the Python interpreter
// the person configured (model_python), as its own process listening on
// loopback: the GPU models (AnyLoc, ALIKED, LightGlue) stay out of the
// CGO-free binary, and their weights are never part of AliceLoop. A route map
// directory (~/.aliceloop/maps/NAME) holds map.json and points.bin for the
// console's Map page and loc/ for the service (tools/routemap/pipeline.py, stage locdb).
//
// Positions are in the map's frame as the Map page draws it: +Y up, -Z along
// the route, +X to its right, about 100 units end to end, no metric scale.
package map3d

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// States a fix can be in: the service may say it does not know.
const (
	StateLocated   = "located"
	StateUncertain = "uncertain"
	StateLost      = "lost"
)

// Config is what the service needs about the live camera and its thresholds;
// zero fields keep the service's defaults.
type Config struct {
	// HUD lists [x, y, w, h] boxes, as fractions of the frame, whose
	// keypoints are ignored: the game's fixed HUD.
	HUD [][4]float64 `json:"hud,omitempty"`
	// HFOVDeg is the live camera's horizontal field of view; 0 assumes
	// the map camera's.
	HFOVDeg          float64 `json:"hfov_deg,omitempty"`
	Width            int     `json:"width,omitempty"`
	MaxKeypoints     int     `json:"max_keypoints,omitempty"`
	TrackKeyframes   int     `json:"track_keyframes,omitempty"`
	RetrieveKeyframe int     `json:"retrieve_keyframes,omitempty"`
	LocatedInliers   int     `json:"located_inliers,omitempty"`
	UncertainInliers int     `json:"uncertain_inliers,omitempty"`
	MaxJump          float64 `json:"max_jump,omitempty"`
	TrackFrames      int     `json:"track_frames,omitempty"`
}

// Fix is the service's answer for one frame.
type Fix struct {
	State string `json:"state"`
	// Mode is how the candidates were chosen: "track" (keyframes near the
	// last pose) or "retrieve" (AnyLoc over the whole map).
	Mode            string  `json:"mode"`
	Inliers         int     `json:"inliers"`
	Correspondences int     `json:"correspondences"`
	Keypoints       int     `json:"keypoints"`
	Frame           int     `json:"frame"`
	Focal           float64 `json:"focal"`
	// Position is the camera centre; Forward and Up its axes. Yaw is
	// degrees to the right of -Z, Pitch degrees above the horizon. They are
	// set whenever a pose was estimated, also for an uncertain or lost
	// state, and only a located fix should move anything.
	Position []float64 `json:"position,omitempty"`
	Forward  []float64 `json:"forward,omitempty"`
	Up       []float64 `json:"up,omitempty"`
	YawDeg   float64   `json:"yaw_deg"`
	PitchDeg float64   `json:"pitch_deg"`
	// RouteT is the route's source time at the closest point of its
	// keyframe path, RouteOffset the distance to it.
	RouteT      float64            `json:"route_t"`
	RouteOffset float64            `json:"route_offset"`
	Jump        float64            `json:"jump,omitempty"`
	MS          map[string]float64 `json:"ms"`
}

// Located reports whether the fix may drive anything.
func (f Fix) Located() bool { return f.State == StateLocated && len(f.Position) == 3 }

// Health is what the service reports about itself.
type Health struct {
	Service   string  `json:"service"`
	Version   int     `json:"version"`
	Map       string  `json:"map"`
	Keyframes int     `json:"keyframes"`
	Device    string  `json:"device"`
	GPU       string  `json:"gpu"`
	LoadS     float64 `json:"load_s"`
	Port      int     `json:"port,omitempty"`
}

// Client talks to a running service.
type Client struct {
	URL  string
	HTTP *http.Client
}

func NewClient(url string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	return h, c.do(ctx, http.MethodGet, "/health", "", nil, &h)
}

// Configure replaces the service's configuration and resets its tracking.
func (c *Client) Configure(ctx context.Context, cfg Config) error {
	for _, b := range cfg.HUD {
		if b[0] < 0 || b[1] < 0 || b[2] <= 0 || b[3] <= 0 || b[0]+b[2] > 1 || b[1]+b[3] > 1 {
			return fmt.Errorf("map3d: HUD box %v is not inside the frame as fractions", b)
		}
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/config", "application/json", body, nil)
}

// Reset forgets the tracked pose, after a teleport or a respawn.
func (c *Client) Reset(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/reset", "application/json", nil, nil)
}

// Locate sends one frame as raw RGBA and returns the service's fix.
func (c *Client) Locate(ctx context.Context, img image.Image) (Fix, error) {
	return c.LocateAt(ctx, img, -1)
}

// LocateAt is Locate with the route time (source seconds) the caller
// expects the frame at, or a negative one for none: where the route passes
// one place twice, the service prefers the pass near it (server.py).
func (c *Client) LocateAt(ctx context.Context, img image.Image, t float64) (Fix, error) {
	rgba := RGBA(img)
	b := rgba.Bounds()
	var f Fix
	path := fmt.Sprintf("/locate?w=%d&h=%d", b.Dx(), b.Dy())
	if t >= 0 && !math.IsInf(t, 0) {
		path += fmt.Sprintf("&t=%.3f", t)
	}
	return f, c.do(ctx, http.MethodPost, path, "application/octet-stream", rgba.Pix, &f)
}

// RGBA returns img as a tightly packed *image.RGBA at the origin, copying
// only when it is not one already.
func RGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok && r.Rect.Min == (image.Point{}) && r.Stride == 4*r.Rect.Dx() {
		return r
	}
	b := img.Bounds()
	r := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(r, r.Rect, img, b.Min, draw.Src)
	return r
}

func (c *Client) do(ctx context.Context, method, path, ctype string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rd)
	if err != nil {
		return err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("map3d service: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("map3d service: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return fmt.Errorf("map3d service %s: %s", path, e.Error)
		}
		return fmt.Errorf("map3d service %s: HTTP %d", path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("map3d service %s: %w", path, err)
	}
	return nil
}

// ErrNoPython means no interpreter is configured for the model service.
var ErrNoPython = errors.New("map3d: no model_python configured: set it in ~/.aliceloop/config.yaml to a Python environment with PyTorch, LightGlue and pycolmap")
