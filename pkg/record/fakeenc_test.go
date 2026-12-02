package record

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary is also the fake ffmpeg: run with RECORD_FAKE_ENCODER
// set, it acts as the mode says instead of running the tests.
func TestMain(m *testing.M) {
	if mode := os.Getenv("RECORD_FAKE_ENCODER"); mode != "" {
		os.Exit(fakeEncoder(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeEncoder modes: "ok" reads every frame and writes the capture number
// each one carries (its first 4 bytes) as a line of the output file;
// "slow" does so taking RECORD_FAKE_DELAY per frame; "die" reads three
// frames, stops reading, complains on stderr and exits 1; "hang" never
// reads; "slowexit" reads everything and then takes 30 s to exit.
// -encoders lists h264_nvenc when RECORD_FAKE_NVENC is set, and an NVENC
// encode succeeds only when it is "works".
func fakeEncoder(mode string, args []string) int {
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "-encoders") {
		fmt.Println(" V..... libx264  H.264")
		if os.Getenv("RECORD_FAKE_NVENC") != "" {
			fmt.Println(" V....D h264_nvenc  NVIDIA NVENC H.264 encoder")
		}
		return 0
	}
	if strings.Contains(joined, "lavfi") {
		if os.Getenv("RECORD_FAKE_NVENC") == "works" {
			return 0
		}
		fmt.Fprintln(os.Stderr, "Cannot load libcuda.so.1")
		return 1
	}
	var w, h int
	for i, a := range args {
		if a == "-s" {
			fmt.Sscanf(args[i+1], "%dx%d", &w, &h)
		}
	}
	out, err := os.Create(args[len(args)-1])
	if err != nil {
		return 2
	}
	defer out.Close()
	if mode == "hang" {
		time.Sleep(time.Minute)
		return 0
	}
	delay, _ := time.ParseDuration(os.Getenv("RECORD_FAKE_DELAY"))
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	frame := make([]byte, w*h*4)
	for n := 0; ; n++ {
		if mode == "die" && n == 3 {
			os.Stdin.Close()
			for i := 0; i < 50; i++ {
				fmt.Fprintf(os.Stderr, "encoder error line %d\n", i)
			}
			return 1
		}
		if _, err := io.ReadFull(in, frame); err != nil {
			break
		}
		fmt.Fprintln(out, binary.LittleEndian.Uint32(frame))
		time.Sleep(delay)
	}
	if mode == "slowexit" {
		time.Sleep(30 * time.Second)
	}
	return 0
}

// useFakeEncoder makes Run's ffmpeg the test binary in mode.
func useFakeEncoder(t *testing.T, mode string) string {
	t.Helper()
	t.Setenv("RECORD_FAKE_ENCODER", mode)
	// a race-detector build otherwise sleeps a second before it exits
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// shorten sets the recording's grace periods for a test.
func shorten(t *testing.T) {
	t.Helper()
	old := []time.Duration{StallAfter, failAfter, flushEvery, drainGrace, writeGrace, exitGrace}
	StallAfter, failAfter, flushEvery = 300*time.Millisecond, 300*time.Millisecond, 100*time.Millisecond
	drainGrace, writeGrace, exitGrace = 300*time.Millisecond, 300*time.Millisecond, time.Second
	t.Cleanup(func() {
		StallAfter, failAfter, flushEvery, drainGrace, writeGrace, exitGrace = old[0], old[1], old[2], old[3], old[4], old[5]
	})
}

// fakeSource captures w×h frames that carry their capture number in
// their first 4 bytes, taking delay; fail makes captures fail, and into
// captures into the buffer it is given (counting the new ones).
type fakeSource struct {
	mu        sync.Mutex
	w, h      int
	delay     time.Duration
	n         int
	fg        bool
	fail      error
	allocated int
}

func (f *fakeSource) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	return f.CaptureRawInto(ctx, nil)
}

func (f *fakeSource) CaptureRawInto(ctx context.Context, dst *image.RGBA) (*image.RGBA, error) {
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	if dst == nil || dst.Rect != image.Rect(0, 0, f.w, f.h) {
		dst = image.NewRGBA(image.Rect(0, 0, f.w, f.h))
		f.allocated++
	}
	f.n++
	binary.LittleEndian.PutUint32(dst.Pix, uint32(f.n))
	return dst, nil
}

func (f *fakeSource) Foreground() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fg
}

func (f *fakeSource) set(fn func(*fakeSource)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func noInput(func(Input)) (func(), error) { return func() {}, nil }
