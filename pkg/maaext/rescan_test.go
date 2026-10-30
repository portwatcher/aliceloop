package maaext

import (
	"context"
	"errors"
	"testing"
)

func TestRescanJudgesFurtherFramesUntilOneAuthorizes(t *testing.T) {
	calls := 0
	d, err := rescan(context.Background(), 2, func() error {
		calls++
		if calls < 3 {
			return errors.New("missed")
		}
		return nil
	})
	if err != nil || calls != 3 || d.Rescans != 2 || d.Retried != "missed" {
		t.Fatalf("calls %d detail %+v err %v", calls, d, err)
	}
	calls = 0
	d, err = rescan(context.Background(), 1, func() error { calls++; return errors.New("still") })
	if err == nil || calls != 2 || d.Rescans != 1 {
		t.Fatalf("exhausted: calls %d detail %+v err %v", calls, d, err)
	}
	calls = 0
	if _, err = rescan(context.Background(), 0, func() error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatalf("no rescans: calls %d err %v", calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	if _, err = rescan(ctx, 5, func() error { calls++; return errors.New("x") }); err == nil || calls != 1 {
		t.Fatalf("canceled: calls %d err %v", calls, err)
	}
}
