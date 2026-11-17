package win32

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// Through the elevated helper a capture holds the pipe for tens of
// milliseconds (2560x1440 pixels), and every mouse move waited behind it:
// a fight's camera turned in jerks a few times a second (live, 2026-11-17).
// A glide is a move spread over a time by the helper itself: the run sends
// what its camera turned since the last glide, over that long, and goes on
// at once; the helper moves the mouse a little every glideTick, a capture
// on the pipe or not.

const (
	// glideTick is how often the helper moves the mouse while it glides.
	glideTick = 4 * time.Millisecond
	// minGlide and maxGlide bound one glide's time.
	minGlide = 8 * time.Millisecond
	maxGlide = 150 * time.Millisecond
	// maxGlideUnits bounds one glide's move on either axis.
	maxGlideUnits = 20000
)

var errGlideStopped = errors.New("the mouse's glide was stopped")

type glideSeg struct {
	dx, dy       float64
	from         time.Time
	dur          time.Duration
	sentX, sentY float64
}

// glider spreads moves over time on its own goroutine; send moves the mouse
// once. A failed send is reported by the next add.
type glider struct {
	send func(dx, dy int) error
	tick time.Duration

	mu           sync.Mutex
	segs         []glideSeg
	restX, restY float64
	running      bool
	stopped      bool
	err          error
}

func newGlider(send func(dx, dy int) error) *glider {
	return &glider{send: send, tick: glideTick}
}

// add spreads dx, dy over dur from now.
func (g *glider) add(dx, dy int, dur time.Duration) error {
	if abs(dx) > maxGlideUnits || abs(dy) > maxGlideUnits {
		return errors.New("glide move out of range")
	}
	dur = min(max(dur, minGlide), maxGlide)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return errGlideStopped
	}
	if err := g.err; err != nil {
		g.err = nil
		return err
	}
	if dx == 0 && dy == 0 {
		return nil
	}
	g.segs = append(g.segs, glideSeg{dx: float64(dx), dy: float64(dy), from: time.Now(), dur: dur})
	if !g.running {
		g.running = true
		go g.run()
	}
	return nil
}

// step is the whole units to move now, and whether any glide is left.
func (g *glider) step(now time.Time) (int, int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	x, y := g.restX, g.restY
	live := g.segs[:0]
	for _, s := range g.segs {
		f := 1.0
		if s.dur > 0 {
			f = math.Min(1, float64(now.Sub(s.from))/float64(s.dur))
		}
		wx, wy := s.dx*f, s.dy*f
		x, y = x+wx-s.sentX, y+wy-s.sentY
		s.sentX, s.sentY = wx, wy
		if f < 1 {
			live = append(live, s)
		}
	}
	g.segs = live
	ix, iy := int(math.Trunc(x)), int(math.Trunc(y))
	if len(g.segs) == 0 {
		// the last of every glide: what the sums left is rounding
		ix, iy = int(math.Round(x)), int(math.Round(y))
	}
	g.restX, g.restY = x-float64(ix), y-float64(iy)
	if len(g.segs) == 0 {
		g.restX, g.restY = 0, 0
	}
	if len(g.segs) == 0 && ix == 0 && iy == 0 {
		g.running = false
		return 0, 0, false
	}
	return ix, iy, true
}

func (g *glider) run() {
	t := time.NewTicker(g.tick)
	defer t.Stop()
	for range t.C {
		dx, dy, more := g.step(time.Now())
		if dx != 0 || dy != 0 {
			if err := g.send(dx, dy); err != nil {
				g.mu.Lock()
				g.err, g.segs, g.restX, g.restY = err, nil, 0, 0
				g.mu.Unlock()
			}
		}
		if !more {
			return
		}
	}
}

// stop drops what is left to glide and refuses every later glide (the stop
// key, the end of the session).
func (g *glider) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped, g.segs, g.restX, g.restY = true, nil, 0, 0
}

// mover is the run's side: moves add up, and one goroutine sends them as a
// glide over the time they built up in, so a caller never waits for the
// pipe. A failed glide is reported by the next move.
type mover struct {
	send func(ctx context.Context, dx, dy int, dur time.Duration) error

	mu     sync.Mutex
	ax, ay int
	since  time.Time // when the moves now added up began
	busy   bool
	err    error
	closed bool
}

func (m *mover) move(dx, dy int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errGlideStopped
	}
	if err := m.err; err != nil {
		m.err = nil
		return err
	}
	if m.ax == 0 && m.ay == 0 {
		m.since = time.Now()
	}
	m.ax, m.ay = m.ax+dx, m.ay+dy
	if !m.busy && (m.ax != 0 || m.ay != 0) {
		m.busy = true
		go m.loop()
	}
	return nil
}

func (m *mover) loop() {
	for {
		m.mu.Lock()
		if m.closed || m.ax == 0 && m.ay == 0 {
			m.busy = false
			m.mu.Unlock()
			return
		}
		dx, dy := m.ax, m.ay
		m.ax, m.ay = 0, 0
		// spread over the time the moves built up in: the pipe was busy
		// that long, and the camera turns at the rate the run asked
		dur := time.Since(m.since)
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := m.send(ctx, dx, dy, dur)
		cancel()
		if err != nil {
			m.mu.Lock()
			m.err = err
			m.mu.Unlock()
		}
	}
}

func (m *mover) close() {
	m.mu.Lock()
	m.closed, m.ax, m.ay = true, 0, 0
	m.mu.Unlock()
}
