package record

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// framesOf reads frames.csv and the fake encoder's output, and checks that
// they are the same video: row n is frame n and shows the capture the
// encoder got, and no frame shows a capture that returned after its time.
func framesOf(t *testing.T, dir string, meta Meta) [][]float64 {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "frames.csv"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != framesHeader || len(rows)-1 != meta.Frames {
		t.Fatalf("frames.csv: header %v, %d rows for %d frames", rows[0], len(rows)-1, meta.Frames)
	}
	video, _ := os.ReadFile(filepath.Join(dir, "video.mkv"))
	encoded := strings.Fields(string(video))
	if len(encoded) != meta.Frames {
		t.Fatalf("the encoder got %d frames, meta says %d", len(encoded), meta.Frames)
	}
	var out [][]float64
	for i, r := range rows[1:] {
		var v []float64
		for _, c := range r {
			f, _ := strconv.ParseFloat(c, 64)
			v = append(v, f)
		}
		if int(v[0]) != i || r[2] != encoded[i] {
			t.Fatalf("row %d: %v, the encoder got capture %s", i, r, encoded[i])
		}
		if v[4] > v[1]+0.0001 || v[3] > v[4] {
			t.Fatalf("frame %d at %.4f s shows a capture taken %.4f–%.4f s", i, v[1], v[3], v[4])
		}
		out = append(out, v)
	}
	return out
}

func readMeta(t *testing.T, dir string) Meta {
	t.Helper()
	var m Meta
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A stop honoured promptly although the encoder is slower than the video's
// rate: frames repeat older captures instead of the clock slipping, the
// frames not encoded by the stop's grace are cut, and meta, frames.csv and
// the video agree.
func TestRunStopsPromptlyWithASlowEncoder(t *testing.T) {
	shorten(t)
	writeGrace = time.Second // the pipe takes 5 small frames at once, and drains them before taking more
	ffmpeg := useFakeEncoder(t, "slow")
	t.Setenv("RECORD_FAKE_DELAY", "70ms") // 14 frames a second for a 25 fps video
	dir := t.TempDir()
	src := &fakeSource{w: 64, h: 48, delay: 3 * time.Millisecond, fg: true}
	ctx, cancel := context.WithCancel(context.Background())
	var stopped time.Time
	go func() { time.Sleep(2 * time.Second); stopped = time.Now(); cancel() }()
	meta, err := Run(ctx, src, Options{Dir: dir, FPS: 25, FFmpeg: ffmpeg, Encoder: "x", Listen: noInput})
	late := time.Since(stopped)
	if err != nil {
		t.Fatal(err)
	}
	if late > 1200*time.Millisecond {
		t.Fatalf("the stop was honoured %v late", late)
	}
	if meta.Ended != "stopped" || meta.EncoderKilled || meta.FramesBehind == 0 || meta.FramesCut == 0 || meta.Seconds < 1.9 || meta.Seconds > 2.2 {
		t.Fatalf("%+v", meta)
	}
	if meta.VideoSeconds != float64(meta.Frames)/25 || meta.Frames+meta.FramesCut != int(meta.Seconds*25)+1 {
		t.Fatalf("frames %d + cut %d for %.2f s", meta.Frames, meta.FramesCut, meta.Seconds)
	}
	framesOf(t, dir, meta)
	if readMeta(t, dir).Frames != meta.Frames {
		t.Fatal("meta.json is not the returned meta")
	}
}

// Captures are paced to the video: about one per frame, not as many as the
// window gives, into reused buffers.
func TestRunPacesCapturesAndReusesBuffers(t *testing.T) {
	shorten(t)
	ffmpeg := useFakeEncoder(t, "ok")
	dir := t.TempDir()
	src := &fakeSource{w: 64, h: 48, delay: 2 * time.Millisecond, fg: true}
	meta, err := Run(context.Background(), src, Options{Dir: dir, FPS: 20, Duration: 1500 * time.Millisecond, FFmpeg: ffmpeg,
		Encoder: "x", Listen: noInput})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Ended != "duration" || meta.Frames != 31 || meta.FramesCut != 0 || meta.FramesBehind != 0 {
		t.Fatalf("%+v", meta)
	}
	if meta.Captures < 25 || meta.Captures > 36 {
		t.Fatalf("%d captures for 31 frames", meta.Captures)
	}
	if src.allocated > 10 {
		t.Fatalf("%d frame buffers allocated for %d captures", src.allocated, meta.Captures)
	}
	rows := framesOf(t, dir, meta)
	fresh := 0
	for _, r := range rows[1:] {
		if r[1]-r[4] < 0.05 { // shows a capture taken within the frame before
			fresh++
		}
	}
	if fresh < len(rows)*3/4 {
		t.Fatalf("only %d of %d frames show a capture from the frame before them", fresh, len(rows))
	}
}

// An encoder that dies is reported with what it said, after it exited.
func TestRunReportsAnEncoderThatDies(t *testing.T) {
	shorten(t)
	ffmpeg := useFakeEncoder(t, "die")
	dir := t.TempDir()
	src := &fakeSource{w: 64, h: 48, delay: 2 * time.Millisecond, fg: true}
	meta, err := Run(context.Background(), src, Options{Dir: dir, FPS: 25, Duration: 5 * time.Second, FFmpeg: ffmpeg, Encoder: "x", Listen: noInput})
	if err == nil || !strings.Contains(err.Error(), "exit status 1") || !strings.Contains(err.Error(), "encoder error line 49") {
		t.Fatalf("error %v", err)
	}
	if meta.Ended != "ffmpeg failed" || meta.Seconds > 2 {
		t.Fatalf("%+v", meta)
	}
	if m := readMeta(t, dir); m.Ended != "ffmpeg failed" || !strings.Contains(m.Error, "exit status 1") {
		t.Fatalf("meta.json %+v", m)
	}
}

// An encoder that stops reading does not hang the stop: it is killed.
func TestRunKillsAnEncoderThatStopsReading(t *testing.T) {
	shorten(t)
	ffmpeg := useFakeEncoder(t, "hang")
	dir := t.TempDir()
	src := &fakeSource{w: 320, h: 240, delay: 2 * time.Millisecond, fg: true}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	began := time.Now()
	meta, err := Run(ctx, src, Options{Dir: dir, FPS: 25, FFmpeg: ffmpeg, Encoder: "x", Listen: noInput})
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("Run took %v", took)
	}
	if err != nil || meta.Ended != "stopped" || meta.FramesCut == 0 || !meta.EncoderKilled {
		t.Fatalf("%+v %v", meta, err)
	}
}

// An encoder that does not finish the file in time after its input ended
// is killed and that is an error.
func TestRunKillsAnEncoderThatDoesNotExit(t *testing.T) {
	shorten(t)
	exitGrace = 300 * time.Millisecond
	ffmpeg := useFakeEncoder(t, "slowexit")
	src := &fakeSource{w: 64, h: 48, delay: 2 * time.Millisecond, fg: true}
	began := time.Now()
	_, err := Run(context.Background(), src, Options{Dir: t.TempDir(), FPS: 25, Duration: 300 * time.Millisecond,
		FFmpeg: ffmpeg, Encoder: "x", Listen: noInput})
	if time.Since(began) > 3*time.Second || err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("after %v: %v", time.Since(began), err)
	}
}

// A capture failing while the window has the foreground ends the
// recording; failing while it does not (alt-tabbed, minimised) is a stall
// that the video bridges with the last capture.
func TestRunEndsOnACaptureFailingInTheForegroundOnly(t *testing.T) {
	shorten(t)
	ffmpeg := useFakeEncoder(t, "ok")
	dir := t.TempDir()
	src := &fakeSource{w: 64, h: 48, delay: 2 * time.Millisecond, fg: true}
	var notes []string
	go func() {
		time.Sleep(300 * time.Millisecond)
		src.set(func(f *fakeSource) { f.fg, f.fail = false, errors.New("window is minimized") })
		time.Sleep(800 * time.Millisecond)
		src.set(func(f *fakeSource) { f.fg, f.fail = true, nil })
		time.Sleep(300 * time.Millisecond)
		src.set(func(f *fakeSource) { f.fail = errors.New("PrintWindow and BitBlt failed") })
	}()
	meta, err := Run(context.Background(), src, Options{Dir: dir, FPS: 20, Duration: 10 * time.Second, FFmpeg: ffmpeg, Encoder: "x",
		Listen: noInput, Note: func(s string) { notes = append(notes, s) }})
	if err == nil || !strings.Contains(err.Error(), "PrintWindow") || meta.Ended != "capture failed" || meta.Seconds > 3 {
		t.Fatalf("%+v %v", meta, err)
	}
	if len(meta.Stalls) == 0 || meta.Stalls[0].Reason != "window is minimized" || meta.Stalls[0].Seconds < 0.7 {
		t.Fatalf("stalls %+v, notes %q", meta.Stalls, notes)
	}
	framesOf(t, dir, meta)
}

// meta.json is there from the start and inputs.jsonl reaches the disk
// while the recording runs: a recorder killed hard loses little.
func TestRunWritesMetaAtTheStartAndFlushesInputs(t *testing.T) {
	shorten(t)
	ffmpeg := useFakeEncoder(t, "ok")
	dir := t.TempDir()
	src := &fakeSource{w: 64, h: 48, delay: 2 * time.Millisecond, fg: true}
	listen := func(emit func(Input)) (func(), error) {
		go func() {
			time.Sleep(100 * time.Millisecond)
			emit(Input{At: time.Now(), Key: "W", Down: true})
		}()
		return func() {}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	seen := make(chan string, 1)
	go func() {
		defer cancel()
		time.Sleep(400 * time.Millisecond)
		m := readMeta(t, dir)
		in, _ := os.ReadFile(filepath.Join(dir, "inputs.jsonl"))
		seen <- m.Ended + "|" + string(in)
	}()
	if _, err := Run(ctx, src, Options{Dir: dir, FPS: 20, FFmpeg: ffmpeg, Encoder: "x", Listen: listen}); err != nil {
		t.Fatal(err)
	}
	if s := <-seen; !strings.HasPrefix(s, "recording|") || !strings.Contains(s, `"key":"W"`) {
		t.Fatalf("mid-recording: %q", s)
	}
	in, _ := os.ReadFile(filepath.Join(dir, "inputs.jsonl"))
	if !strings.Contains(string(in), `"key":"W","down":false,"synth":"end"`) {
		t.Fatalf("inputs %s", in)
	}
}

func TestPickEncoderProbesNVENC(t *testing.T) {
	ffmpeg := useFakeEncoder(t, "ok")
	for nvenc, want := range map[string]string{"": "libx264", "listed": "libx264", "works": "h264_nvenc"} {
		t.Setenv("RECORD_FAKE_NVENC", nvenc)
		if got := pickEncoder(ffmpeg); got != want {
			t.Errorf("NVENC %q: %s, want %s", nvenc, got, want)
		}
	}
	if got := pickEncoder(filepath.Join(t.TempDir(), "no-ffmpeg")); got != "libx264" {
		t.Errorf("no ffmpeg: %s", got)
	}
}

func TestEncodeArgsPadOddSizes(t *testing.T) {
	odd := strings.Join(encodeArgs(65, 49, 20, "libx264", "v.mkv"), " ")
	if !strings.Contains(odd, "-s 65x49") || !strings.Contains(odd, "-vf pad=66:50:0:0:black") || !strings.Contains(odd, "-crf 17") {
		t.Fatal(odd)
	}
	even := strings.Join(encodeArgs(64, 48, 20, "h264_nvenc", "v.mkv"), " ")
	if strings.Contains(even, "pad=") || !strings.Contains(even, "-cq 18") || !strings.HasSuffix(even, "-pix_fmt yuv420p v.mkv") {
		t.Fatal(even)
	}
}
