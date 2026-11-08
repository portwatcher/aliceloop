// Package record records a player's own play, for a route map built from
// it (docs/record.md): the game window's frames as a video at a fixed rate,
// and every key, mouse button, wheel turn and mouse movement with its time,
// on one clock. Video frame n shows the window at n/fps seconds (the
// latest capture then, repeated when the capture is slower), so a time in
// the video is a time in inputs.jsonl.
//
// Requirements: ffmpeg on PATH (it encodes the video).
package record

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Source is the game window.
type Source interface {
	CaptureRaw(ctx context.Context) (*image.RGBA, error)
	Foreground() bool
}

// Listen starts reporting the player's input to emit until the returned
// stop is called.
type Listen func(emit func(Input)) (stop func(), err error)

// Options configure a recording.
type Options struct {
	Dir string
	// FPS is the video's frame rate (default 20).
	FPS int
	// Duration ends the recording (0: until ctx ends).
	Duration time.Duration
	// FFmpeg is the encoder's path (default "ffmpeg"); Encoder its video
	// codec ("" picks h264_nvenc when ffmpeg has it, else libx264).
	FFmpeg, Encoder string
	// Listen reports the input (default: the platform's raw input).
	Listen Listen
	// Window names the recorded window, for meta.json.
	Window string
	// Note reports progress; OnStart is called once the first frame is
	// captured and the clock runs (a cue for the player).
	Note    func(string)
	OnStart func()
}

// Meta is meta.json: what the recording holds.
type Meta struct {
	Window      string    `json:"window"`
	Started     time.Time `json:"started"`
	Seconds     float64   `json:"seconds"`
	Size        [2]int    `json:"size"`
	FPS         int       `json:"fps"`
	Frames      int       `json:"frames"`
	Captures    int       `json:"captures"`
	CaptureFPS  float64   `json:"capture_fps"`
	Encoder     string    `json:"encoder"`
	Inputs      int       `json:"inputs"`
	AbsoluteOff int       `json:"absolute_mouse_reports,omitempty"`
	Video       string    `json:"video"`
	Ended       string    `json:"ended"`
}

type shot struct {
	img *image.RGBA
	at  time.Time
	n   int
}

// Run records until ctx ends or Duration passes; the files stay usable
// however it ends.
func Run(ctx context.Context, src Source, o Options) (Meta, error) {
	if o.FPS <= 0 {
		o.FPS = 20
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.Listen == nil {
		o.Listen = listen
	}
	note := o.Note
	if note == nil {
		note = func(string) {}
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return Meta{}, err
	}
	if o.Encoder == "" {
		o.Encoder = pickEncoder(o.FFmpeg)
	}
	// the first frame starts the clock and sizes the video
	first, err := src.CaptureRaw(ctx)
	if err != nil {
		return Meta{}, fmt.Errorf("record: capture: %w", err)
	}
	start := time.Now()
	if o.OnStart != nil {
		go o.OnStart()
	}
	w, h := first.Bounds().Dx(), first.Bounds().Dy()
	meta := Meta{Window: o.Window, Started: start, Size: [2]int{w, h}, FPS: o.FPS, Encoder: o.Encoder, Video: "video.mkv"}

	inputs, err := os.Create(filepath.Join(o.Dir, "inputs.jsonl"))
	if err != nil {
		return meta, err
	}
	defer inputs.Close()
	var lmu sync.Mutex
	log := newInputLog(inputs, start)
	var logErr error
	absolute := 0
	stopListen, err := o.Listen(func(in Input) {
		lmu.Lock()
		defer lmu.Unlock()
		if in.Key == "" && in.Wheel == 0 && in.DX == 0 && in.DY == 0 {
			absolute++ // an absolute report, dropped
			return
		}
		if err := log.add(in); err != nil && logErr == nil {
			logErr = err
		}
	})
	if err != nil {
		return meta, fmt.Errorf("record: input: %w", err)
	}
	listening := true
	defer func() {
		if listening {
			stopListen()
		}
	}()

	frames, err := os.Create(filepath.Join(o.Dir, "frames.csv"))
	if err != nil {
		return meta, err
	}
	defer frames.Close()
	fmt.Fprintln(frames, "frame,t,captured_t,capture")
	cmd := exec.Command(o.FFmpeg, encodeArgs(w, h, o.FPS, o.Encoder, filepath.Join(o.Dir, meta.Video))...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return meta, err
	}
	if err := cmd.Start(); err != nil {
		return meta, fmt.Errorf("record: ffmpeg: %w", err)
	}
	encoderDone := make(chan error, 1)
	go func() { encoderDone <- cmd.Wait() }()

	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if o.Duration > 0 {
		rctx, cancel = context.WithTimeout(rctx, o.Duration)
		defer cancel()
	}
	var smu sync.Mutex
	latest := shot{img: first, at: start, n: 1}
	captureErr := make(chan error, 1)
	go func() {
		for n := 2; rctx.Err() == nil; n++ {
			img, err := src.CaptureRaw(rctx)
			if err != nil {
				if rctx.Err() == nil {
					captureErr <- fmt.Errorf("record: capture: %w", err)
				}
				return
			}
			if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
				captureErr <- fmt.Errorf("record: the window changed size from %dx%d to %dx%d", w, h, img.Bounds().Dx(), img.Bounds().Dy())
				return
			}
			smu.Lock()
			latest = shot{img: img, at: time.Now(), n: n}
			smu.Unlock()
		}
	}()

	fg := src.Foreground()
	lmu.Lock()
	logErr = log.focus(start, fg)
	lmu.Unlock()
	tick := time.NewTicker(time.Second / time.Duration(o.FPS))
	defer tick.Stop()
	nextNote := start.Add(10 * time.Second)
	written := 0
	var runErr error
	meta.Ended = "stopped"
loop:
	for {
		// frame n is the window at n/fps: catch up when a write was slow
		due := int(time.Since(start).Seconds()*float64(o.FPS)) + 1
		for written < due {
			smu.Lock()
			s := latest
			smu.Unlock()
			if _, err := pipe.Write(s.img.Pix); err != nil {
				runErr = fmt.Errorf("record: ffmpeg stopped: %w: %s", err, strings.TrimSpace(stderr.String()))
				break loop
			}
			fmt.Fprintf(frames, "%d,%.4f,%.4f,%d\n", written, float64(written)/float64(o.FPS), s.at.Sub(start).Seconds(), s.n)
			written++
		}
		if now := src.Foreground(); now != fg {
			fg = now
			lmu.Lock()
			if err := log.focus(time.Now(), fg); err != nil && logErr == nil {
				logErr = err
			}
			lmu.Unlock()
		}
		if time.Now().After(nextNote) {
			note(fmt.Sprintf("recording: %.0f s, %d frames", time.Since(start).Seconds(), written))
			nextNote = nextNote.Add(10 * time.Second)
		}
		select {
		case <-rctx.Done():
			if ctx.Err() == nil {
				meta.Ended = "duration"
			}
			break loop
		case err := <-captureErr:
			runErr, meta.Ended = err, "capture failed"
			break loop
		case err := <-encoderDone:
			runErr, meta.Ended = fmt.Errorf("record: ffmpeg exited: %v: %s", err, strings.TrimSpace(stderr.String())), "ffmpeg failed"
			encoderDone <- err
			break loop
		case <-tick.C:
		}
	}
	end := time.Now()
	cancel()
	stopListen()
	listening = false
	lmu.Lock()
	if err := log.close(end); err != nil && logErr == nil {
		logErr = err
	}
	meta.Inputs, meta.AbsoluteOff = log.n, absolute
	lmu.Unlock()
	pipe.Close()
	if err := <-encoderDone; err != nil && runErr == nil {
		runErr = fmt.Errorf("record: ffmpeg: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	smu.Lock()
	meta.Captures = latest.n
	smu.Unlock()
	meta.Seconds = end.Sub(start).Seconds()
	meta.Frames = written
	if meta.Seconds > 0 {
		meta.CaptureFPS = float64(meta.Captures) / meta.Seconds
	}
	if err := writeJSON(filepath.Join(o.Dir, "meta.json"), meta); err != nil && runErr == nil {
		runErr = err
	}
	if runErr == nil {
		runErr = logErr
	}
	return meta, runErr
}

// encodeArgs reads raw RGBA frames on stdin at fps and writes an H.264
// video: near-lossless, for feature matching.
func encodeArgs(w, h, fps int, encoder, out string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgba",
		"-s", fmt.Sprintf("%dx%d", w, h), "-r", fmt.Sprint(fps), "-i", "-", "-c:v", encoder}
	if encoder == "h264_nvenc" {
		args = append(args, "-preset", "p5", "-rc", "vbr", "-cq", "18", "-b:v", "0")
	} else {
		args = append(args, "-preset", "veryfast", "-crf", "17")
	}
	return append(args, "-pix_fmt", "yuv420p", out)
}

// pickEncoder is h264_nvenc when ffmpeg lists it (an NVIDIA GPU encodes
// a 1440p stream without slowing the game), else libx264.
func pickEncoder(ffmpeg string) string {
	out, err := exec.Command(ffmpeg, "-hide_banner", "-encoders").Output()
	if err == nil && strings.Contains(string(out), "h264_nvenc") {
		return "h264_nvenc"
	}
	return "libx264"
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// ErrUnsupported is listen's answer where raw input is not available.
var ErrUnsupported = errors.New("recording the input needs Windows")
