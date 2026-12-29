package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
)

func TestFlightGroupPanicRecoveryAndWaiterCancel(t *testing.T) {
	t.Run("recovers panic without deadlocking waiters", func(t *testing.T) {
		var g flightGroup[string]
		started := make(chan struct{})
		release := make(chan struct{})

		var wg sync.WaitGroup
		wg.Add(2)
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() {
				defer wg.Done()
				_, _, err := g.Do(context.Background(), "boom", func(_ context.Context) (string, error) {
					close(started)
					<-release
					panic("unexpected nil deref")
				})
				errs <- err
			}()
		}

		<-started
		time.Sleep(15 * time.Millisecond)
		close(release)
		wg.Wait()
		close(errs)

		for err := range errs {
			appErr := apperror.As(err)
			if appErr == nil || appErr.Code != apperror.CodeInternalError {
				t.Fatalf("expected internal error on recovered panic, got %v", err)
			}
		}
	})

	t.Run("waiter cancellation returns early while leader completes", func(t *testing.T) {
		var g flightGroup[string]
		started := make(chan struct{})
		release := make(chan struct{})

		leaderRes := make(chan string, 1)
		leaderErr := make(chan error, 1)
		go func() {
			val, _, err := g.Do(context.Background(), "k1", func(_ context.Context) (string, error) {
				close(started)
				<-release
				return "ok", nil
			})
			leaderRes <- val
			leaderErr <- err
		}()

		<-started
		waiterCtx, cancelWaiter := context.WithCancel(context.Background())
		waiterErr := make(chan error, 1)
		go func() {
			_, _, err := g.Do(waiterCtx, "k1", func(_ context.Context) (string, error) {
				return "should-not-run", nil
			})
			waiterErr <- err
		}()

		time.Sleep(15 * time.Millisecond)
		cancelWaiter()
		if err := <-waiterErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected waiter context.Canceled, got %v", err)
		}

		close(release)
		if err := <-leaderErr; err != nil {
			t.Fatalf("expected leader success, got %v", err)
		}
		if got := <-leaderRes; got != "ok" {
			t.Fatalf("expected leader result ok, got %q", got)
		}
	})
}
