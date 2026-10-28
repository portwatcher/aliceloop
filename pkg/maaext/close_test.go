package maaext

import (
	"errors"
	"testing"
	"time"

	"github.com/MaaXYZ/maa-framework-go/v4"
)

func TestDestroyWhenIdleRetriesWhileInUse(t *testing.T) {
	calls := 0
	err := destroyWhenIdle("tasker", func() error {
		calls++
		if calls < 3 {
			return maa.ErrInUse
		}
		return nil
	}, time.Second)
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d, want nil on the third try", err, calls)
	}
}

func TestDestroyWhenIdleGivesUpAfterTheGrace(t *testing.T) {
	start := time.Now()
	err := destroyWhenIdle("controller", func() error { return maa.ErrInUse }, 60*time.Millisecond)
	if !errors.Is(err, maa.ErrInUse) {
		t.Fatalf("err=%v, want ErrInUse", err)
	}
	if since := time.Since(start); since < 60*time.Millisecond {
		t.Fatalf("gave up after %v, before the grace", since)
	}
}

func TestDestroyWhenIdleReturnsOtherErrorsAtOnce(t *testing.T) {
	calls := 0
	err := destroyWhenIdle("resource", func() error { calls++; return maa.ErrBorrowed }, time.Second)
	if !errors.Is(err, maa.ErrBorrowed) || calls != 1 {
		t.Fatalf("err=%v calls=%d, want ErrBorrowed on the first try", err, calls)
	}
}
