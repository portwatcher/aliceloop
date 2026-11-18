package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/sight"
)

const sightUsage = "usage: aliceloop sight MODEL (--window TITLE | --frames DIR) [--conf C] [--provider NAME] [--seconds N] [--interval-ms N] [--save DIR] [--save-every-ms N] [--server URL] [--out FILE]"

// sightBox is a box of a sight log, in the frame's pixels.
type sightBox struct {
	Class string  `json:"class"`
	Score float64 `json:"score"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

// sightRow is one frame of a sight log: what the detector found on it, how
// long the round trip took and how long the model.
type sightRow struct {
	At      time.Time  `json:"at"`
	T       float64    `json:"t"`
	Source  string     `json:"source,omitempty"`
	Saved   string     `json:"saved,omitempty"`
	Size    [2]int     `json:"size"`
	RoundMS float64    `json:"round_ms"`
	ModelMS float64    `json:"model_ms"`
	Boxes   []sightBox `json:"boxes"`
}

// sightCommand runs a detector on live frames, or on a directory of them,
// through the local detection service, and logs what it found and how long
// it took. It sends no input: it only captures. With --save it keeps frames
// too, for a detector's next training.
func sightCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("sight", flag.ContinueOnError)
	window := fs.String("window", "", "game window title to capture (Windows)")
	frames := fs.String("frames", "", "directory of frames (PNG, JPEG) to replay in name order instead")
	framesFPS := fs.Float64("frames-fps", 10, "the frames' rate, for their times")
	conf := fs.Float64("conf", 0, "least score of a box (0: the service's, 0.25)")
	provider := fs.String("provider", "", "onnxruntime's execution provider: auto, cuda, tensorrt, dml, coreml, cpu")
	seconds := fs.Float64("seconds", 0, "stop after this long (0: until the frames end or Ctrl+C)")
	interval := fs.Int("interval-ms", 50, "least time between two captures (a fight's is 50)")
	save := fs.String("save", "", "directory to keep frames in (JPEG), named in the log")
	saveEvery := fs.Int("save-every-ms", 1000, "least time between two kept frames")
	server := fs.String("server", "", "a running detection service's URL instead of starting one")
	out := fs.String("out", "", "log file (default ~/.aliceloop/sight/live/sight-TIME.jsonl)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if (*server == "") != (len(pos) == 1) || len(pos) > 1 || (*window == "") == (*frames == "") {
		return errors.New(sightUsage)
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
		logPath = filepath.Join(config.HomeDir(), "sight", "live", "sight-"+time.Now().Format("20060102-150405")+".jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	var client *sight.Client
	if *server != "" {
		client = sight.NewClient(*server)
		if err := client.Connect(ctx); err != nil {
			return err
		}
	} else {
		svcLog, err := os.Create(filepath.Join(filepath.Dir(logPath), "service.log"))
		if err != nil {
			return err
		}
		defer svcLog.Close()
		fmt.Fprintln(stdout, "starting the detection service...")
		svc, err := sight.Start(ctx, sight.Options{Python: c.ModelPython, Model: sightModel(pos[0]), Provider: *provider, Log: svcLog})
		if err != nil {
			return fmt.Errorf("%w (log: %s)", err, svcLog.Name())
		}
		defer svc.Close()
		client = svc.Client
	}
	h := client.Health
	fmt.Fprintf(stdout, "detector %s on %s: input %dx%d, classes %s\n", h.Model, h.Provider, h.Input[0], h.Input[1], strings.Join(h.Names, ", "))
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close()
	fmt.Fprintf(stdout, "log %s; Ctrl+C stops\n", logPath)

	var keep *frameKeeper
	if *save != "" {
		if keep, err = newFrameKeeper(*save, time.Duration(*saveEvery)*time.Millisecond); err != nil {
			return err
		}
		defer keep.Close()
	}
	if *seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(*seconds*float64(time.Second)))
		defer cancel()
	}
	var rows []sightRow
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
		boxes, model, err := client.Detect(ctx, img, image.Rectangle{}, *conf)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		b := img.Bounds()
		row := sightRow{At: start, T: t, Source: name, Size: [2]int{b.Dx(), b.Dy()}, RoundMS: ms(time.Since(start)), ModelMS: ms(model),
			Boxes: make([]sightBox, len(boxes))}
		for i, x := range boxes {
			row.Boxes[i] = sightBox{Class: x.Class, Score: x.Score, X: x.X, Y: x.Y, W: x.W, H: x.H}
		}
		if keep != nil {
			row.Saved = keep.Offer(img, start)
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
		rows = append(rows, row)
		if len(rows)%40 == 1 {
			fmt.Fprintln(stdout, sightLine(row))
		}
	}
	fmt.Fprint(stdout, sightSummary(rows))
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1e3 }

// sightModel is a model name under ~/.aliceloop/sight/models, or a file.
func sightModel(arg string) string {
	if strings.ContainsAny(arg, `/\`) || strings.HasSuffix(strings.ToLower(arg), ".onnx") {
		return arg
	}
	return filepath.Join(config.HomeDir(), "sight", "models", arg+".onnx")
}

func sightLine(r sightRow) string {
	n := map[string]int{}
	for _, b := range r.Boxes {
		n[b.Class]++
	}
	var parts []string
	for _, k := range sortedKeys(n) {
		parts = append(parts, fmt.Sprintf("%d %s", n[k], k))
	}
	if len(parts) == 0 {
		parts = []string{"nothing"}
	}
	return fmt.Sprintf("t %6.1f s  %5.1f ms (model %4.1f)  %s", r.T, r.RoundMS, r.ModelMS, strings.Join(parts, ", "))
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sightSummary says how fast the detector was and how much it found. The
// first frames are left out of the times: they warm the service's caches.
func sightSummary(rows []sightRow) string {
	if len(rows) == 0 {
		return "no frames\n"
	}
	timed := rows
	if len(rows) > 10 {
		timed = rows[5:]
	}
	round, model := make([]float64, len(timed)), make([]float64, len(timed))
	for i, r := range timed {
		round[i], model[i] = r.RoundMS, r.ModelMS
	}
	sort.Float64s(round)
	sort.Float64s(model)
	at := func(v []float64, q float64) float64 { return v[min(len(v)-1, int(q*float64(len(v))))] }
	var b strings.Builder
	span := rows[len(rows)-1].At.Sub(rows[0].At).Seconds()
	fmt.Fprintf(&b, "%d frames", len(rows))
	if span > 0 {
		fmt.Fprintf(&b, " in %.1f s (%.1f a second)", span, float64(len(rows)-1)/span)
	}
	fmt.Fprintf(&b, "\na frame: median %.1f ms, 95%% within %.1f ms, worst %.1f ms; in the model: median %.1f ms\n",
		at(round, 0.5), at(round, 0.95), round[len(round)-1], at(model, 0.5))
	boxes, with := map[string]int{}, map[string]int{}
	for _, r := range rows {
		seen := map[string]bool{}
		for _, x := range r.Boxes {
			boxes[x.Class]++
			seen[x.Class] = true
		}
		for k := range seen {
			with[k]++
		}
	}
	for _, k := range sortedKeys(boxes) {
		fmt.Fprintf(&b, "%s: %d boxes, on %d frames of %d\n", k, boxes[k], with[k], len(rows))
	}
	if len(boxes) == 0 {
		b.WriteString("no boxes on any frame\n")
	}
	return b.String()
}

// frameKeeper writes frames as JPEGs off the loop that measures: encoding
// a 2560x1440 frame takes longer than detecting on it. A frame offered
// while the last is still being written is not kept.
type frameKeeper struct {
	dir   string
	every time.Duration
	last  time.Time
	n     int
	queue chan keptFrame
	done  sync.WaitGroup
}

type keptFrame struct {
	img  image.Image
	path string
}

func newFrameKeeper(dir string, every time.Duration) (*frameKeeper, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	k := &frameKeeper{dir: dir, every: every, queue: make(chan keptFrame, 1)}
	k.done.Add(1)
	go func() {
		defer k.done.Done()
		for f := range k.queue {
			_ = writeJPEG(f.path, f.img)
		}
	}()
	return k, nil
}

// Offer keeps img when one is due and the writer is free, and returns the
// file's name, or "".
func (k *frameKeeper) Offer(img image.Image, at time.Time) string {
	if at.Sub(k.last) < k.every {
		return ""
	}
	name := fmt.Sprintf("%s-%05d.jpg", at.Format("20060102-150405"), k.n)
	select {
	case k.queue <- keptFrame{img: img, path: filepath.Join(k.dir, name)}:
		k.last = at
		k.n++
		return name
	default:
		return ""
	}
}

func (k *frameKeeper) Close() {
	close(k.queue)
	k.done.Wait()
}

func writeJPEG(path string, img image.Image) error {
	f, err := os.Create(path + ".tmp")
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 95}); err != nil {
		f.Close()
		os.Remove(f.Name())
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
