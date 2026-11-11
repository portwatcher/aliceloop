// Package record records a player's own play, for a route map built from
// it (docs/record.md): the game window's frames as a video at a fixed rate,
// and every key, mouse button, wheel turn and mouse movement with its time,
// on one clock. Video frame n is the window at n/fps seconds: the newest
// capture that had returned by then, repeated while no newer one has, so a
// time in the video is a time in inputs.jsonl. frames.csv says which
// capture each frame shows and when that capture was taken.
//
// Requirements: ffmpeg on PATH (it encodes the video).
package record

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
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
	// codec ("" picks h264_nvenc when it encodes on this machine, else
	// libx264).
	FFmpeg, Encoder string
	// Listen reports the input (default: the platform's raw input), and
	// KeysDown the keys down now (default: the platform's key state), for
	// the keys already held when the recording starts or the window
	// regains the foreground.
	Listen   Listen
	KeysDown func() []Input
	// Window names the recorded window, for meta.json.
	Window string
	// Note reports progress; OnStart is called once the first frame is
	// captured and the clock runs (a cue for the player).
	Note    func(string)
	OnStart func()
}

// Meta is meta.json: what the recording holds. It is written when the
// recording starts (ended "recording"), every 10 s, and at its end.
type Meta struct {
	Window  string    `json:"window"`
	Started time.Time `json:"started"`
	// Seconds is the recording's wall time; VideoSeconds the video's
	// length, Frames/FPS. They differ when frames were cut at the stop
	// (FramesCut: the encoder was behind and did not catch up in time):
	// inputs past VideoSeconds have no frame.
	Seconds      float64 `json:"seconds"`
	VideoSeconds float64 `json:"video_seconds"`
	// Size is the window's client area as captured; VideoSize the video's,
	// padded to even dimensions with black on the right and at the bottom.
	Size      [2]int `json:"size"`
	VideoSize [2]int `json:"video_size"`
	FPS       int    `json:"fps"`
	Frames    int    `json:"frames"`
	// FramesBehind are frames that repeat an older capture because the
	// encoder was behind (frames.csv shows which).
	FramesBehind int `json:"frames_behind,omitempty"`
	FramesCut    int `json:"frames_cut,omitempty"`
	// EncoderKilled says ffmpeg stopped taking frames at the stop and was
	// killed: the last frames written to it (a frame or two at most, more
	// for small frames) may be missing from the video's end.
	EncoderKilled bool `json:"encoder_killed,omitempty"`
	Captures      int  `json:"captures"`
	// CaptureFPS is captures a second; CaptureMS a capture call's mean time.
	CaptureFPS float64 `json:"capture_fps"`
	CaptureMS  float64 `json:"capture_ms"`
	// Stalls are stretches with no new capture for StallAfter or more.
	Stalls  []Stall `json:"stalls,omitempty"`
	Encoder string  `json:"encoder"`
	Inputs  int     `json:"inputs"`
	// AbsoluteOff counts absolute mouse reports (not recorded); Unfocused
	// the inputs dropped while the window did not have the foreground;
	// Unmatched the releases of keys never seen pressed.
	AbsoluteOff int    `json:"absolute_mouse_reports,omitempty"`
	Unfocused   int    `json:"unfocused_inputs_dropped,omitempty"`
	Unmatched   int    `json:"unmatched_releases,omitempty"`
	Video       string `json:"video"`
	Ended       string `json:"ended"`
	Error       string `json:"error,omitempty"`
}

// Stall is a stretch of the video without a new capture: the frames in it
// repeat the capture before it.
type Stall struct {
	T       float64 `json:"t"` // when the last capture before it had returned
	Seconds float64 `json:"seconds"`
	Reason  string  `json:"reason"`
}

// Timing of a recording; tests shorten them.
var (
	// StallAfter is how long without a new capture makes a stall.
	StallAfter = time.Second
	// failAfter is how long captures may fail while the window has the
	// foreground before the recording ends.
	failAfter = 3 * time.Second
	// flushEvery is how often inputs.jsonl and frames.csv reach the disk.
	flushEvery = 500 * time.Millisecond
	// drainGrace is how long after the stop the encoder may take to catch
	// up with the frames queued; then the rest are cut. writeGrace is how
	// long a write may then still block before ffmpeg is killed, and
	// exitGrace how long ffmpeg may take to finish the file after its
	// input ended.
	drainGrace = time.Second
	writeGrace = time.Second
	exitGrace  = 3 * time.Second
)

// queueCaptures is how many distinct captures wait for the encoder at most.
const queueCaptures = 3

// Run records until ctx ends or Duration passes; the files stay usable
// however it ends, and a stop is honoured within the grace periods above
// whatever the encoder does.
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
	if o.KeysDown == nil {
		o.KeysDown = keysDown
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
	into, _ := src.(IntoSource)
	// the first capture starts the clock and sizes the video
	t0 := time.Now()
	first, err := src.CaptureRaw(ctx)
	if err != nil {
		return Meta{}, fmt.Errorf("record: capture: %w", err)
	}
	start := time.Now()
	first = packRGBA(first)
	w, h := first.Rect.Dx(), first.Rect.Dy()
	vw, vh := evenSize(w, h)
	metaPath := filepath.Join(o.Dir, "meta.json")
	meta := Meta{Window: o.Window, Started: start, Size: [2]int{w, h}, VideoSize: [2]int{vw, vh}, FPS: o.FPS,
		Encoder: o.Encoder, Video: "video.mkv", Ended: "recording"}
	if err := writeJSON(metaPath, meta); err != nil {
		return meta, err
	}

	inputs, err := os.Create(filepath.Join(o.Dir, "inputs.jsonl"))
	if err != nil {
		return meta, err
	}
	defer inputs.Close()
	rec := newInputRecorder(newInputLog(inputs, start), src.Foreground, o.KeysDown)
	stopListen, err := o.Listen(rec.emit)
	if err != nil {
		return meta, fmt.Errorf("record: input: %w", err)
	}
	listening := true
	defer func() {
		if listening {
			stopListen()
		}
	}()
	rec.poll(start) // the focus at the start, and the keys already down

	framesFile, err := os.Create(filepath.Join(o.Dir, "frames.csv"))
	if err != nil {
		return meta, err
	}
	defer framesFile.Close()
	csv := bufio.NewWriter(framesFile)
	fmt.Fprintln(csv, framesHeader)
	enc, err := startEncoder(o.FFmpeg, encodeArgs(w, h, o.FPS, o.Encoder, filepath.Join(o.Dir, meta.Video)))
	if err != nil {
		return meta, err
	}
	if o.OnStart != nil {
		go o.OnStart()
	}

	interval := time.Second / time.Duration(o.FPS)
	caps := &captures{}
	caps.add(&shot{img: first, t0: t0, t1: start, n: 1})
	q := newFrameQueue(caps, queueCaptures)
	wr := &writer{q: q, out: enc.stdin, csv: csv, start: start, fps: o.FPS, done: make(chan struct{})}
	go wr.run()
	q.push(0, caps.pick(start))
	cctx, stopCapture := context.WithCancel(ctx)
	defer stopCapture()
	fatal := make(chan error, 1)
	capDone := make(chan struct{})
	go func() {
		defer close(capDone)
		(&capturer{src: src, into: into, caps: caps, start: start, interval: interval, w: w, h: h,
			failAfter: failAfter, fatal: fatal}).run(cctx, 2, start.Sub(t0))
	}()

	var runErr error
	meta.Ended = "stopped"
	end := time.Time{}
	nextNote, nextFlush := start.Add(10*time.Second), start.Add(flushEvery)
	var stall *Stall
	timer := time.NewTimer(0)
	defer timer.Stop()
	<-timer.C
loop:
	for n := 1; ; n++ {
		at := time.Duration(n) * interval
		if o.Duration > 0 && at > o.Duration {
			meta.Ended, end = "duration", start.Add(o.Duration)
			if wait := time.Until(end); wait > 0 {
				timer.Reset(wait)
				select {
				case <-ctx.Done():
					meta.Ended = "stopped"
				case <-timer.C:
				}
			}
			break
		}
		due := start.Add(at)
		timer.Reset(time.Until(due))
		select {
		case <-ctx.Done():
			timer.Stop()
			break loop
		case err := <-fatal:
			timer.Stop()
			runErr, meta.Ended = err, "capture failed"
			break loop
		case <-wr.done:
			timer.Stop()
			meta.Ended = "ffmpeg failed"
			break loop
		case <-enc.done:
			timer.Stop()
			meta.Ended = "ffmpeg failed"
			break loop
		case <-timer.C:
		}
		q.push(n, caps.pick(due))
		now := time.Now()
		rec.poll(now)
		stall = checkStall(stall, caps, due, start, &meta, note)
		if now.After(nextFlush) {
			rec.flush()
			nextFlush = now.Add(flushEvery)
		}
		if now.After(nextNote) {
			note(fmt.Sprintf("recording: %.0f s, %d frames", now.Sub(start).Seconds(), wr.written.Load()))
			nextNote = nextNote.Add(10 * time.Second)
			snapshot := meta
			fill(&snapshot, caps, q, wr, now.Sub(start))
			_ = writeJSON(metaPath, snapshot)
		}
	}
	if end.IsZero() {
		end = time.Now()
	}
	stopCapture()
	stopListen()
	listening = false
	events, absolute, dropped, unmatched, logErr := rec.close(end)
	meta.Inputs, meta.AbsoluteOff, meta.Unfocused, meta.Unmatched = events, absolute, dropped, unmatched
	if stall != nil {
		closeStall(stall, caps, end, start, &meta)
	}

	// The encoder: the queued frames within drainGrace, then a cut at the
	// next frame; a write still blocked after writeGrace (an ffmpeg that
	// stopped reading) is ended by killing ffmpeg.
	q.close()
	stuck := false
	if !wr.wait(drainGrace) {
		q.stop()
		if !wr.wait(writeGrace) {
			stuck = true
			enc.kill()
			wr.wait(3 * time.Second)
		}
		note(fmt.Sprintf("the encoder was behind at the stop: the video ends %.1f s before the recording",
			end.Sub(start).Seconds()-float64(wr.written.Load())/float64(o.FPS)))
	}
	encErr := enc.finish(exitGrace)
	meta.EncoderKilled = stuck
	switch {
	case stuck:
		// killed here: its exit status says nothing more
	case meta.Ended == "ffmpeg failed" || encErr != nil:
		if meta.Ended == "ffmpeg failed" || !strings.Contains(encErr.Error(), "did not finish") {
			meta.Ended = "ffmpeg failed"
		}
		if encErr == nil && wr.finished() {
			encErr = wr.err
		}
		runErr = errors.Join(runErr, encErr)
	case wr.finished() && wr.err != nil:
		runErr = errors.Join(runErr, wr.err)
	}
	select { // a capture call that ignores its context is not waited for long
	case <-capDone:
	case <-time.After(time.Second):
	}
	fill(&meta, caps, q, wr, end.Sub(start))
	if runErr == nil {
		runErr = logErr
	}
	if runErr != nil {
		meta.Error = runErr.Error()
	}
	if err := writeJSON(metaPath, meta); err != nil && runErr == nil {
		runErr = err
	}
	return meta, runErr
}

// fill sets meta's counts as they stand after seconds of recording.
func fill(meta *Meta, caps *captures, q *frameQueue, wr *writer, seconds time.Duration) {
	meta.Seconds = seconds.Seconds()
	meta.Frames = int(wr.written.Load())
	meta.VideoSeconds = float64(meta.Frames) / float64(meta.FPS)
	slots, behind := q.counts()
	meta.FramesBehind = behind
	meta.FramesCut = 0
	if wr.finished() {
		meta.FramesCut = slots - meta.Frames
	}
	n, took := caps.stats()
	meta.Captures = n
	if n > 0 {
		meta.CaptureMS = float64(took.Microseconds()) / 1e3 / float64(n)
	}
	if meta.Seconds > 0 {
		meta.CaptureFPS = float64(n) / meta.Seconds
	}
}

// checkStall notes a stretch without a new capture once it lasts
// StallAfter, and records it in meta when a capture comes again.
func checkStall(stall *Stall, caps *captures, due, start time.Time, meta *Meta, note func(string)) *Stall {
	last := caps.newest()
	if stall != nil {
		if last.t1.Sub(start).Seconds() > stall.T {
			closeStall(stall, caps, last.t1, start, meta)
			note(fmt.Sprintf("captures again after %.1f s without one", meta.Stalls[len(meta.Stalls)-1].Seconds))
			return nil
		}
		return stall
	}
	if due.Sub(last.t1) < StallAfter {
		return nil
	}
	reason := "the capture did not return"
	if err := caps.failing(); err != nil {
		reason = err.Error()
	}
	note(fmt.Sprintf("no new capture for %.1f s (%s): the video repeats the last one", due.Sub(last.t1).Seconds(), reason))
	return &Stall{T: last.t1.Sub(start).Seconds(), Reason: reason}
}

func closeStall(stall *Stall, caps *captures, until, start time.Time, meta *Meta) {
	stall.Seconds = until.Sub(start).Seconds() - stall.T
	if err := caps.failing(); err != nil && stall.Reason == "the capture did not return" {
		stall.Reason = err.Error()
	}
	meta.Stalls = append(meta.Stalls, *stall)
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
