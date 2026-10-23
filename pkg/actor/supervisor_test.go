package actor

import (
	"context"
	"strings"
	"testing"
)

func TestPanicCancelsAndJoinsSibling(t *testing.T) {
	joined := make(chan struct{})
	e := Supervise(context.Background(), Func(func(context.Context) error { panic("failed") }), Func(func(ctx context.Context) error { <-ctx.Done(); close(joined); return ctx.Err() }))
	if e == nil || !strings.Contains(e.Error(), "actor panic") {
		t.Fatalf("panic not surfaced: %v", e)
	}
	select {
	case <-joined:
	default:
		t.Fatal("sibling not joined")
	}
}
func TestMailboxDoesNotBlockAndUnsubscribeCloses(t *testing.T) {
	b := NewBus[int]()
	ch, unsub := b.Subscribe(1)
	for i := 0; i < 1000; i++ {
		b.Publish(i)
	}
	if n := <-ch; n != 999 {
		t.Fatalf("latest event lost: %d", n)
	}
	unsub()
	unsub()
	if _, ok := <-ch; ok {
		t.Fatal("mailbox still open")
	}
	b.Close()
	b.Publish(1)

	m := NewMailbox[int](2)
	for i := 1; i <= 5; i++ {
		if !m.Send(i) {
			t.Fatal("send failed on open mailbox")
		}
	}
	if got := <-m.Receive(); got != 4 {
		t.Fatalf("got %d, want 4", got)
	}
	if got := <-m.Receive(); got != 5 {
		t.Fatalf("got %d, want 5", got)
	}
	m.Close()
	m.Close()
	if m.Send(6) {
		t.Fatal("send succeeded on closed mailbox")
	}
}
