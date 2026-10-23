// Package actor implements typed, bounded mailboxes and lifecycle supervision.
package actor

import "sync"

type Bus[T any] struct {
	mu     sync.RWMutex
	next   uint64
	subs   map[uint64]chan T
	closed bool
}

func NewBus[T any]() *Bus[T] { return &Bus[T]{subs: map[uint64]chan T{}} }
func (b *Bus[T]) Subscribe(capacity int) (<-chan T, func()) {
	if capacity < 1 {
		capacity = 1
	}
	ch := make(chan T, capacity)
	b.mu.Lock()
	if b.closed {
		close(ch)
		b.mu.Unlock()
		return ch, func() {}
	}
	id := b.next
	b.next++
	b.subs[id] = ch
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if c, ok := b.subs[id]; ok {
				delete(b.subs, id)
				close(c)
			}
		})
	}
}

// Publish never blocks the control loop. Slow observers receive the most recent events.
func (b *Bus[T]) Publish(v T) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- v:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- v:
			default:
			}
		}
	}
}
func (b *Bus[T]) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, ch := range b.subs {
		close(ch)
		delete(b.subs, id)
	}
}

// Mailbox is a bounded single-actor inbox that drops the oldest unread message when full.
type Mailbox[T any] struct {
	mu     sync.Mutex
	ch     chan T
	closed bool
}

func NewMailbox[T any](capacity int) *Mailbox[T] {
	if capacity < 1 {
		capacity = 1
	}
	return &Mailbox[T]{ch: make(chan T, capacity)}
}
func (m *Mailbox[T]) Receive() <-chan T { return m.ch }
func (m *Mailbox[T]) Send(v T) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	select {
	case m.ch <- v:
		return true
	default:
		select {
		case <-m.ch:
		default:
		}
		m.ch <- v
		return true
	}
}
func (m *Mailbox[T]) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.ch)
	}
}
