package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// scriptedIO serves, per node, its scripted observations in order (the
// last repeats) after a delay per frame, and logs the inputs.
type scriptedIO struct {
	script     map[string][]node.Observation
	delay      time.Duration
	macroDelay time.Duration

	mu       sync.Mutex
	served   map[string]int
	log      []string
	reflexes []reflexEvidence
	frames   int // reflex frames received
	recorded int // record_ms frames received
}

func (f *scriptedIO) observe(nodes []string) (macroFrame, error) {
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.served == nil {
		f.served = map[string]int{}
	}
	frame := macroFrame{nodes: map[string]node.Observation{}, width: 1600, img: image.NewRGBA(image.Rect(0, 0, 4, 4))}
	for _, n := range nodes {
		seq := f.script[n]
		if len(seq) > 0 {
			frame.nodes[n] = seq[min(f.served[n], len(seq)-1)]
		} else {
			frame.nodes[n] = node.Observation{}
		}
		f.served[n]++
	}
	frame.at = time.Now()
	return frame, nil
}

func (f *scriptedIO) macro(ctx context.Context, steps []node.MacroStep) error {
	f.logf("macro %d", len(steps))
	return bridge.Wait(ctx, f.macroDelay)
}

func (f *scriptedIO) tap(_ context.Context, key, _ int) error {
	f.logf("tap %d", key)
	return nil
}

func (f *scriptedIO) move(_ context.Context, dx, _ int) error {
	f.logf("move %d", dx)
	return nil
}

func (f *scriptedIO) reflex(r reflexEvidence, img image.Image) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reflexes = append(f.reflexes, r)
	if img != nil {
		f.frames++
	}
}

func (f *scriptedIO) record(_ int, img image.Image) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if img != nil {
		f.recorded++
	}
}

func (f *scriptedIO) logf(format string, a ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf(format, a...))
}

func (f *scriptedIO) entries() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, ",")
}

var (
	hit  = node.Observation{Hit: true, Boxes: []node.Box{{X: 0, Y: 0, W: 4, H: 4}}}
	miss = node.Observation{}
)

func TestObservedMacroRepeatsWithAFrameBetweenRuns(t *testing.T) {
	io := &scriptedIO{script: map[string][]node.Observation{"Dlg": {miss}}, delay: 5 * time.Millisecond, macroDelay: 20 * time.Millisecond}
	e := 69
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &e}, {WaitMS: 10}}, Watch: []node.WatchItem{{Node: "Dlg"}}, Repeat: 3})
	out, err := m.run(context.Background())
	if err != nil || out.Runs != 3 || out.Interrupted != "" || io.entries() != "macro 2,macro 2,macro 2" || out.Frames < 2 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
}

func TestObservedMacroStopsOnAWatchHit(t *testing.T) {
	io := &scriptedIO{script: map[string][]node.Observation{"Dlg": {miss, hit}}, delay: 5 * time.Millisecond, macroDelay: 2 * time.Second}
	e := 69
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &e}}, Watch: []node.WatchItem{{Node: "Dlg"}}, Repeat: 5})
	start := time.Now()
	out, err := m.run(context.Background())
	if err != nil || out.Interrupted != "Dlg" || out.Runs != 0 || time.Since(start) > time.Second {
		t.Fatalf("%+v %v after %s", out, err, time.Since(start))
	}
}

func TestObservedMacroReflexTapsOncePerCooldown(t *testing.T) {
	io := &scriptedIO{script: map[string][]node.Observation{"Flash": {hit}}, delay: 2 * time.Millisecond, macroDelay: 100 * time.Millisecond}
	e, space := 69, 32
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &e}}, Watch: []node.WatchItem{{Node: "Flash", Key: &space, CooldownMS: 5000}}})
	out, err := m.run(context.Background())
	if err != nil || strings.Count(io.entries(), "tap 32") != 1 || out.Reflexes["Flash"] != 1 || out.Runs != 1 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
	if len(io.reflexes) != 1 || io.frames != 1 || io.reflexes[0].Node != "Flash" || io.reflexes[0].Key != 32 {
		t.Fatalf("reflex evidence %+v, %d frames", io.reflexes, io.frames)
	}
}

// A min_rise item taps on a rise over the previous frame, not on a colour
// that stands: the first frame sets the baseline, a standing glow is held
// back, and a below-threshold count still moves the baseline.
func TestObservedMacroMinRiseTapsOnAFlashNotAStandingColour(t *testing.T) {
	gold := func(hit bool, count int) node.Observation {
		o := node.Observation{Hit: hit, Count: count}
		if hit {
			o.Boxes = []node.Box{{X: 320, Y: 144, W: 640, H: 396}}
		}
		return o
	}
	// Baseline hit (held), standing glow (held), fade below threshold,
	// a flash (tap), the flash standing (held).
	seq := []node.Observation{gold(true, 7000), gold(true, 7200), gold(false, 1000), gold(true, 9000), gold(true, 9100)}
	io := &scriptedIO{script: map[string][]node.Observation{"Gold": seq}, delay: 5 * time.Millisecond, macroDelay: 150 * time.Millisecond}
	e, space := 69, 32
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &e}}, Watch: []node.WatchItem{{Node: "Gold", Key: &space, MinRise: 1500}}})
	out, err := m.run(context.Background())
	if err != nil || strings.Count(io.entries(), "tap 32") != 1 || out.Reflexes["Gold"] != 1 || out.Held["Gold"] < 3 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
	if r := io.reflexes[0]; r.Count != 9000 || r.Previous != 1000 || len(r.Boxes) != 1 {
		t.Fatalf("reflex evidence %+v", r)
	}
}

// record_ms saves a frame that often while the macro runs: a 400 ms macro
// observed every 10 ms and recorded every 100 ms saves four or five frames,
// never one per frame.
func TestObservedMacroRecordsFramesAtAnInterval(t *testing.T) {
	io := &scriptedIO{delay: 10 * time.Millisecond, macroDelay: 400 * time.Millisecond}
	in := node.Input{Macro: []node.MacroStep{{WaitMS: 400}}, RecordMS: 100}
	out, err := newObservedMacro(io, in).run(context.Background())
	if err != nil || out.Recorded < 3 || out.Recorded > 6 || io.recorded != out.Recorded || out.Frames < 2*out.Recorded {
		t.Fatalf("%+v %v, %d frames received", out, err, io.recorded)
	}
}

// Reflex frames are capped per macro; the reflexes past the cap are still
// recorded, without a frame.
func TestObservedMacroCapsReflexFrames(t *testing.T) {
	io := &scriptedIO{script: map[string][]node.Observation{"Flash": {hit}}, delay: 2 * time.Millisecond, macroDelay: 200 * time.Millisecond}
	e, space := 69, 32
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &e}}, Watch: []node.WatchItem{{Node: "Flash", Key: &space}}})
	out, err := m.run(context.Background())
	if err != nil || out.Reflexes["Flash"] <= node.MaxReflexFrames {
		t.Fatalf("%+v %v", out, err)
	}
	if len(io.reflexes) != out.Reflexes["Flash"] || io.frames != node.MaxReflexFrames {
		t.Fatalf("%d reflexes recorded, %d frames, outcome %+v", len(io.reflexes), io.frames, out)
	}
}

func TestObservedMacroUntilWaitsRetriesAndFails(t *testing.T) {
	three := 51
	io := &scriptedIO{script: map[string][]node.Observation{"Cur3": {miss, miss, hit}}, delay: 5 * time.Millisecond}
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &three, Until: "Cur3"}}})
	out, err := m.run(context.Background())
	if err != nil || io.entries() != "tap 51" || out.Runs != 1 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
	// Never observed: a tap per retry, then the macro fails.
	io = &scriptedIO{script: map[string][]node.Observation{"Cur3": {miss}}, delay: 2 * time.Millisecond}
	m = newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Key: &three, Until: "Cur3", UntilMS: 150, RetryMS: 50}}, Repeat: 2})
	out, err = m.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Cur3") || strings.Count(io.entries(), "tap 51") < 2 || out.Runs != 0 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
}

func TestObservedMacroAimsAtTheNearestBox(t *testing.T) {
	// Boxes centred at 1100 (300 right of centre) and 220: the nearer one
	// is aimed at with gain 0.3, then a box 20 px off is within tolerance.
	far := node.Observation{Hit: true, Boxes: []node.Box{{X: 1080, Y: 180, W: 40, H: 6}, {X: 200, Y: 180, W: 40, H: 6}}}
	near := node.Observation{Hit: true, Boxes: []node.Box{{X: 800, Y: 180, W: 40, H: 6}}}
	io := &scriptedIO{script: map[string][]node.Observation{"Enemy": {far, near}}, delay: 5 * time.Millisecond}
	m := newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Aim: "Enemy"}}})
	out, err := m.run(context.Background())
	if err != nil || io.entries() != "move 90" || len(out.Aimed) != 1 || out.Aimed[0] != 20 {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
	// No box: a sweep per frame until the budget ends, recorded as unseen;
	// the macro goes on.
	io = &scriptedIO{script: map[string][]node.Observation{"Enemy": {miss}}, delay: 5 * time.Millisecond}
	e := 69
	m = newObservedMacro(io, node.Input{Macro: []node.MacroStep{{Aim: "Enemy", AimMS: 60}, {Key: &e}}})
	out, err = m.run(context.Background())
	if err != nil || !strings.Contains(io.entries(), "move 300") || !strings.HasSuffix(io.entries(), "macro 1") || len(out.Aimed) != 1 || out.Aimed[0] != AimUnseen {
		t.Fatalf("%+v %v %s", out, err, io.entries())
	}
}

// postLog is a controller-side input that logs its events with their time.
type postLog struct {
	mu  sync.Mutex
	log []string
	at  []time.Time
}

func (p *postLog) add(s string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.log = append(p.log, s)
	p.at = append(p.at, time.Now())
	return nil
}
func (p *postLog) keyDown(code int) error   { return p.add(fmt.Sprintf("down %d", code)) }
func (p *postLog) keyUp(code int) error     { return p.add(fmt.Sprintf("up %d", code)) }
func (p *postLog) moveRel(dx, dy int) error { return p.add(fmt.Sprintf("move %d,%d", dx, dy)) }

// Without driver hooks a macro goes through the task controller's own
// events: a tap is a short down/up, a hold a longer one, a wait sends
// nothing, and a cancelled hold still releases its key.
func TestMacroStepsThroughTheControllerHoldWithDownAndUp(t *testing.T) {
	p := &postLog{}
	e, one := 69, 1
	if err := runMacroSteps(context.Background(), p, []node.MacroStep{{Key: &e}, {WaitMS: 30}, {Key: &one, HoldMS: 60}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"down 69", "up 69", "down 1", "up 1"}
	if strings.Join(p.log, ";") != strings.Join(want, ";") {
		t.Fatalf("events %v", p.log)
	}
	if tap := p.at[1].Sub(p.at[0]); tap < time.Duration(node.MacroTapMS)*time.Millisecond {
		t.Fatalf("tap lasted %v", tap)
	}
	if gap := p.at[2].Sub(p.at[1]); gap < 30*time.Millisecond {
		t.Fatalf("wait lasted %v", gap)
	}
	if hold := p.at[3].Sub(p.at[2]); hold < 60*time.Millisecond {
		t.Fatalf("hold lasted %v", hold)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := holdThrough(ctx, p, 1, 5000)
	if !errors.Is(err, context.Canceled) || p.log[len(p.log)-1] != "up 1" {
		t.Fatalf("cancelled hold: %v %v", err, p.log)
	}
}

// A watch item with every_ms runs on a frame only once that long has
// passed; the other watch items still run on every frame.
func TestObservedMacroThrottlesAWatchNode(t *testing.T) {
	io := &scriptedIO{delay: 20 * time.Millisecond, macroDelay: 300 * time.Millisecond}
	in := node.Input{Macro: []node.MacroStep{{WaitMS: 300}}, Watch: []node.WatchItem{{Node: "Dlg", EveryMS: 1000}, {Node: "Red"}}}
	if _, err := newObservedMacro(io, in).run(context.Background()); err != nil {
		t.Fatal(err)
	}
	io.mu.Lock()
	defer io.mu.Unlock()
	if io.served["Dlg"] != 1 || io.served["Red"] < 4 {
		t.Fatalf("Dlg ran %d times, Red %d times", io.served["Dlg"], io.served["Red"])
	}
}
