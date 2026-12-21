package analytics

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

type spyAnalyticsRepo struct {
	mu      sync.Mutex
	batches [][]domain.ClickEvent
	total   int
	block   chan struct{}
}

func (s *spyAnalyticsRepo) RecordClicksBatch(_ context.Context, events []domain.ClickEvent) error {
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]domain.ClickEvent, len(events))
	copy(cp, events)
	s.batches = append(s.batches, cp)
	s.total += len(events)
	return nil
}

func (s *spyAnalyticsRepo) GetLinkAnalytics(_ context.Context, _ string, _ int, _ time.Time) (*domain.LinkAnalytics, error) {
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
