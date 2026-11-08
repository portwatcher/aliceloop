package record

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func rawKeyboard(vk, flags uint16) []byte {
	b := make([]byte, rawHeader+16)
	binary.LittleEndian.PutUint32(b[0:], rimTypeKbd)
	binary.LittleEndian.PutUint16(b[rawHeader+2:], flags)
	binary.LittleEndian.PutUint16(b[rawHeader+6:], vk)
	return b
}

func rawMouse(flags, buttons uint16, data int16, dx, dy int32) []byte {
	b := make([]byte, rawHeader+24)
	binary.LittleEndian.PutUint32(b[0:], rimTypeMse)
	m := b[rawHeader:]
	binary.LittleEndian.PutUint16(m[0:], flags)
	binary.LittleEndian.PutUint16(m[4:], buttons)
	binary.LittleEndian.PutUint16(m[6:], uint16(data))
	binary.LittleEndian.PutUint32(m[12:], uint32(dx))
	binary.LittleEndian.PutUint32(m[16:], uint32(dy))
	return b
}

func TestRawInputReadsKeysButtonsWheelAndMoves(t *testing.T) {
	at := time.Unix(10, 0)
	for name, c := range map[string]struct {
		b        []byte
		want     []Input
		absolute bool
	}{
		"W down":        {rawKeyboard('W', 0), []Input{{At: at, Key: "W", Down: true}}, false},
		"V up":          {rawKeyboard('V', riKeyBreak), []Input{{At: at, Key: "V"}}, false},
		"left shift":    {rawKeyboard(0x10, 0), []Input{{At: at, Key: "SHIFT", Down: true}}, false},
		"F12":           {rawKeyboard(0x7B, 0), []Input{{At: at, Key: "F12", Down: true}}, false},
		"escape prefix": {rawKeyboard(0xFF, 0), nil, false},
		"move":          {rawMouse(0, 0, 0, -7, 3), []Input{{At: at, DX: -7, DY: 3}}, false},
		"right click and a move": {rawMouse(0, 0x0004, 0, 2, 0),
			[]Input{{At: at, DX: 2}, {At: at, Key: "RMB", Down: true}}, false},
		"wheel down":     {rawMouse(0, riMouseWhl, -120, 0, 0), []Input{{At: at, Wheel: -120}}, false},
		"absolute":       {rawMouse(mouseMoveAb, 0, 0, 30000, 20000), nil, true},
		"left up, x1 up": {rawMouse(0, 0x0002|0x0080, 0, 0, 0), []Input{{At: at, Key: "LMB"}, {At: at, Key: "X1"}}, false},
	} {
		got, absolute, err := parseRaw(c.b, at)
		if err != nil || absolute != c.absolute || len(got) != len(c.want) {
			t.Errorf("%s: %+v absolute %v err %v", name, got, absolute, err)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %+v, want %+v", name, got[i], c.want[i])
			}
		}
	}
	if _, _, err := parseRaw(make([]byte, 10), at); err == nil {
		t.Error("a short report parsed")
	}
}

func events(t *testing.T, b []byte) []Event {
	t.Helper()
	var out []Event
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// A held key is written once, moves are summed per 10 ms before the key
// that follows them, and the log ends with nothing held.
func TestInputLogWritesChangesAndSumsMoves(t *testing.T) {
	var b bytes.Buffer
	t0 := time.Unix(100, 0)
	l := newInputLog(&b, t0)
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }
	for _, in := range []Input{
		{At: ms(0), Key: "W", Down: true},
		{At: ms(30), Key: "W", Down: true}, // auto-repeat
		{At: ms(40), DX: 3, DY: 1},
		{At: ms(44), DX: 2},
		{At: ms(52), DX: -1, DY: 1}, // a new 10 ms sum
		{At: ms(55), Key: "V", Down: true},
		{At: ms(60), Key: "V", Down: false},
		{At: ms(70), Wheel: 120},
		{At: ms(80), Key: "Q", Down: false}, // released, never pressed here
	} {
		if err := l.add(in); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.close(ms(1000)); err != nil {
		t.Fatal(err)
	}
	got := events(t, b.Bytes())
	var lines []string
	for _, e := range got {
		switch {
		case e.Move != nil:
			lines = append(lines, "move")
		case e.Key != "":
			lines = append(lines, e.Key+map[bool]string{true: "+", false: "-"}[*e.Down])
		case e.Wheel != 0:
			lines = append(lines, "wheel")
		}
	}
	if strings.Join(lines, " ") != "W+ move move V+ V- wheel W-" {
		t.Fatalf("%v", lines)
	}
	if got[1].T != 0.04 || *got[1].Move != [2]int{5, 1} || got[2].T != 0.052 || got[6].T != 1 {
		t.Fatalf("%+v %+v %+v", got[1], got[2], got[6])
	}
}

type fakeWindow struct {
	mu sync.Mutex
	n  int
	fg bool
}

func (f *fakeWindow) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = byte(f.n * 9)
	}
	return img, ctx.Err()
}

func (f *fakeWindow) Foreground() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fg
}

// A short recording through the real ffmpeg: a video, a frame per 1/fps
// of wall time (repeats where the capture was slower), the inputs on the
// same clock and the window's focus.
func TestRecordingWritesVideoFramesAndInputs(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not on PATH")
	}
	dir := t.TempDir()
	win := &fakeWindow{fg: true}
	listenFake := func(emit func(Input)) (func(), error) {
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			emit(Input{At: time.Now(), Key: "W", Down: true})
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
					emit(Input{At: time.Now(), DX: 1})
					if i == 40 {
						win.mu.Lock()
						win.fg = false
						win.mu.Unlock()
					}
				}
			}
		}()
		return func() { close(stop); <-done }, nil
	}
	meta, err := Run(context.Background(), win, Options{Dir: dir, FPS: 25, Duration: 1200 * time.Millisecond, FFmpeg: ffmpeg,
		Encoder: "libx264", Listen: listenFake, Window: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Ended != "duration" || meta.Size != [2]int{64, 48} || meta.Frames < 28 || meta.Frames > 32 || meta.Captures < 10 {
		t.Fatalf("%+v", meta)
	}
	if st, err := os.Stat(filepath.Join(dir, "video.mkv")); err != nil || st.Size() == 0 {
		t.Fatalf("video: %v", err)
	}
	csv, _ := os.ReadFile(filepath.Join(dir, "frames.csv"))
	if rows := strings.Count(string(csv), "\n"); rows != meta.Frames+1 {
		t.Fatalf("frames.csv has %d rows for %d frames", rows, meta.Frames)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "inputs.jsonl"))
	ev := events(t, raw)
	var focus []bool
	moved, last := 0, ev[len(ev)-1]
	for _, e := range ev {
		if e.Focus != nil {
			focus = append(focus, *e.Focus)
		}
		if e.Move != nil {
			moved += e.Move[0]
		}
	}
	if len(focus) != 2 || !focus[0] || focus[1] || moved < 100 || last.Key != "W" || *last.Down {
		t.Fatalf("focus %v, moved %d, last %+v", focus, moved, last)
	}
}
