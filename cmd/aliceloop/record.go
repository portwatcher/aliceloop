package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/record"
	"github.com/portwatcher/aliceloop/pkg/stopkey"
)

const recordUsage = "usage: aliceloop record --window TITLE [--out DIR] [--fps 20] [--seconds N] [--countdown 3] [--encoder h264_nvenc|libx264]"

// recordCommand records the player's own play: the game window as a video
// and every key and mouse input with its time (docs/record.md). It sends
// no input. The stop hotkey or Ctrl+C ends it.
func recordCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	out := fs.String("out", "", "recording directory (default ~/.aliceloop/recordings/TIME)")
	fps := fs.Int("fps", 20, "video frames a second")
	seconds := fs.Float64("seconds", 0, "stop after this long (0: at the stop hotkey or Ctrl+C)")
	encoder := fs.String("encoder", "", "ffmpeg video codec (default h264_nvenc when it encodes on this machine, else libx264)")
	countdown := fs.Int("countdown", 3, "seconds of short beeps before the recording starts (0: none), to switch to the game")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 || *window == "" || *fps < 1 || *fps > 60 || *seconds < 0 || *countdown < 0 || *countdown > 30 {
		return errors.New(recordUsage)
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("record: ffmpeg is not on PATH; it encodes the video")
	}
	needs, err := win32.NeedsElevation(*window)
	if err != nil {
		return fmt.Errorf("record: window %q: %w", *window, err)
	}
	if needs {
		return errors.New("record: the game runs as administrator, and Windows shows its keys and mouse only to a program at " +
			"the same level: run aliceloop record from an administrator PowerShell")
	}
	view, err := win32.NewViewer(*window)
	if err != nil {
		return err
	}
	key, err := stopkey.Parse(c.StopHotkey)
	if err != nil {
		return err
	}
	rctx, release := stopkey.Watch(ctx, key, func(s string) { fmt.Fprintln(stdout, s) })
	defer release()
	dir := *out
	if dir == "" {
		dir = filepath.Join(config.HomeDir(), "recordings", time.Now().Format("20060102-150405"))
	}
	stop := "Ctrl+C"
	if !key.Off() {
		stop = key.Name + " or Ctrl+C"
	}
	// The player looks at the game, not at this window: short beeps count
	// down, a long high one says the recording runs, two low ones that it
	// has stopped and its files are written.
	for i := *countdown; i > 0; i-- {
		fmt.Fprintf(stdout, "recording starts in %d s\n", i)
		win32.Beep(880, 120)
		select {
		case <-rctx.Done():
			return nil
		case <-time.After(880 * time.Millisecond):
		}
	}
	fmt.Fprintf(stdout, "recording %q into %s at %d fps; press %s to stop\n", *window, dir, *fps, stop)
	meta, err := record.Run(rctx, view, record.Options{Dir: dir, FPS: *fps, Duration: time.Duration(*seconds * float64(time.Second)),
		FFmpeg: ffmpeg, Encoder: *encoder, Window: *window, Note: func(s string) { fmt.Fprintln(stdout, s) },
		OnStart: func() { win32.Beep(1320, 500) }})
	win32.Beep(440, 200)
	time.Sleep(80 * time.Millisecond)
	win32.Beep(440, 200)
	for _, line := range recordSummary(meta, dir) {
		fmt.Fprintln(stdout, line)
	}
	return err
}

// recordSummary is what the command says about a finished recording.
func recordSummary(meta record.Meta, dir string) []string {
	if meta.Frames == 0 {
		return nil
	}
	out := []string{fmt.Sprintf("%.1f s: %d frames (%.1f s of video, %dx%d, %s), the window captured %.1f times a second (%.0f ms each), %d inputs; %s",
		meta.Seconds, meta.Frames, meta.VideoSeconds, meta.Size[0], meta.Size[1], meta.Encoder, meta.CaptureFPS, meta.CaptureMS, meta.Inputs, dir)}
	if meta.CaptureFPS < float64(meta.FPS)*0.8 {
		out = append(out, fmt.Sprintf("the capture was slower than %d fps: frames repeat; a lower --fps wastes less", meta.FPS))
	}
	if meta.FramesBehind > 0 || meta.FramesCut > 0 {
		out = append(out, fmt.Sprintf("the encoder (%s) could not keep up: %d frames repeat an older capture, %d were cut at the stop; "+
			"a lower --fps or another --encoder helps", meta.Encoder, meta.FramesBehind, meta.FramesCut))
	}
	stalled := 0.0
	for _, s := range meta.Stalls {
		stalled += s.Seconds
	}
	if len(meta.Stalls) > 0 {
		out = append(out, fmt.Sprintf("%d stretches (%.1f s) without a new capture, the window minimised or not drawing: see stalls in meta.json",
			len(meta.Stalls), stalled))
	}
	if meta.Unfocused > 0 {
		out = append(out, fmt.Sprintf("%d inputs while the game was not in the foreground were not recorded", meta.Unfocused))
	}
	return out
}
