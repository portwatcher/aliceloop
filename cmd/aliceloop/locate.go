package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/map3d"
)

const locateUsage = "usage: aliceloop locate MAP (--window TITLE | --frames DIR) [--hud FILE] [--hfov DEG] [--width PX] [--max-keypoints N] [--seconds N] [--interval-ms N] [--server URL] [--out FILE]"

// locateRow is one line of a locate log: the frame's time and source and
// the service's fix. The console's Map page reads these from the map's
// live/ directory.
type locateRow struct {
	At      time.Time `json:"at"`
	T       float64   `json:"t"`
	Source  string    `json:"source,omitempty"`
	RoundMS float64   `json:"round_ms"`
	map3d.Fix
}

// locateSource yields frames: a game window, or a directory of images.
type locateSource interface {
	Next(ctx context.Context) (image.Image, float64, string, error)
	Close() error
}

// locate localizes live frames in a 3D route map through the local model
// service and logs every fix. It sends no input: it only captures.
func locate(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("locate", flag.ContinueOnError)
	window := fs.String("window", "", "game window title to capture (Windows)")
	frames := fs.String("frames", "", "directory of frames (PNG, JPEG) to replay in name order instead")
	framesFPS := fs.Float64("frames-fps", 10, "the frames' rate, for their times")
	hud := fs.String("hud", "", `JSON file of HUD boxes: {"width":W,"height":H,"boxes":[[x,y,w,h],...]} in pixels, or {"hud":[[x,y,w,h],...]} as fractions`)
	hfov := fs.Float64("hfov", 0, "the live camera's horizontal field of view in degrees (0: the map camera's)")
	width := fs.Int("width", 0, "frame width the service extracts features at (0: its default, 1280)")
	maxKP := fs.Int("max-keypoints", 0, "keypoints per frame (0: the service's default, 2048)")
	seconds := fs.Float64("seconds", 0, "stop after this long (0: until the frames end or Ctrl+C)")
	interval := fs.Int("interval-ms", 0, "least time between two captures")
	server := fs.String("server", "", "a running model service's URL instead of starting one")
	out := fs.String("out", "", "log file (default MAP/live/locate-TIME.jsonl)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (*window == "") == (*frames == "") {
		return errors.New(locateUsage)
	}
	dir := mapDir(pos[0])
	if _, err := os.Stat(filepath.Join(dir, "map.json")); err != nil {
		return fmt.Errorf("locate: %s is not a route map: %w", dir, err)
	}
	cfg := map3d.Config{HFOVDeg: *hfov, Width: *width, MaxKeypoints: *maxKP}
	if *hud != "" {
		if cfg.HUD, err = readHUD(*hud); err != nil {
			return err
		}
	}
	var src locateSource
	if *frames != "" {
		src, err = newFrameDir(*frames, *framesFPS)
	} else {
		src, err = newWindowSource(ctx, *window, time.Duration(*interval)*time.Millisecond)
	}
	if err != nil {
		return err
	}
	defer src.Close()

	logPath := *out
	if logPath == "" {
		logPath = filepath.Join(dir, "live", "locate-"+time.Now().Format("20060102-150405")+".jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	client, stop, err := locateService(ctx, c, dir, *server, filepath.Join(filepath.Dir(logPath), "service.log"), stdout)
	if err != nil {
		return err
	}
	defer stop()
	if err := client.Configure(ctx, cfg); err != nil {
		return err
	}
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close()
	fmt.Fprintf(stdout, "locating in %s; log %s; Ctrl+C stops\n", dir, logPath)

	if *seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(*seconds*float64(time.Second)))
		defer cancel()
	}
	var rows []locateRow
	enc := json.NewEncoder(log)
	for ctx.Err() == nil {
		img, t, name, err := src.Next(ctx)
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			break
		}
		if err != nil {
			return err
		}
		start := time.Now()
		fix, err := client.Locate(ctx, img)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		row := locateRow{At: start, T: t, Source: name, RoundMS: float64(time.Since(start).Microseconds()) / 1e3, Fix: fix}
		if err := enc.Encode(row); err != nil {
			return err
		}
		rows = append(rows, row)
		if *frames == "" || len(rows)%50 == 1 {
			fmt.Fprintln(stdout, locateLine(row))
		}
	}
	fmt.Fprint(stdout, locateSummary(rows))
	return nil
}

// locateService connects to --server or starts the model service.
func locateService(ctx context.Context, c config.Config, dir, server, logPath string, stdout io.Writer) (*map3d.Client, func(), error) {
	if server != "" {
		cl := map3d.NewClient(server)
		h, err := cl.Health(ctx)
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(stdout, "model service %s: %s, %d keyframes on %s\n", server, h.Map, h.Keyframes, h.Device)
		return cl, func() {}, nil
	}
	logf, err := os.Create(logPath)
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintln(stdout, "starting the model service (the first start downloads AnyLoc, about 4.5 GB)...")
	svc, err := map3d.Start(ctx, map3d.Options{Python: c.ModelPython, MapDir: dir, Log: logf})
	if err != nil {
		logf.Close()
		return nil, nil, fmt.Errorf("%w (log: %s)", err, logPath)
	}
	fmt.Fprintf(stdout, "model service ready in %.1f s on %s (%s), %d keyframes\n", svc.Health.LoadS, svc.Health.Device, svc.Health.GPU, svc.Health.Keyframes)
	return svc.Client, func() { svc.Close(); logf.Close() }, nil
}

// mapDir is a map name under ~/.aliceloop/maps, or a directory.
func mapDir(arg string) string {
	if strings.ContainsAny(arg, `/\`) {
		return arg
	}
	return filepath.Join(config.HomeDir(), "maps", arg)
}

// readHUD reads HUD boxes as fractions of the frame.
func readHUD(path string) ([][4]float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Width, Height float64
		Boxes         [][4]float64 `json:"boxes"`
		HUD           [][4]float64 `json:"hud"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.HUD) > 0 {
		return f.HUD, nil
	}
	if f.Width <= 0 || f.Height <= 0 {
		return nil, fmt.Errorf("%s: pixel boxes need width and height", path)
	}
	out := make([][4]float64, len(f.Boxes))
	for i, b := range f.Boxes {
		out[i] = [4]float64{b[0] / f.Width, b[1] / f.Height, b[2] / f.Width, b[3] / f.Height}
	}
	return out, nil
}

// frameDir replays image files in name order.
type frameDir struct {
	files []string
	fps   float64
	i     int
}

func newFrameDir(dir string, fps float64) (*frameDir, error) {
	if fps <= 0 {
		return nil, errors.New("locate: --frames-fps must be positive")
	}
	var files []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".png", ".jpg", ".jpeg":
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("locate: no PNG or JPEG frames in %s", dir)
	}
	sort.Strings(files)
	return &frameDir{files: files, fps: fps}, nil
}

func (f *frameDir) Next(context.Context) (image.Image, float64, string, error) {
	if f.i >= len(f.files) {
		return nil, 0, "", io.EOF
	}
	path := f.files[f.i]
	t := float64(f.i) / f.fps
	f.i++
	fh, err := os.Open(path)
	if err != nil {
		return nil, 0, "", err
	}
	defer fh.Close()
	img, _, err := image.Decode(fh)
	if err != nil {
		return nil, 0, "", fmt.Errorf("%s: %w", path, err)
	}
	return img, t, filepath.Base(path), nil
}

func (f *frameDir) Close() error { return nil }

// windowSource captures a game window; it sends no input.
type windowSource struct {
	d        *win32.Driver
	interval time.Duration
	start    time.Time
	last     time.Time
}

func newWindowSource(ctx context.Context, title string, interval time.Duration) (*windowSource, error) {
	d := &win32.Driver{Title: title, PermissionNotice: func(s string) { fmt.Fprintln(os.Stderr, s) }}
	if err := d.Connect(ctx); err != nil {
		return nil, fmt.Errorf("locate: window %q: %w", title, err)
	}
	return &windowSource{d: d, interval: interval, start: time.Now()}, nil
}

func (w *windowSource) Next(ctx context.Context) (image.Image, float64, string, error) {
	if wait := w.interval - time.Since(w.last); wait > 0 {
		select {
		case <-ctx.Done():
			return nil, 0, "", ctx.Err()
		case <-time.After(wait):
		}
	}
	w.last = time.Now()
	img, err := w.d.CaptureRaw(ctx)
	return img, time.Since(w.start).Seconds(), "", err
}

func (w *windowSource) Close() error { return w.d.Close() }
