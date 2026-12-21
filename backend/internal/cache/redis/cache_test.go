package redis

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

func TestRedisCacheLifecycleAndGracefulFallback(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	metrics := observability.NewMetrics()
	c := New(client, 100*time.Millisecond, time.Hour, time.Minute, metrics, nil)
	ctx := context.Background()

	// 1. Initial lookup is a miss
	if entry, status := c.Get(ctx, "launch27"); entry != nil || status != cache.StatusMiss {
		t.Fatalf("expected MISS, got entry=%v status=%s", entry, status)
	}

	// 2. Store positive entry -> hit
	c.Set(ctx, "launch27", &cache.CachedLink{
		ID:             "lnk_1",
		DestinationURL: "https://example.com/v2",
		IsActive:       true,
	})
	entry, status := c.Get(ctx, "launch27")
	if status != cache.StatusHit || entry == nil || entry.DestinationURL != "https://example.com/v2" {
		t.Fatalf("expected HIT with destination, got entry=%+v status=%s", entry, status)
	}

	// 3. Invalidate -> miss again
	c.Invalidate(ctx, "launch27")
	if _, status := c.Get(ctx, "launch27"); status != cache.StatusMiss {
		t.Fatalf("expected MISS after invalidate, got %s", status)
	}

	// 4. Negative caching for unknown slug
	c.SetNotFound(ctx, "missing")
	if entry, status := c.Get(ctx, "missing"); entry != nil || status != cache.StatusNegHit {
		t.Fatalf("expected NEG_HIT, got entry=%v status=%s", entry, status)
	}

	// 5. Simulate Redis outage -> graceful non-panicking MISS + error metric
	mr.Close()
	if entry, status := c.Get(ctx, "launch27"); entry != nil || status != cache.StatusMiss {
		t.Fatalf("expected graceful MISS during outage, got entry=%v status=%s", entry, status)
	}
	if metrics.CacheErrorsTotal.Load() == 0 {
		t.Fatal("expected CacheErrorsTotal > 0 during simulated Redis outage")
	}
}
