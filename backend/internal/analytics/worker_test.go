package analytics

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

type spyAnalyticsRepo struct {
	mu           sync.Mutex
	batches      [][]domain.ClickEvent
	total        int
	attempts     int
	failAttempts int
	alwaysFail   bool
	block        chan struct{}
}

func (s *spyAnalyticsRepo) RecordClicksBatch(ctx context.Context, events []domain.ClickEvent) error {
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	if s.alwaysFail || s.attempts <= s.failAttempts {
		return errors.New("simulated transient db error")
	}
	cp := make([]domain.ClickEvent, len(events))
	copy(cp, events)
	s.batches = append(s.batches, cp)
	s.total += len(events)
	return nil
}

func (s *spyAnalyticsRepo) GetLinkAnalytics(_ context.Context, _ string, _ int, _ time.Time) (*domain.LinkAnalytics, error) {
	return nil, nil
}

func (s *spyAnalyticsRepo) GetWorkspaceAnalytics(_ context.Context, _, _, _, _ string, _ int, _ time.Time) (*domain.WorkspaceAnalytics, error) {
	return nil, nil
}

func TestTrackerNonBlockingAndShutdownDrain(t *testing.T) {
	repo := &spyAnalyticsRepo{}
	metrics := observability.NewMetrics()
	tracker := NewTracker(repo, "test-salt", 100, 10, 50*time.Millisecond, metrics, nil)
	tracker.Start()

	now := time.Now().UTC()
	for i := 0; i < 25; i++ {
		if ok := tracker.Enqueue("lnk_1", "203.0.113.1", "Mozilla/5.0 iPhone Mobile", "https://t.co/abc", "US", now); !ok {
			t.Fatalf("unexpected drop at event %d", i)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}

	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.total != 25 {
		t.Fatalf("expected all 25 events flushed on drain, got %d", repo.total)
	}
	if metrics.AnalyticsFlushedTotal.Load() != 25 {
		t.Fatalf("expected flushed metric 25, got %d", metrics.AnalyticsFlushedTotal.Load())
	}
}

func TestTrackerDropsInsteadOfBlockingWhenFull(t *testing.T) {
	repo := &spyAnalyticsRepo{block: make(chan struct{})}
	metrics := observability.NewMetrics()
	tracker := NewTracker(repo, "test-salt", 2, 1, 10*time.Millisecond, metrics, nil)
	// Intentionally do not start worker so buffer fills immediately.
	now := time.Now().UTC()

	if !tracker.Enqueue("lnk_1", "1.2.3.4", "ua", "", "IN", now) {
		t.Fatal("first enqueue should succeed")
	}
	if !tracker.Enqueue("lnk_1", "1.2.3.4", "ua", "", "IN", now) {
		t.Fatal("second enqueue should succeed")
	}

	start := time.Now()
	if tracker.Enqueue("lnk_1", "1.2.3.4", "ua", "", "IN", now) {
		t.Fatal("expected third enqueue to drop when buffer is full")
	}
	if elapsed := time.Since(start); elapsed > 20*time.Millisecond {
		t.Fatalf("Enqueue blocked unexpectedly for %v", elapsed)
	}
	if metrics.AnalyticsDroppedTotal.Load() != 1 {
		t.Fatalf("expected 1 dropped event, got %d", metrics.AnalyticsDroppedTotal.Load())
	}
	close(repo.block)
}

func TestPrivacyAndParsingHelpers(t *testing.T) {
	d1 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	h1 := HashVisitor("203.0.113.10", "Mozilla/5.0", "secret", d1)
	h1Repeat := HashVisitor("203.0.113.10", "Mozilla/5.0", "secret", d1)
	h2NextDay := HashVisitor("203.0.113.10", "Mozilla/5.0", "secret", d2)

	if len(h1) != 64 || h1 != h1Repeat {
		t.Fatalf("expected deterministic 64-char hex hash, got %q vs %q", h1, h1Repeat)
	}
	if h1 == h2NextDay {
		t.Fatal("expected daily-rotated salt hash to differ on next UTC day")
	}
	if got := ExtractReferrerHost("https://T.CO/xyz?a=1"); got != "t.co" {
		t.Fatalf("expected t.co, got %q", got)
	}
	if got := ExtractReferrerHost(""); got != "direct" {
		t.Fatalf("expected direct, got %q", got)
	}
	if got := ParseDeviceType("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)"); got != "mobile" {
		t.Fatalf("expected mobile, got %q", got)
	}
	if got := ParseDeviceType("Googlebot/2.1"); got != "bot" {
		t.Fatalf("expected bot, got %q", got)
	}
	if got := NormalizeCountry("in"); got != "IN" {
		t.Fatalf("expected IN, got %q", got)
	}
	if got := NormalizeCountry("invalid"); got != "XX" {
		t.Fatalf("expected XX, got %q", got)
	}
}

func TestTrackerRetriesTransientFlushFailureAndRecordsFlushErrorMetric(t *testing.T) {
	t.Run("retains batch across transient failures and recovers with retry metrics", func(t *testing.T) {
		repo := &spyAnalyticsRepo{failAttempts: 2}
		metrics := observability.NewMetrics()
		var deadLettered atomic.Int64
		tracker := NewTracker(repo, "salt", 64, 5, 20*time.Millisecond, metrics, nil).
			WithRetryPolicy(4, 5*time.Millisecond).
			WithFailureHandler(func(events []domain.ClickEvent, _ FailureReason, _ error) {
				deadLettered.Add(int64(len(events)))
			})
		tracker.Start()

		now := time.Now().UTC()
		for i := 0; i < 5; i++ {
			if !tracker.Enqueue("lnk_retry", "203.0.113.2", "Mozilla/5.0", "", "US", now) {
				t.Fatalf("enqueue %d failed", i)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := tracker.Shutdown(ctx); err != nil {
			t.Fatalf("expected clean recovery on shutdown, got %v", err)
		}

		repo.mu.Lock()
		defer repo.mu.Unlock()
		if repo.attempts != 3 || repo.total != 5 {
			t.Fatalf("expected 3 attempts and 5 persisted events, got attempts=%d total=%d", repo.attempts, repo.total)
		}
		if metrics.AnalyticsFlushedTotal.Load() != 5 {
			t.Fatalf("expected flushed=5, got %d", metrics.AnalyticsFlushedTotal.Load())
		}
		if metrics.AnalyticsRetriesTotal.Load() != 2 {
			t.Fatalf("expected 2 retries recorded, got %d", metrics.AnalyticsRetriesTotal.Load())
		}
		if metrics.AnalyticsFlushErrorsTotal.Load() != 0 || metrics.AnalyticsFailedEvents.Load() != 0 || deadLettered.Load() != 0 {
			t.Fatalf("expected zero permanent failures, got flushErrs=%d failedEvts=%d dl=%d",
				metrics.AnalyticsFlushErrorsTotal.Load(), metrics.AnalyticsFailedEvents.Load(), deadLettered.Load())
		}
		if metrics.AnalyticsQueueDepth.Load() != 0 {
			t.Fatalf("expected queue depth 0 after clean drain, got %d", metrics.AnalyticsQueueDepth.Load())
		}
	})

	t.Run("routes permanently failing batch to explicit failure handler and surfaces error on shutdown", func(t *testing.T) {
		repo := &spyAnalyticsRepo{alwaysFail: true}
		metrics := observability.NewMetrics()
		var (
			mu        sync.Mutex
			gotEvents []domain.ClickEvent
			gotReason FailureReason
			gotErr    error
		)
		tracker := NewTracker(repo, "salt", 64, 4, 20*time.Millisecond, metrics, nil).
			WithRetryPolicy(3, 2*time.Millisecond).
			WithFailureHandler(func(events []domain.ClickEvent, reason FailureReason, err error) {
				mu.Lock()
				gotEvents = append(gotEvents, events...)
				gotReason = reason
				gotErr = err
				mu.Unlock()
			})
		tracker.Start()

		now := time.Now().UTC()
		for i := 0; i < 4; i++ {
			tracker.Enqueue("lnk_fail", "203.0.113.3", "Mozilla/5.0", "", "US", now)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tracker.Shutdown(ctx)

		repo.mu.Lock()
		attempts := repo.attempts
		repo.mu.Unlock()
		if attempts != 3 {
			t.Fatalf("expected 3 attempts, got %d", attempts)
		}
		if metrics.AnalyticsRetriesTotal.Load() != 2 {
			t.Fatalf("expected 2 retries before exhausting 3 attempts, got %d", metrics.AnalyticsRetriesTotal.Load())
		}
		if metrics.AnalyticsFlushErrorsTotal.Load() != 1 {
			t.Fatalf("expected 1 permanent flush error metric, got %d", metrics.AnalyticsFlushErrorsTotal.Load())
		}
		if metrics.AnalyticsFailedEvents.Load() != 4 {
			t.Fatalf("expected 4 failed events metric, got %d", metrics.AnalyticsFailedEvents.Load())
		}
		if metrics.AnalyticsFlushedTotal.Load() != 0 {
			t.Fatalf("expected 0 flushed events on failed batch, got %d", metrics.AnalyticsFlushedTotal.Load())
		}

		mu.Lock()
		defer mu.Unlock()
		if len(gotEvents) != 4 || gotReason != FailureReasonRetriesExhausted || gotErr == nil {
			t.Fatalf("expected failure handler invoked with 4 events + retries_exhausted, got len=%d reason=%q err=%v",
				len(gotEvents), gotReason, gotErr)
		}
	})
}

func TestTrackerBoundedPendingMemoryEvictsOldestOnExtendedOutage(t *testing.T) {
	repo := &spyAnalyticsRepo{alwaysFail: true}
	metrics := observability.NewMetrics()
	var (
		mu             sync.Mutex
		overflowEvents int
		overflowReason FailureReason
	)
	tracker := NewTracker(repo, "salt", 64, 3, 200*time.Millisecond, metrics, nil).
		WithRetryPolicy(5, 500*time.Millisecond).
		WithMaxPendingEvents(6).
		WithFailureHandler(func(events []domain.ClickEvent, reason FailureReason, err error) {
			mu.Lock()
			defer mu.Unlock()
			if reason == FailureReasonBufferOverflow && errors.Is(err, ErrPendingBufferOverflow) {
				overflowEvents += len(events)
				overflowReason = reason
			}
		})
	tracker.Start()

	now := time.Now().UTC()
	// Enqueue 3 full batches of 3 events (= 9 events) while maxPendingEvents = 6 and DB is down.
	for i := 0; i < 9; i++ {
		if !tracker.Enqueue("lnk_mem", "203.0.113.8", "Mozilla/5.0", "", "US", now) {
			t.Fatalf("enqueue %d dropped unexpectedly", i)
		}
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		evicted := overflowEvents
		mu.Unlock()
		if evicted >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	evicted := overflowEvents
	reason := overflowReason
	mu.Unlock()
	if evicted != 3 || reason != FailureReasonBufferOverflow {
		t.Fatalf("expected oldest batch (3 events) evicted with buffer_overflow, got evicted=%d reason=%q", evicted, reason)
	}
	if metrics.AnalyticsDroppedTotal.Load() < 3 {
		t.Fatalf("expected AnalyticsDroppedTotal >= 3 on overflow eviction, got %d", metrics.AnalyticsDroppedTotal.Load())
	}

	// Clean up with short shutdown deadline; must return non-nil error because 6 events remain unpersisted.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := tracker.Shutdown(ctx); err == nil {
		t.Fatal("expected Shutdown to return non-nil error when pending events cannot be persisted before deadline")
	}
}

func TestTrackerShutdownDeadlineReportsUnpersistedEvents(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	repo := &spyAnalyticsRepo{block: block}
	metrics := observability.NewMetrics()
	var (
		mu            sync.Mutex
		timeoutEvents int
		timeoutReason FailureReason
	)
	tracker := NewTracker(repo, "salt", 32, 4, 10*time.Millisecond, metrics, nil).
		WithFailureHandler(func(events []domain.ClickEvent, reason FailureReason, _ error) {
			mu.Lock()
			timeoutEvents += len(events)
			timeoutReason = reason
			mu.Unlock()
		})
	tracker.Start()

	now := time.Now().UTC()
	for i := 0; i < 4; i++ {
		tracker.Enqueue("lnk_slow", "203.0.113.9", "Mozilla/5.0", "", "US", now)
	}
	time.Sleep(15 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	err := tracker.Shutdown(ctx)
	if err == nil {
		t.Fatal("expected non-nil error when shutdown deadline expires with unpersisted events")
	}

	mu.Lock()
	defer mu.Unlock()
	if timeoutEvents != 4 || timeoutReason != FailureReasonShutdownTimeout {
		t.Fatalf("expected shutdown timeout handler with 4 events, got count=%d reason=%q", timeoutEvents, timeoutReason)
	}
	if metrics.AnalyticsFailedEvents.Load() != 4 {
		t.Fatalf("expected AnalyticsFailedEvents=4 on shutdown timeout, got %d", metrics.AnalyticsFailedEvents.Load())
	}
}

func TestTrackerJitteredBackoffBounds(t *testing.T) {
	tracker := NewTracker(&spyAnalyticsRepo{}, "salt", 16, 4, time.Second, nil, nil).
		WithRetryPolicy(5, 100*time.Millisecond).
		WithMaxRetryBackoff(300 * time.Millisecond)

	for i := 0; i < 50; i++ {
		d1 := tracker.computeJitteredBackoff(1)
		if d1 < 50*time.Millisecond || d1 > 100*time.Millisecond {
			t.Fatalf("attempt 1 backoff out of [50ms,100ms]: %v", d1)
		}
		d2 := tracker.computeJitteredBackoff(2)
		if d2 < 100*time.Millisecond || d2 > 200*time.Millisecond {
			t.Fatalf("attempt 2 backoff out of [100ms,200ms]: %v", d2)
		}
		d3 := tracker.computeJitteredBackoff(3)
		if d3 < 150*time.Millisecond || d3 > 300*time.Millisecond {
			t.Fatalf("attempt 3 capped backoff out of [150ms,300ms]: %v", d3)
		}
	}
}

func TestTrackerShutdownWithoutStartDrainsBufferedEvents(t *testing.T) {
	repo := &spyAnalyticsRepo{}
	metrics := observability.NewMetrics()
	tracker := NewTracker(repo, "salt", 16, 4, 50*time.Millisecond, metrics, nil)

	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		tracker.Enqueue("lnk_nostart", "203.0.113.11", "Mozilla/5.0", "", "US", now)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown without Start failed: %v", err)
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.total != 3 || metrics.AnalyticsFlushedTotal.Load() != 3 {
		t.Fatalf("expected 3 buffered events drained without Start, got repo=%d metric=%d",
			repo.total, metrics.AnalyticsFlushedTotal.Load())
	}
}

func TestTrackerConcurrentEnqueueDuringShutdownNeverPanics(t *testing.T) {
	repo := &spyAnalyticsRepo{}
	metrics := observability.NewMetrics()
	tracker := NewTracker(repo, "salt", 1024, 20, 10*time.Millisecond, metrics, nil)
	tracker.Start()

	const producers = 32
	var wg sync.WaitGroup
	var accepted atomic.Int64
	stopProducing := make(chan struct{})

	wg.Add(producers)
	for i := 0; i < producers; i++ {
		go func() {
			defer wg.Done()
			now := time.Now().UTC()
			for {
				select {
				case <-stopProducing:
					return
				default:
					if tracker.Enqueue("lnk_race", "198.51.100.1", "Mozilla/5.0", "", "US", now) {
						accepted.Add(1)
					}
				}
			}
		}()
	}

	time.Sleep(15 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	close(stopProducing)
	wg.Wait()

	// Post-shutdown enqueue must safely return false (never panic).
	if tracker.Enqueue("lnk_after", "198.51.100.1", "Mozilla/5.0", "", "US", time.Now().UTC()) {
		t.Fatal("expected Enqueue after Shutdown to return false")
	}

	repo.mu.Lock()
	flushed := repo.total
	repo.mu.Unlock()
	if int64(flushed) != accepted.Load() {
		t.Fatalf("expected all %d accepted events to drain on shutdown, got %d", accepted.Load(), flushed)
	}
}

func TestTrackerShutdownWithoutStartDoesNotHang(t *testing.T) {
	repo := &spyAnalyticsRepo{}
	tracker := NewTracker(repo, "salt", 16, 4, 50*time.Millisecond, nil, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("expected immediate shutdown without Start, got %v", err)
	}
}
