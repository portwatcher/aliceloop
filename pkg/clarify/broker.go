package clarify

import (
	"context"
	"fmt"
	"sync"
)

// Broker hands a request to an asynchronous client, such as the web console,
// and blocks the planner until that client submits answers for the same
// round. OnRequest runs outside the lock and may publish the request.
type Broker struct {
	OnRequest func(Request)

	mu      sync.Mutex
	pending *Request
	reply   chan []Answer
}

func (b *Broker) Ask(ctx context.Context, req Request) ([]Answer, error) {
	b.mu.Lock()
	if b.pending != nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("another clarification is already pending")
	}
	copied := req
	copied.Questions = append([]Question(nil), req.Questions...)
	reply := make(chan []Answer, 1)
	b.pending, b.reply = &copied, reply
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.reply == reply {
			b.pending, b.reply = nil, nil
		}
		b.mu.Unlock()
	}()
	if b.OnRequest != nil {
		b.OnRequest(copied)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case answers := <-reply:
		return Normalize(req, answers), nil
	}
}

// Pending returns a copy of the question round waiting for answers, if any.
func (b *Broker) Pending() *Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		return nil
	}
	copied := *b.pending
	copied.Questions = append([]Question(nil), b.pending.Questions...)
	return &copied
}

// Submit delivers answers for the pending round. A stale round number means
// the client displayed an earlier request and is rejected.
func (b *Broker) Submit(round int, answers []Answer) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		return fmt.Errorf("no clarification is pending")
	}
	if round != b.pending.Round {
		return fmt.Errorf("answers are for round %d, but round %d is pending", round, b.pending.Round)
	}
	select {
	case b.reply <- answers:
	default:
		return fmt.Errorf("answers for this round were already submitted")
	}
	b.pending, b.reply = nil, nil
	return nil
}
