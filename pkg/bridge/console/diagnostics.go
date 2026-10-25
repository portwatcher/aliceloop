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
	connection    *websocket.Conn
	done          chan struct{}
	terminal      chan struct{}
	tick          chan struct{}
	inputFinished chan struct{}
	mu            sync.Mutex
	lines         []string
	failure       string
	readErr       error
	id            string
	tickTime      time.Time
	finished      finishReceipt
	outcome       string
}

type finishReceipt struct {
	Time       time.Time
	Message    string
	LastAction string
}

func (d *Driver) observe(ctx context.Context, id string) (*diagnostics, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	connection, _, err := dialer.DialContext(ctx, "ws"+strings.TrimPrefix(d.base, "http")+"/ws", nil)
	if err != nil {
		return nil, fmt.Errorf("subscribe to controller diagnostics: %w", err)
	}
	connection.SetReadLimit(2 << 20)
	o := &diagnostics{connection: connection, done: make(chan struct{}), terminal: make(chan struct{}), tick: make(chan struct{}), inputFinished: make(chan struct{}), id: id}
	go o.read()
	return o, nil
}

func (o *diagnostics) read() {
	defer close(o.done)
	var terminal, tick, inputFinished sync.Once
	for {
		var event struct {
			Time    time.Time `json:"time"`
			Kind    string    `json:"kind"`
			Message string    `json:"message"`
			State   struct {
				LastAction string `json:"last_action"`
			} `json:"state"`
		}
		if err := o.connection.ReadJSON(&event); err != nil {
			o.mu.Lock()
			o.readErr = err
			o.mu.Unlock()
			return
		}
		if event.Kind == "tick" && event.Message == o.id {
			o.mu.Lock()
			if o.tickTime.IsZero() {
				o.tickTime = event.Time
			}
			o.mu.Unlock()
			tick.Do(func() { close(o.tick) })
			continue
		}
		if event.Kind == "finished" {
			o.mu.Lock()
			o.finished = finishReceipt{event.Time, event.Message, event.State.LastAction}
			finished := o.validFinish()
			o.mu.Unlock()
			if finished {
				inputFinished.Do(func() { close(o.inputFinished) })
			}
			continue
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
		terminalEvent := false
		if event.Kind == "status" && strings.HasPrefix(message, "Run stopped:") {
			o.failure = strings.TrimSpace(strings.TrimPrefix(message, "Run stopped:"))
			o.outcome = message
			terminalEvent = true
		} else if event.Kind == "status" && strings.HasPrefix(message, "run complete=") && o.validFinish() && !event.Time.IsZero() && !event.Time.Before(o.finished.Time) {
			// A previously completed run may publish its terminal status just
			// after the console becomes idle. It cannot acknowledge this run
			// before this run's own tick and finished events have arrived.
			o.outcome = message
			terminalEvent = true
		}
		o.mu.Unlock()
		if terminalEvent {
			terminal.Do(func() { close(o.terminal) })
		}
	}
}

// success waits for the server's terminal result, which follows Driver.Close.
// A completed=true engine event alone can precede a key-release failure.
// The old protocol omits PNG bytes, so bind success to this task's observed
// tick and finished state; callers may use that capture proof only for a
// no-input screenshot run.
func (o *diagnostics) success(ctx context.Context) (finishReceipt, error) {
	if err := ctx.Err(); err != nil {
		return finishReceipt{}, err
	}
	select {
	case <-o.terminal:
	case <-o.done:
		return finishReceipt{}, fmt.Errorf("controller diagnostic stream ended before a terminal result")
	case <-ctx.Done():
		return finishReceipt{}, fmt.Errorf("await controller terminal result: %w", ctx.Err())
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return finishReceipt{}, err
	}
	if o.failure != "" {
		return finishReceipt{}, fmt.Errorf("controller terminal failure: %s", o.failure)
	}
	if !strings.HasPrefix(o.outcome, "run complete=true,") {
		return finishReceipt{}, fmt.Errorf("controller did not confirm successful cleanup: %s", o.outcome)
	}
	if !o.validFinish() {
		return finishReceipt{}, fmt.Errorf("controller completion lacks this run's observed tick and finished identity")
	}
	return o.finished, nil
}

// Caller holds mu.
func (o *diagnostics) validFinish() bool {
	return !o.tickTime.IsZero() && !o.finished.Time.IsZero() && !o.finished.Time.Before(o.tickTime) && o.finished.LastAction == o.id && strings.HasPrefix(o.finished.Message, "completed=true ")
}

// Idle status only proves the run stopped scheduling actions. Every accepted
// run, including cancelled single primitives, must also observe the terminal
// result published after controller cleanup. Keep this wait independent of the
// cancelled caller and preserve its error if confirmation is missing.
func (o *diagnostics) confirmCleanup() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case <-o.terminal:
		return nil // A terminal failure is attached by runSteps diagnostics.
	case <-o.done:
		return fmt.Errorf("controller cleanup unconfirmed: diagnostic stream ended")
	case <-ctx.Done():
		return fmt.Errorf("controller cleanup unconfirmed: %w", ctx.Err())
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
