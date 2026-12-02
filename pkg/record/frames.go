package record

import (
	"bufio"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// frameRun is a run of consecutive video frames that show one capture.
type frameRun struct {
	s            *shot
	first, count int // the run's first frame and how many it has
	done         int // frames of it written
}

// frameQueue hands the frames to the writer. The clock adds one frame per
// 1/fps and never waits for the encoder: the queue holds at most max
// distinct captures, and while it is full a new frame repeats the last
// queued capture instead of adding its own (the frame still shows a
// capture taken before its time, only an older one; frames.csv says which).
// A repeat costs the encoder little, so a slow encoder catches up instead
// of the clock slowing down, and memory stays bounded.
type frameQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	caps   *captures
	runs   []*frameRun
	max    int
	closed bool // no more frames come
	cut    bool // the writer stops at the next frame
	slots  int  // frames added
	behind int  // frames that repeated an older capture because the queue was full
}

func newFrameQueue(caps *captures, max int) *frameQueue {
	q := &frameQueue{caps: caps, max: max}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// push adds frame n (the next one), showing s, which pick holds for it.
func (q *frameQueue) push(n int, s *shot) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.slots++
	if len(q.runs) > 0 {
		last := q.runs[len(q.runs)-1]
		if last.s == s || len(q.runs) >= q.max {
			if last.s != s {
				q.behind++
			}
			last.count++
			q.caps.unref(s)
			q.cond.Broadcast()
			return
		}
	}
	q.runs = append(q.runs, &frameRun{s: s, first: n, count: 1})
	q.cond.Broadcast()
}

func (q *frameQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.cond.Broadcast()
}

func (q *frameQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cut = true
	q.cond.Broadcast()
}

// next is the next frame to write; false once there is none or the
// writer was stopped.
func (q *frameQueue) next() (*shot, int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		if q.cut {
			return nil, 0, false
		}
		if len(q.runs) > 0 {
			r := q.runs[0]
			if r.done < r.count {
				return r.s, r.first + r.done, true
			}
			if len(q.runs) > 1 || q.closed {
				q.caps.unref(r.s)
				q.runs = q.runs[1:]
				continue
			}
		} else if q.closed {
			return nil, 0, false
		}
		q.cond.Wait()
	}
}

func (q *frameQueue) wrote() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.runs[0].done++
}

func (q *frameQueue) counts() (slots, behind int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.slots, q.behind
}

// writer writes the queued frames to the encoder and a row of frames.csv
// for each one it wrote, so that frames.csv is the video: row n is video
// frame n, its time, and the capture it shows with that capture call's
// start and return on the same clock.
type writer struct {
	q       *frameQueue
	out     io.Writer
	csv     *bufio.Writer
	start   time.Time
	fps     int
	written atomic.Int64
	err     error // read once done is closed
	done    chan struct{}
}

const framesHeader = "frame,t,capture,capture_start_t,capture_end_t"

func (w *writer) run() {
	defer close(w.done)
	flushed := time.Now()
	defer func() {
		if err := w.csv.Flush(); err != nil && w.err == nil {
			w.err = err
		}
	}()
	for {
		s, n, ok := w.q.next()
		if !ok {
			return
		}
		if _, err := w.out.Write(s.img.Pix); err != nil {
			w.err = fmt.Errorf("%w: %v", errEncoderStopped, err)
			return
		}
		fmt.Fprintf(w.csv, "%d,%.4f,%d,%.4f,%.4f\n", n, float64(n)/float64(w.fps), s.n,
			s.t0.Sub(w.start).Seconds(), s.t1.Sub(w.start).Seconds())
		w.q.wrote()
		w.written.Add(1)
		if time.Since(flushed) >= flushEvery {
			flushed = time.Now()
			if err := w.csv.Flush(); err != nil && w.err == nil {
				w.err = err
			}
		}
	}
}

// finished reports whether the writer has returned.
func (w *writer) finished() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// wait waits up to d for the writer to return.
func (w *writer) wait(d time.Duration) bool {
	select {
	case <-w.done:
		return true
	case <-time.After(d):
		return false
	}
}
