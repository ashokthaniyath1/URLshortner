package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
)

const defaultFlightTimeout = 3 * time.Second

type flightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// flightGroup coalesces concurrent in-flight lookups for the same key (singleflight)
// without allowing an individual caller's cancellation to abort shared work for other waiters.
type flightGroup[T any] struct {
	mu      sync.Mutex
	calls   map[string]*flightCall[T]
	timeout time.Duration
}

func (g *flightGroup[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, bool, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, false, err
	}

	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-c.done:
			return c.val, true, c.err
		case <-ctx.Done():
			var zero T
			return zero, true, ctx.Err()
		}
	}

	c := &flightCall[T]{done: make(chan struct{})}
	if g.calls == nil {
		g.calls = make(map[string]*flightCall[T])
	}
	g.calls[key] = c
	timeout := g.timeout
	if timeout <= 0 {
		timeout = defaultFlightTimeout
	}
	g.mu.Unlock()

	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				c.err = apperror.Internal(fmt.Errorf("singleflight panic: %v", rec))
			}
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
			close(c.done)
		}()

		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		c.val, c.err = fn(lookupCtx)
	}()

	select {
	case <-c.done:
		return c.val, false, c.err
	case <-ctx.Done():
		var zero T
		return zero, false, ctx.Err()
	}
}
