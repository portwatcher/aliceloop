package actor

import (
	"context"
	"fmt"
	"sync"
)

type Actor interface{ Run(context.Context) error }
type Func func(context.Context) error

func (f Func) Run(ctx context.Context) error { return f(ctx) }

// Supervise cancels siblings on failure and joins every actor. It does not replay input after a panic.
func Supervise(ctx context.Context, actors ...Actor) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	fail := func(err error) {
		if err != nil {
			once.Do(func() { first = err; cancel() })
		}
	}
	for _, a := range actors {
		wg.Add(1)
		go func(a Actor) {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					fail(fmt.Errorf("actor panic: %v", p))
				}
			}()
			fail(a.Run(ctx))
		}(a)
	}
	wg.Wait()
	return first
}
