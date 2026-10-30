package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// An observed macro (AliceRequire macro with watch, repeat, until or aim)
// runs its keys in their own goroutine through the session driver while
// Maa's callback thread, the only one that may use the Context, captures
// fresh frames and runs the recipe's recognitions on them: the watch
// nodes on every frame, and whatever an observed step asks for. The two
// sides meet on frames: a watch hit cancels the inputs; a step waits for a
// frame observed after its own key or move.
//
// A hold is a down event, a local wait and an up event, on the session's
// own driver and on Maa's controllers alike, so the captures go on while
// a key is down.

// macroFrame is one fresh frame with the requested nodes observed on it.
type macroFrame struct {
	nodes map[string]node.Observation
	width int
	// at is when the observation returned; a frame is "after" an input
	// when its observation returned after it.
	at time.Time
	// img is the captured frame, kept for a reflex's evidence.
	img image.Image
}

// macroIO is what an observed macro needs from the session.
type macroIO interface {
	observe(nodes []string) (macroFrame, error)
	macro(ctx context.Context, steps []node.MacroStep) error
	tap(ctx context.Context, key, holdMS int) error
	move(ctx context.Context, dx, dy int) error
	// reflex records a reflex with the frame that caused it.
	reflex(r reflexEvidence, img image.Image)
	// record saves one of the frames record_ms asks for.
	record(index int, img image.Image)
}

// reflexEvidence is what one reflex records: the watch node, the key it
// tapped, and the node's pixel count on that frame and the one before.
type reflexEvidence struct {
	Node     string     `json:"node"`
	Key      int        `json:"key"`
	Count    int        `json:"count,omitempty"`
	Previous int        `json:"previous,omitempty"`
	Boxes    []node.Box `json:"boxes,omitempty"`
}

// AimUnseen is the offset MacroOutcome.Aimed records when the aimed node
// never showed a box.
const AimUnseen = 1 << 20

var errMacroInterrupted = errors.New("macro interrupted by a watch")

type observedMacro struct {
	io macroIO
	in node.Input

	mu         sync.Mutex
	notify     chan struct{} // closed and replaced after every frame
	last       macroFrame
	wanted     map[string]int // nodes an observed step currently waits for
	outcome    node.MacroOutcome
	lastReflex map[string]time.Time
	// lastWatch is when each throttled watch node (every_ms) last ran.
	lastWatch map[string]time.Time
	// lastCount is each min_rise node's pixel count on the previous frame
	// it ran on.
	lastCount map[string]int
	// saved counts the reflex frames handed to the evidence; saving runs
	// beside the frames and finish waits for it.
	saved  int
	saving sync.WaitGroup
	// lastRecord is when record_ms last saved a frame; recorded counts them.
	lastRecord time.Time
	recorded   int
}

func newObservedMacro(io macroIO, in node.Input) *observedMacro {
	return &observedMacro{io: io, in: in, notify: make(chan struct{}), wanted: map[string]int{},
		outcome:    node.MacroOutcome{Reflexes: map[string]int{}, Held: map[string]int{}},
		lastReflex: map[string]time.Time{}, lastWatch: map[string]time.Time{}, lastCount: map[string]int{}}
}

// observedMacro runs the input's macro with its watch through this session:
// through the driver hooks when it has all three, otherwise through the
// task's controller.
func (c *Components) observedMacro(ctx *maa.Context, in node.Input) (node.MacroOutcome, error) {
	io := sessionIO{c: c, ctx: ctx}
	if c.Macro == nil || c.Hold == nil || c.Move == nil {
		ctrl, err := taskController(ctx)
		if err != nil {
			return node.MacroOutcome{}, err
		}
		io.post = controllerInput{ctrl}
	}
	return newObservedMacro(io, in).run(c.context())
}

// run observes until the inputs end or a watch stops them.
func (m *observedMacro) run(parent context.Context) (node.MacroOutcome, error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	done := make(chan error, 1)
	go func() { done <- m.inputs(ctx) }()
	for {
		select {
		case err := <-done:
			return m.finish(err)
		default:
		}
		frame, err := m.io.observe(m.nodes())
		if err != nil {
			// A failed capture is no hit; the inputs go on. Do not spin.
			select {
			case err := <-done:
				return m.finish(err)
			case <-ctx.Done():
				return m.finish(<-done)
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		if stop := m.watch(ctx, frame); stop != "" {
			cancel(fmt.Errorf("%w: %s", errMacroInterrupted, stop))
			<-done
			m.mu.Lock()
			m.outcome.Interrupted = stop
			m.mu.Unlock()
			return m.finish(nil)
		}
		m.publish(frame)
		m.record(frame)
	}
}

// record saves the frame when record_ms has passed since the last one
// saved, beside the frames like a reflex's, at most MaxRecordFrames per
// macro.
func (m *observedMacro) record(frame macroFrame) {
	if m.in.RecordMS == 0 || frame.img == nil || m.recorded >= node.MaxRecordFrames {
		return
	}
	if !m.lastRecord.IsZero() && frame.at.Sub(m.lastRecord) < time.Duration(m.in.RecordMS)*time.Millisecond {
		return
	}
	m.lastRecord = frame.at
	m.recorded++
	index := m.recorded
	m.mu.Lock()
	m.outcome.Recorded = index
	m.mu.Unlock()
	m.saving.Add(1)
	go func() {
		defer m.saving.Done()
		m.io.record(index, frame.img)
	}()
}

func (m *observedMacro) finish(err error) (node.MacroOutcome, error) {
	m.saving.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.outcome
	if len(out.Reflexes) == 0 {
		out.Reflexes = nil
	}
	if len(out.Held) == 0 {
		out.Held = nil
	}
	return out, err
}

// nodes lists what the next frame must carry: the watch (a throttled item
// only when its every_ms has passed) and the steps' current requests.
func (m *observedMacro) nodes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	now := time.Now()
	for _, w := range m.in.Watch {
		if seen[w.Node] {
			continue
		}
		if w.EveryMS > 0 {
			if last, ok := m.lastWatch[w.Node]; ok && now.Sub(last) < time.Duration(w.EveryMS)*time.Millisecond {
				continue
			}
			m.lastWatch[w.Node] = now
		}
		seen[w.Node] = true
		out = append(out, w.Node)
	}
	for n := range m.wanted {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// watch acts on the frame's watch hits: the first keyless hit stops the
// macro; a hit with a key taps it, once per cooldown. A throttled node
// absent from this frame is not a miss. A min_rise item's hit counts only
// when its pixel count rose over the previous frame's.
func (m *observedMacro) watch(ctx context.Context, frame macroFrame) string {
	previous := m.counts(frame)
	for _, w := range m.in.Watch {
		obs, ok := frame.nodes[w.Node]
		if !ok || !obs.Hit {
			continue
		}
		if w.MinRise > 0 {
			if before, seen := previous[w.Node]; !seen || obs.Count-before < w.MinRise {
				m.mu.Lock()
				m.outcome.Held[w.Node]++
				m.mu.Unlock()
				continue
			}
		}
		if w.Key == nil {
			return w.Node
		}
		now := time.Now()
		if last, ok := m.lastReflex[w.Node]; ok && now.Sub(last) < time.Duration(w.CooldownMS)*time.Millisecond {
			continue
		}
		m.lastReflex[w.Node] = now
		if err := m.io.tap(ctx, *w.Key, w.HoldMS); err == nil {
			m.mu.Lock()
			m.outcome.Reflexes[w.Node]++
			m.mu.Unlock()
			m.save(reflexEvidence{Node: w.Node, Key: *w.Key, Count: obs.Count, Previous: previous[w.Node], Boxes: obs.Boxes}, frame.img)
		}
	}
	return ""
}

// counts moves the min_rise nodes' baselines to this frame and returns
// the previous ones; a node first seen here has none.
func (m *observedMacro) counts(frame macroFrame) map[string]int {
	previous := map[string]int{}
	for _, w := range m.in.Watch {
		obs, ok := frame.nodes[w.Node]
		if w.MinRise == 0 || !ok {
			continue
		}
		if _, done := previous[w.Node]; done {
			continue
		}
		if before, seen := m.lastCount[w.Node]; seen {
			previous[w.Node] = before
		}
		m.lastCount[w.Node] = obs.Count
	}
	return previous
}

// save hands a reflex's frame to the evidence beside the frames, at most
// MaxReflexFrames per macro: a PNG takes longer than a frame.
func (m *observedMacro) save(r reflexEvidence, img image.Image) {
	if m.saved >= node.MaxReflexFrames {
		img = nil
	}
	if img != nil {
		m.saved++
	}
	m.saving.Add(1)
	go func() {
		defer m.saving.Done()
		m.io.reflex(r, img)
	}()
}

func (m *observedMacro) publish(frame macroFrame) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = frame
	m.outcome.Frames++
	close(m.notify)
	m.notify = make(chan struct{})
}

// await returns the first frame observed after since that carries the node
// (any frame when the node is empty), or timedOut at the deadline (none
// when zero).
func (m *observedMacro) await(ctx context.Context, name string, since, deadline time.Time) (frame macroFrame, timedOut bool, err error) {
	if name != "" {
		m.mu.Lock()
		m.wanted[name]++
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if m.wanted[name]--; m.wanted[name] <= 0 {
				delete(m.wanted, name)
			}
			m.mu.Unlock()
		}()
	}
	var timer <-chan time.Time
	if !deadline.IsZero() {
		t := time.NewTimer(time.Until(deadline))
		defer t.Stop()
		timer = t.C
	}
	for {
		m.mu.Lock()
		last, ch := m.last, m.notify
		m.mu.Unlock()
		if last.at.After(since) {
			if name == "" {
				return last, false, nil
			}
			if _, ok := last.nodes[name]; ok {
				return last, false, nil
			}
		}
		select {
		case <-ch:
		case <-timer:
			return macroFrame{}, true, nil
		case <-ctx.Done():
			return macroFrame{}, false, context.Cause(ctx)
		}
	}
}

// inputs runs the macro's repeats, a fresh frame between them.
func (m *observedMacro) inputs(ctx context.Context) error {
	for i := range max(m.in.Repeat, 1) {
		if i > 0 {
			if _, _, err := m.await(ctx, "", time.Now(), time.Time{}); err != nil {
				return err
			}
		}
		if err := m.steps(ctx); err != nil {
			return err
		}
		m.mu.Lock()
		m.outcome.Runs++
		m.mu.Unlock()
	}
	return nil
}

// steps sends one run: the timed steps between observed ones as segments
// through the driver's macro, the observed ones on their own frames.
func (m *observedMacro) steps(ctx context.Context) error {
	var segment []node.MacroStep
	flush := func() error {
		if len(segment) == 0 {
			return nil
		}
		err := m.io.macro(ctx, segment)
		segment = nil
		return err
	}
	for _, s := range m.in.Macro {
		if !s.Observed() {
			segment = append(segment, s)
			continue
		}
		if err := flush(); err != nil {
			return err
		}
		var err error
		if s.Aim != "" {
			err = m.aim(ctx, s)
		} else {
			err = m.until(ctx, s)
		}
		if err != nil {
			return err
		}
	}
	return flush()
}

// until taps the key and waits for its node on a later frame, tapping
// again every retry_ms; the macro fails after until_ms.
func (m *observedMacro) until(ctx context.Context, s node.MacroStep) error {
	untilMS, retryMS := s.UntilBudget()
	deadline := time.Now().Add(time.Duration(untilMS) * time.Millisecond)
	for {
		if err := m.io.tap(ctx, *s.Key, 0); err != nil {
			return err
		}
		since := time.Now()
		retry := since.Add(time.Duration(retryMS) * time.Millisecond)
		if retry.After(deadline) {
			retry = deadline
		}
		for {
			frame, timedOut, err := m.await(ctx, s.Until, since, retry)
			if err != nil {
				return err
			}
			if timedOut {
				break
			}
			if frame.nodes[s.Until].Hit {
				return nil
			}
			since = frame.at
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("macro: %s not observed within %d ms of key %d", s.Until, untilMS, *s.Key)
		}
	}
}

// aim turns the camera toward the node's box nearest the screen's
// vertical centre line, one move per fresh frame, until the offset is
// within tolerance or the budget ends; it never fails the macro.
func (m *observedMacro) aim(ctx context.Context, s node.MacroStep) error {
	aimMS, gain, tolerance, sweep := s.AimBudget()
	deadline := time.Now().Add(time.Duration(aimMS) * time.Millisecond)
	since := time.Now()
	offset := AimUnseen
	for {
		frame, timedOut, err := m.await(ctx, s.Aim, since, deadline)
		if err != nil {
			return err
		}
		if timedOut {
			break
		}
		dx, seen := nearestOffset(frame, s.Aim)
		if seen {
			offset = dx
			if abs(dx) <= tolerance {
				break
			}
		}
		turn := sweep
		if seen {
			turn = int(float64(dx)*gain + 0.5*float64(sign(dx)))
			if turn == 0 {
				turn = sign(dx)
			}
		}
		turn = min(max(turn, -node.MaxMoveDelta), node.MaxMoveDelta)
		if err := m.io.move(ctx, turn, 0); err != nil {
			return err
		}
		since = time.Now()
	}
	m.mu.Lock()
	m.outcome.Aimed = append(m.outcome.Aimed, offset)
	m.mu.Unlock()
	return nil
}

// nearestOffset is the horizontal offset from the frame's centre line of
// the node's box nearest to it.
func nearestOffset(frame macroFrame, name string) (int, bool) {
	o := frame.nodes[name]
	if !o.Hit || len(o.Boxes) == 0 || frame.width <= 0 {
		return 0, false
	}
	best, found := 0, false
	for _, b := range o.Boxes {
		cx, _ := b.Center()
		dx := cx - frame.width/2
		if !found || abs(dx) < abs(best) {
			best, found = dx, true
		}
	}
	return best, found
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func sign(v int) int {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}

// sessionIO observes through the task's controller and the recipe's
// recognitions, and sends through the session's driver hooks, or through
// post when the session has none.
type sessionIO struct {
	c    *Components
	ctx  *maa.Context
	post inputPoster
}

func (s sessionIO) observe(names []string) (macroFrame, error) {
	img, err := freshFrame(s.ctx)
	if err != nil {
		return macroFrame{}, err
	}
	frame := macroFrame{nodes: map[string]node.Observation{}, width: img.Bounds().Dx(), img: img}
	obs := frameObserver{s.ctx, img}
	for _, n := range names {
		o, err := obs.Observe(n)
		if err != nil {
			return macroFrame{}, fmt.Errorf("%s: %w", n, err)
		}
		frame.nodes[n] = o
	}
	frame.at = time.Now()
	return frame, nil
}

func (s sessionIO) macro(ctx context.Context, steps []node.MacroStep) error {
	if s.post != nil {
		return runMacroSteps(ctx, s.post, steps)
	}
	return s.c.Macro(ctx, steps)
}

func (s sessionIO) tap(ctx context.Context, key, holdMS int) error {
	ms := max(holdMS, node.MacroTapMS)
	if s.post != nil {
		return holdThrough(ctx, s.post, key, ms)
	}
	return s.c.Hold(key, ms)
}

// reflex records an AliceReflex event, with its frame when one is given.
func (s sessionIO) reflex(r reflexEvidence, img image.Image) {
	s.c.record("AliceReflex", r.Node, true, r, nil, img)
}

// record saves an AliceMacroFrame event with its frame: the macro's
// record_ms evidence, numbered from 1.
func (s sessionIO) record(index int, img image.Image) {
	s.c.record("AliceMacroFrame", "Macro", true, map[string]int{"index": index}, nil, img)
}

func (s sessionIO) move(_ context.Context, dx, dy int) error {
	if s.post != nil {
		return s.post.moveRel(dx, dy)
	}
	return s.c.Move(dx, dy)
}
