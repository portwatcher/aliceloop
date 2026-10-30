package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// maxEvents bounds what one run or build keeps for replay; older events
// are dropped, and a client that asks for them starts at the oldest kept.
const maxEvents = 20000

// event is one message of a stream. Seq numbers start at 1 and never
// repeat within a stream.
type event struct {
	Seq  int    `json:"seq"`
	Type string `json:"type"`
	Data any    `json:"data"`
}

// hub is an append-only event log that SSE clients follow and replay from
// any sequence number; it closes when its run or build ends.
type hub struct {
	mu     sync.Mutex
	events []event
	next   int
	closed bool
	wake   chan struct{}
}

func newHub() *hub { return &hub{next: 1, wake: make(chan struct{})} }

// publish appends an event and wakes the followers.
func (h *hub) publish(typ string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.events = append(h.events, event{Seq: h.next, Type: typ, Data: data})
	h.next++
	if len(h.events) > maxEvents {
		h.events = append([]event(nil), h.events[len(h.events)-maxEvents:]...)
	}
	close(h.wake)
	h.wake = make(chan struct{})
}

// close ends the stream after the events already published.
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.closed = true
		close(h.wake)
	}
}

// since returns the events after seq, whether the stream is closed, and a
// channel closed by the next publish or close.
func (h *hub) since(seq int) ([]event, bool, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []event
	for i := range h.events {
		if h.events[i].Seq > seq {
			out = append(out, h.events[i:]...)
			break
		}
	}
	return out, h.closed, h.wake
}

// serve streams the hub as server-sent events: every event as "id",
// "event" and "data" lines, then an "end" event once the hub is closed.
// The client resumes with Last-Event-ID or ?after=N.
func (h *hub) serve(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	after := 0
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		after, _ = strconv.Atoi(v)
	} else if v := r.URL.Query().Get("after"); v != "" {
		after, _ = strconv.Atoi(v)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	for {
		events, closed, wake := h.since(after)
		for _, e := range events {
			data, err := json.Marshal(e.Data)
			if err != nil {
				data, _ = json.Marshal(map[string]string{"error": err.Error()})
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Type, data); err != nil {
				return
			}
			after = e.Seq
		}
		if closed {
			fmt.Fprintf(w, "event: end\ndata: {}\n\n")
			flusher.Flush()
			return
		}
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-wake:
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		}
	}
}

// last is the sequence number of the newest event, 0 before the first.
func (h *hub) last() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.next - 1
}
