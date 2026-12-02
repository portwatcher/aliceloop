package record

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"
)

// IntoSource is a Source that can capture into a frame buffer it is given
// (dst's pixels when dst has the window's size): a recording reuses a few
// buffers instead of allocating a frame per capture (14.7 MB at 1440p).
type IntoSource interface {
	CaptureRawInto(ctx context.Context, dst *image.RGBA) (*image.RGBA, error)
}

// ExistsSource is a Source that can say whether its window still exists:
// a window that is gone ends the recording instead of a stall.
type ExistsSource interface {
	Exists() bool
}

// shot is one capture. Its call started at t0 and returned at t1: the
// frame shows the window at a moment between the two. A video frame shows
// a capture only if it had returned by the frame's time (t1 at or before
// it), so no frame shows a moment after its time.
type shot struct {
	img    *image.RGBA
	t0, t1 time.Time
	n      int // the capture's number, from 1
	refs   int // the recent list and the frame queue's runs holding it
}

// captures keeps the last few captures and the frame buffers free for the
// next ones. A buffer is reused once nothing refers to its capture.
type captures struct {
	mu     sync.Mutex
	recent []*shot // newest last
	free   []*image.RGBA
	n      int
	took   time.Duration // the capture calls' total time
	// failure: the last error and since when captures have failed
	// (zero while they succeed).
	lastErr   error
	failSince time.Time
}

const keepRecent = 3

func (c *captures) add(s *shot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.refs++
	c.recent = append(c.recent, s)
	c.took += s.t1.Sub(s.t0)
	c.n = s.n
	c.lastErr, c.failSince = nil, time.Time{}
	if len(c.recent) > keepRecent {
		c.unrefLocked(c.recent[0])
		c.recent = c.recent[1:]
	}
}

// pick is the newest capture that had returned by due (the oldest kept
// when none had), held for the caller until unref.
func (c *captures) pick(due time.Time) *shot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.recent[0]
	for i := len(c.recent) - 1; i >= 0; i-- {
		if !c.recent[i].t1.After(due) {
			s = c.recent[i]
			break
		}
	}
	s.refs++
	return s
}

func (c *captures) newest() *shot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recent[len(c.recent)-1]
}

func (c *captures) unref(s *shot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unrefLocked(s)
}

func (c *captures) unrefLocked(s *shot) {
	if s.refs--; s.refs == 0 && len(c.free) < keepRecent {
		c.free = append(c.free, s.img)
	}
}

func (c *captures) buffer() *image.RGBA {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.free) == 0 {
		return nil
	}
	b := c.free[len(c.free)-1]
	c.free = c.free[:len(c.free)-1]
	return b
}

func (c *captures) fail(at time.Time, err error) (since time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failSince.IsZero() {
		c.failSince = at
	}
	c.lastErr = err
	return c.failSince
}

// failing is the last capture error while captures fail.
func (c *captures) failing() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

func (c *captures) stats() (n int, took time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n, c.took
}

// capturer paces the captures to the video: one per frame, timed to
// return just before the frame's time (by an estimate of how long a
// capture takes), so each frame shows a capture as recent as the capture's
// speed allows, without capturing faster than frames are made. A capture
// slower than a frame runs back to back.
type capturer struct {
	src      Source
	into     IntoSource
	caps     *captures
	start    time.Time
	interval time.Duration
	w, h     int
	// failAfter is how long captures may fail while the window has the
	// foreground before the recording ends; unfocused (alt-tabbed away,
	// minimised) they may fail as long as it takes.
	failAfter time.Duration
	fatal     chan<- error
}

func (p *capturer) run(ctx context.Context, n int, estimate time.Duration) {
	for ctx.Err() == nil {
		now := time.Now()
		// the first frame this capture can make, and when to begin it
		margin := max(estimate/4+2*time.Millisecond, min(6*time.Millisecond, p.interval/4))
		k := int((now.Sub(p.start) + estimate + margin + p.interval - 1) / p.interval)
		begin := p.start.Add(time.Duration(k)*p.interval - estimate - margin)
		if wait := time.Until(begin); wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		t0 := time.Now()
		img, err := p.capture(ctx)
		t1 := time.Now()
		if ctx.Err() != nil {
			return
		}
		if err == nil && (img.Rect.Dx() != p.w || img.Rect.Dy() != p.h) {
			err = fmt.Errorf("the window is %dx%d, not %dx%d as when the recording began", img.Rect.Dx(), img.Rect.Dy(), p.w, p.h)
		}
		if err != nil {
			since := p.caps.fail(t1, err)
			if e, ok := p.src.(ExistsSource); ok && !e.Exists() {
				p.report(fmt.Errorf("record: the window is gone: %w", err))
				return
			}
			if p.src.Foreground() && t1.Sub(since) >= p.failAfter {
				p.report(fmt.Errorf("record: capture failed for %.1f s: %w", t1.Sub(since).Seconds(), err))
				return
			}
			select { // a failing window is retried, not hammered
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		estimate = (estimate*3 + t1.Sub(t0)) / 4
		p.caps.add(&shot{img: packRGBA(img), t0: t0, t1: t1, n: n})
		n++
	}
}

func (p *capturer) capture(ctx context.Context) (*image.RGBA, error) {
	if p.into != nil {
		return p.into.CaptureRawInto(ctx, p.caps.buffer())
	}
	return p.src.CaptureRaw(ctx)
}

func (p *capturer) report(err error) {
	select {
	case p.fatal <- err:
	default:
	}
}

// packRGBA returns img with its pixels tightly packed from the origin, as
// the encoder reads them.
func packRGBA(img *image.RGBA) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if img.Rect.Min == (image.Point{}) && img.Stride == 4*w && len(img.Pix) == 4*w*h {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride], img.Pix[img.PixOffset(img.Rect.Min.X, img.Rect.Min.Y+y):])
	}
	return out
}
