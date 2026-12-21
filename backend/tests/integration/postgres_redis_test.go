package integration

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	rediscache "github.com/ashok/make-the-link-little/backend/internal/cache/redis"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	pgrepo "github.com/ashok/make-the-link-little/backend/internal/repository/postgres"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
	"github.com/ashok/make-the-link-little/backend/migrations"
)

func TestPostgresAndRedisIntegration(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping live PostgreSQL + Redis integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := migrations.ApplyUp(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	metrics := observability.NewMetrics()
	repo := pgrepo.New(pool, "http://localhost:8080")

	var linkCache *rediscache.Cache
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		rdb := goredis.NewClient(&goredis.Options{Addr: addr})
		t.Cleanup(func() { _ = rdb.Close() })
		linkCache = rediscache.New(rdb, 200*time.Millisecond, time.Hour, time.Minute, metrics, nil)
	}

	val := validator.New([]string{"ltl.sh"}, []string{"phishing.test"})

	var svc *service.LinkService
	if linkCache != nil {
		svc = service.NewLinkService(repo, repo, linkCache, val, metrics)
	} else {
		svc = service.NewLinkService(repo, repo, nil, val, metrics)
	}

	slug := "it_" + uuid.NewString()[:8]
	created, err := svc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/integration-test",
		CustomSlug:     slug,
		Title:          "Integration Link",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateLink: %v", err)
	}
	t.Cleanup(func() { _ = svc.DeleteLink(context.Background(), "", created.ID) })

	resolved, err := svc.ResolveSlug(ctx, slug)
	if err != nil || resolved.DestinationURL != "https://example.com/integration-test" {
		t.Fatalf("ResolveSlug failed: %+v err=%v", resolved, err)
	}

	tracker := analytics.NewTracker(repo, "integration-salt-0123456789abcdef", 64, 10, 50*time.Millisecond, metrics, nil)
	tracker.Start()
	tracker.Enqueue(created.ID, "203.0.113.5", "Mozilla/5.0", "https://github.com/test", "US", time.Now().UTC())
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("tracker shutdown: %v", err)
	}

	stats, err := svc.GetAnalytics(ctx, "", created.ID, 14)
	if err != nil {
		t.Fatalf("GetAnalytics: %v", err)
	}
	if stats.TotalClicks != 1 || stats.UniqueVisitors != 1 {
		t.Fatalf("expected 1 click / 1 unique, got %+v", stats)
	}
}
