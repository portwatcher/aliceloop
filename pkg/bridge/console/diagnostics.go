package console

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// The old console's status snapshot retains only events with observations.
// Its terminal status/log events carry the actual input error, so observe the
// public event stream before submitting a primitive instead of guessing why
// a completed=false snapshot was produced.
type diagnostics struct {
	connection *websocket.Conn
	done       chan struct{}
	terminal   chan struct{}
	mu         sync.Mutex
	lines      []string
	failure    string
	readErr    error
}

func (d *Driver) observe(ctx context.Context) (*diagnostics, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	connection, _, err := dialer.DialContext(ctx, "ws"+strings.TrimPrefix(d.base, "http")+"/ws", nil)
	if err != nil {
		return nil, fmt.Errorf("subscribe to controller diagnostics: %w", err)
	}
	connection.SetReadLimit(2 << 20)
	o := &diagnostics{connection: connection, done: make(chan struct{}), terminal: make(chan struct{})}
	go o.read()
	return o, nil
}

func (o *diagnostics) read() {
	defer close(o.done)
	var terminal sync.Once
	for {
		var event struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		}
		if err := o.connection.ReadJSON(&event); err != nil {
			o.mu.Lock()
			o.readErr = err
			o.mu.Unlock()
			return
		}
		if event.Kind != "log" && event.Kind != "status" {
			continue
		}
		message := strings.TrimSpace(event.Message)
		if message == "" {
			continue
		}
		if len(message) > 2048 {
			message = message[:2048] + "…"
		}
		o.mu.Lock()
		o.lines = append(o.lines, message)
		if len(o.lines) > 16 {
			o.lines = o.lines[len(o.lines)-16:]
		}
		if event.Kind == "status" && strings.HasPrefix(message, "Run stopped:") {
			o.failure = strings.TrimSpace(strings.TrimPrefix(message, "Run stopped:"))
		}
		o.mu.Unlock()
		if event.Kind == "status" && (strings.HasPrefix(message, "Run stopped:") || strings.HasPrefix(message, "run complete=")) {
			terminal.Do(func() { close(o.terminal) })
		}
	}
}

func (o *diagnostics) close() {
	_ = o.connection.Close()
	<-o.done
}

func (o *diagnostics) result(wait bool) (string, []string) {
	if wait {
		// The snapshot can become idle immediately before the console publishes
		// its terminal error. Keep cleanup independent from a cancelled caller.
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-o.terminal:
		case <-o.done:
		case <-timer.C:
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	lines := append([]string(nil), o.lines...)
	failure := o.failure
	if failure == "" && o.readErr != nil {
		failure = "controller diagnostic stream ended: " + o.readErr.Error()
	}
	return failure, lines
}
