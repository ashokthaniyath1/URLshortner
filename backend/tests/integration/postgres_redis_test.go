package integration

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	"github.com/ashok/make-the-link-little/backend/internal/apperror"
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

func TestPostgresTransactionalQuotaAtomicityAndConcurrency(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping live PostgreSQL quota transaction test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := migrations.ApplyUp(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	repo := pgrepo.New(pool, "http://localhost:8080")
	val := validator.New([]string{"ltl.sh"}, nil)
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)
	linkSvc := service.NewLinkService(repo, repo, nil, val, observability.NewMetrics()).WithTenancy(repo)

	userID := uuid.NewString()
	email := "quota-it-" + userID[:8] + "@example.com"
	now := time.Now().UTC()
	if err := repo.CreateUser(ctx, &domain.User{
		ID: userID, Email: email, PasswordHash: "test-hash", Role: "user", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, email)
	if err != nil {
		t.Fatalf("EnsurePersonalWorkspace: %v", err)
	}
	orgID := ws.Organization.ID
	wsID := ws.Workspace.ID
	periodYM := now.Format("2006-01")

	if _, err := pool.Exec(ctx, `
		UPDATE subscriptions
		SET monthly_links_limit = 4, monthly_custom_backhalves_limit = 2
		WHERE org_id = $1`, orgID); err != nil {
		t.Fatalf("tighten subscription limits: %v", err)
	}

	// Concurrent creation against real PostgreSQL row locks.
	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount atomic.Int64
	var quotaCount atomic.Int64
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			defer wg.Done()
			<-start
			_, cErr := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
				DestinationURL: fmt.Sprintf("https://example.com/pg-race-%d", i),
				WorkspaceID:    wsID,
				OwnerID:        &userID,
			}, "127.0.0.1")
			if cErr == nil {
				okCount.Add(1)
				return
			}
			if appErr := apperror.As(cErr); appErr != nil && appErr.Code == apperror.CodeQuotaExceeded {
				quotaCount.Add(1)
				return
			}
			t.Errorf("unexpected error: %v", cErr)
		}()
	}
	close(start)
	wg.Wait()

	if okCount.Load() != 4 || quotaCount.Load() != workers-4 {
		t.Fatalf("expected 4 ok and %d quota errors, got ok=%d quota=%d", workers-4, okCount.Load(), quotaCount.Load())
	}
	_, usage, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM)
	if err != nil || usage.LinksCreated != 4 {
		t.Fatalf("expected usage.LinksCreated=4, got %+v err=%v", usage, err)
	}

	// Missing subscription must fail closed with SUBSCRIPTION_NOT_FOUND.
	if _, err := pool.Exec(ctx, `DELETE FROM subscriptions WHERE org_id = $1`, orgID); err != nil {
		t.Fatalf("delete subscription: %v", err)
	}
	if _, _, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM); apperror.As(err).Code != apperror.CodeSubscriptionNotFound {
		t.Fatalf("expected SUBSCRIPTION_NOT_FOUND after deleting subscription, got %v", err)
	}
}
