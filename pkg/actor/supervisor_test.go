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
}
