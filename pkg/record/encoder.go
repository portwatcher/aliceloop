package record

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// encoder is the ffmpeg process that encodes the raw frames written to its
// stdin. It runs in a process group of its own (proc_*.go): Ctrl+C in the
// terminal reaches the recorder, which stops it by closing stdin, and not
// ffmpeg, which would exit 255 and turn a normal stop into an error.
type encoder struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tail
	done   chan struct{} // closed once Wait returned (the process exited, stderr read)
	err    error         // Wait's result, read after done
}

func startEncoder(ffmpeg string, args []string) (*encoder, error) {
	cmd := exec.Command(ffmpeg, args...)
	ownProcessGroup(cmd)
	e := &encoder{cmd: cmd, stderr: &tail{max: 4 << 10}, done: make(chan struct{})}
	cmd.Stderr = e.stderr
	// Wait returns at most this long after the process exited even if
	// something else holds its stderr open.
	cmd.WaitDelay = 2 * time.Second
	var err error
	if e.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("record: ffmpeg: %w", err)
	}
	go func() {
		e.err = cmd.Wait()
		close(e.done)
	}()
	return e, nil
}

// exited reports whether the process has ended.
func (e *encoder) exited() bool {
	select {
	case <-e.done:
		return true
	default:
		return false
	}
}

func (e *encoder) kill() {
	if !e.exited() {
		_ = e.cmd.Process.Kill()
	}
}

// finish closes stdin, which ends ffmpeg's input and makes it write the
// rest of the file, and waits for it to exit: grace for a clean exit, then
// it is killed, which is an error (the file may lack its end). Its error,
// with what it said on stderr, is returned once it has exited and its
// stderr has been read to the end.
func (e *encoder) finish(grace time.Duration) error {
	_ = e.stdin.Close()
	select {
	case <-e.done:
	case <-time.After(grace):
		e.kill()
		select {
		case <-e.done:
		case <-time.After(3 * time.Second):
			return fmt.Errorf("record: ffmpeg did not exit after it was killed")
		}
		return fmt.Errorf("record: ffmpeg did not finish the video within %v after its input ended and was killed", grace)
	}
	return e.failure()
}

// failure is the exit's error, nil for a clean exit; only after done.
func (e *encoder) failure() error {
	if e.err == nil {
		return nil
	}
	msg := strings.TrimSpace(e.stderr.String())
	if msg == "" {
		return fmt.Errorf("record: ffmpeg exited: %v", e.err)
	}
	return fmt.Errorf("record: ffmpeg exited: %v: %s", e.err, msg)
}

// tail keeps the last max bytes written to it: ffmpeg's stderr, for the
// error that reports why it stopped.
type tail struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// evenSize is the video's size: H.264 in 4:2:0 needs even dimensions, so
// an odd width or height gets one black column or row, on the right or at
// the bottom (padded, not cropped: every captured pixel stays, at its
// place, and frame coordinates stay those of the window).
func evenSize(w, h int) (int, int) { return w + w%2, h + h%2 }

// encodeArgs reads raw RGBA frames of w×h on stdin at fps and writes an
// H.264 video, padded to even dimensions: near-lossless, for feature
// matching.
func encodeArgs(w, h, fps int, encoder, out string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgba",
		"-s", fmt.Sprintf("%dx%d", w, h), "-r", fmt.Sprint(fps), "-i", "-"}
	if vw, vh := evenSize(w, h); vw != w || vh != h {
		args = append(args, "-vf", fmt.Sprintf("pad=%d:%d:0:0:black", vw, vh))
	}
	args = append(args, "-c:v", encoder)
	if encoder == "h264_nvenc" {
		args = append(args, "-preset", "p5", "-rc", "vbr", "-cq", "18", "-b:v", "0")
	} else {
		args = append(args, "-preset", "veryfast", "-crf", "17")
	}
	return append(args, "-pix_fmt", "yuv420p", out)
}

// pickEncoder is h264_nvenc when this machine can encode with it (an
// NVIDIA GPU encodes a 1440p stream without slowing the game), else
// libx264. Stock ffmpeg builds list h264_nvenc without a GPU or driver to
// run it, so a listed NVENC must also encode a few tiny frames first.
func pickEncoder(ffmpeg string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders").Output()
	if err != nil || !strings.Contains(string(out), "h264_nvenc") {
		return "libx264"
	}
	probe := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi",
		"-i", "color=c=black:s=256x256:r=20", "-frames:v", "3", "-c:v", "h264_nvenc", "-f", "null", "-")
	if err := probe.Run(); err != nil {
		return "libx264"
	}
	return "h264_nvenc"
}

// errEncoderStopped is the writer's error once the encoder no longer
// takes frames.
var errEncoderStopped = errors.New("record: ffmpeg stopped taking frames")
