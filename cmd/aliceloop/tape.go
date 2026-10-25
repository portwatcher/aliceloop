package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	xdraw "golang.org/x/image/draw"
)

// tapeFrameWidth bounds stored frames; checkpoints need layout and text, not
// full resolution, and a tape may hold hundreds of frames.
const tapeFrameWidth = 640

// tapeWriter stores downscaled frames beside a tape file and accumulates the
// frame index with the readings and motion of each one.
type tapeWriter struct {
	mu     sync.Mutex
	dir    string
	frames []recipe.TapeFrame
	prev   image.Image
	width  int
	height int
}

func newTapeWriter(tapePath string) (*tapeWriter, error) {
	dir := recipe.FramesDir(tapePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &tapeWriter{dir: dir}, nil
}

func shrink(img image.Image) image.Image {
	b := img.Bounds()
	if b.Dx() <= tapeFrameWidth {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, tapeFrameWidth, b.Dy()*tapeFrameWidth/b.Dx()))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	return dst
}

// add stores one frame. afterStep is the last started step index, or -1 when
// steps are assigned later from timestamps.
func (w *tapeWriter) add(at time.Duration, img image.Image, readings map[string]string, afterStep int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.width == 0 {
		w.width, w.height = img.Bounds().Dx(), img.Bounds().Dy()
	}
	small := shrink(img)
	motion := 0.0
	if w.prev != nil {
		motion, _ = ocr.MotionScore(w.prev, small, small.Bounds())
	}
	w.prev = small
	name := fmt.Sprintf("%06d.png", len(w.frames))
	var buf bytes.Buffer
	if err := png.Encode(&buf, small); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(w.dir, name), buf.Bytes(), 0o600); err != nil {
		return err
	}
	w.frames = append(w.frames, recipe.TapeFrame{AtMS: int(at / time.Millisecond), File: name, AfterStep: afterStep, Readings: readings, Motion: motion})
	return nil
}

func (w *tapeWriter) snapshot() ([]recipe.TapeFrame, int, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]recipe.TapeFrame(nil), w.frames...), w.width, w.height
}

// tapeTrace collects what a run executed and observed, so an exploration that
// reached its target can become a tape for compilation.
type tapeTrace struct {
	mu     sync.Mutex
	path   string
	writer *tapeWriter
	steps  []recipe.Step
	start  time.Time
	errs   int
}

func newTapeTrace(path string) (*tapeTrace, error) {
	w, err := newTapeWriter(path)
	if err != nil {
		return nil, err
	}
	return &tapeTrace{path: path, writer: w, start: time.Now()}, nil
}

func (t *tapeTrace) step(s recipe.Step) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steps = append(t.steps, s)
}

func (t *tapeTrace) frame(pngBytes []byte, readings map[string]string) {
	if len(pngBytes) == 0 {
		return
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return
	}
	t.mu.Lock()
	after := len(t.steps) - 1
	t.mu.Unlock()
	if err := t.writer.add(time.Since(t.start), img, readings, after); err != nil {
		t.mu.Lock()
		t.errs++
		t.mu.Unlock()
	}
}

func (t *tapeTrace) save(name, window string) (recipe.Tape, error) {
	t.mu.Lock()
	steps := append([]recipe.Step(nil), t.steps...)
	t.mu.Unlock()
	frames, width, height := t.writer.snapshot()
	if len(steps) == 0 && len(frames) == 0 {
		return recipe.Tape{}, fmt.Errorf("nothing was executed or observed")
	}
	if name == "" {
		name = tapeNameFromPath(t.path)
	}
	tape := recipe.NewTape(name, "", "run")
	tape.Steps, tape.Frames, tape.Window, tape.Width, tape.Height = steps, frames, window, width, height
	return tape, recipe.SaveTape(t.path, tape)
}

func tapeNameFromPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(strings.TrimSuffix(base, filepath.Ext(base)), ".tape")
}
