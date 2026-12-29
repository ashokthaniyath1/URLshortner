package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	rediscache "github.com/ashok/make-the-link-little/backend/internal/cache/redis"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func setupCachedLinkService(t *testing.T) (
	*service.LinkService,
	*service.TenancyService,
	*memory.Repository,
	*miniredis.Miniredis,
	*mockDNSResolver,
	*observability.Metrics,
) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	metrics := observability.NewMetrics()
	repo := memory.New("https://ltl.sh")
	linkCache := rediscache.New(rdb, 100*time.Millisecond, time.Hour, time.Minute, metrics, nil)
	val := validator.New([]string{"ltl.sh", "relay.link", "localhost"}, nil)
	linkSvc := service.NewLinkService(repo, repo, linkCache, val, metrics).
		WithTenancy(repo).
		WithDefaultHosts([]string{"ltl.sh", "relay.link", "localhost"})

	dns := &mockDNSResolver{
		txtRecords: make(map[string][]string),
		cnames:     make(map[string]string),
	}
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").
		WithDNSResolver(dns).
		WithDomainInvalidator(linkSvc.InvalidateCustomDomain)

	return linkSvc, tenancySvc, repo, mr, dns, metrics
}

func TestDefaultDomainCacheInvalidationAcrossHosts(t *testing.T) {
	ctx := context.Background()
	linkSvc, tenancySvc, _, mr, _, _ := setupCachedLinkService(t)

	userID := "user-cache-1"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "alice@example.com")
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	wsID := wsList[0].Workspace.ID

	created, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/v1",
		CustomSlug:     "launch27",
		WorkspaceID:    wsID,
		OwnerID:        &userID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateLink: %v", err)
	}

	// First resolve on ltl.sh -> MISS and populates canonical key link:slug:launch27
	res1, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh:443", "launch27")
	if err != nil || res1.DestinationURL != "https://example.com/v1" || res1.CacheStatus != cache.StatusMiss {
		t.Fatalf("expected MISS -> v1, got res=%+v err=%v", res1, err)
	}
	if !mr.Exists("link:slug:launch27") {
		t.Fatalf("expected canonical Redis key link:slug:launch27, got keys=%v", mr.Keys())
	}

	// Second resolve on alternate default host relay.link -> HIT on same canonical key
	res2, err := linkSvc.ResolveHostSlug(ctx, "relay.link", "launch27")
	if err != nil || res2.DestinationURL != "https://example.com/v1" || res2.CacheStatus != cache.StatusHit {
		t.Fatalf("expected HIT -> v1 on alternate default host, got res=%+v err=%v", res2, err)
	}

	// Update destination URL -> must evict cache immediately for all default hosts
	updatedURL := "https://example.com/v2"
	if _, err := linkSvc.UpdateLink(ctx, userID, created.ID, domain.UpdateLinkInput{
		DestinationURL: &updatedURL,
	}); err != nil {
		t.Fatalf("UpdateLink dest: %v", err)
	}
	res3, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "launch27")
	if err != nil || res3.DestinationURL != updatedURL || res3.CacheStatus != cache.StatusMiss {
		t.Fatalf("expected immediate MISS -> v2 after update, got res=%+v err=%v", res3, err)
	}

	// Pause link -> must immediately return 410 Gone (not stale 302 HIT)
	inactive := false
	if _, err := linkSvc.UpdateLink(ctx, userID, created.ID, domain.UpdateLinkInput{
		IsActive: &inactive,
	}); err != nil {
		t.Fatalf("UpdateLink pause: %v", err)
	}
	if _, err := linkSvc.ResolveHostSlug(ctx, "relay.link", "launch27"); apperror.As(err).Code != apperror.CodeLinkInactiveExpired {
		t.Fatalf("expected 410 LINK_INACTIVE_OR_EXPIRED after pause, got %v", err)
	}

	// Delete link -> must immediately return 404 Not Found
	if err := linkSvc.DeleteLink(ctx, userID, created.ID); err != nil {
		t.Fatalf("DeleteLink: %v", err)
	}
	if _, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "launch27"); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected 404 LINK_NOT_FOUND after delete, got %v", err)
	}
}

func TestCreateLinkEvictsNegativeCache(t *testing.T) {
	ctx := context.Background()
	linkSvc, tenancySvc, _, mr, _, _ := setupCachedLinkService(t)

	userID := "user-neg-1"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "neg@example.com")
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	wsID := wsList[0].Workspace.ID

	// Probe missing slug -> populates link:neg:freshslug
	if _, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "freshslug"); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected 404 on unknown slug, got %v", err)
	}
	if !mr.Exists("link:neg:freshslug") {
		t.Fatalf("expected negative cache key link:neg:freshslug, got keys=%v", mr.Keys())
	}

	// Create link with that slug -> negative cache must be evicted immediately
	if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/fresh",
		CustomSlug:     "freshslug",
		WorkspaceID:    wsID,
		OwnerID:        &userID,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateLink: %v", err)
	}

	res, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "freshslug")
	if err != nil || res.DestinationURL != "https://example.com/fresh" {
		t.Fatalf("expected immediate resolve after CreateLink evicted negative cache, got res=%+v err=%v", res, err)
	}
}

func TestStrictCustomDomainHostIsolationAndSpoofedHostDefense(t *testing.T) {
	ctx := context.Background()
	linkSvc, tenancySvc, _, mr, dns, _ := setupCachedLinkService(t)

	userID := "user-iso-1"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "brand@example.com")
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	wsID := wsList[0].Workspace.ID

	dom, err := tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
		Hostname: "go.brand.example",
	})
	if err != nil {
		t.Fatalf("AddCustomDomain: %v", err)
	}
	dns.txtRecords["_little-verify.go.brand.example"] = []string{dom.VerificationToken}
	dns.cnames["go.brand.example"] = "edge.relay.link."
	if _, err := tenancySvc.VerifyCustomDomain(ctx, userID, wsID, dom.ID); err != nil {
		t.Fatalf("VerifyCustomDomain: %v", err)
	}

	// Create default-only slug and shared slug across default + custom domain
	if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://default.example/only-default",
		CustomSlug:     "defaultonly",
		WorkspaceID:    wsID,
		OwnerID:        &userID,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateLink defaultonly: %v", err)
	}
	if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://default.example/shared",
		CustomSlug:     "shared",
		WorkspaceID:    wsID,
		OwnerID:        &userID,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateLink default shared: %v", err)
	}
	customShared, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://brand.example/shared-v1",
		CustomSlug:     "shared",
		WorkspaceID:    wsID,
		DomainID:       dom.ID,
		OwnerID:        &userID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateLink custom shared: %v", err)
	}

	// 1. Custom domain MUST NOT bleed into default-domain links
	if _, err := linkSvc.ResolveHostSlug(ctx, "go.brand.example", "defaultonly"); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected 404 for default-only slug requested on custom domain, got %v", err)
	}

	// 2. Spoofed / unknown hosts MUST return 404 and MUST NOT create any Redis keys
	for _, spoofHost := range []string{"spoofed-1.evil.test", "spoofed-2.evil.test:8443"} {
		if _, err := linkSvc.ResolveHostSlug(ctx, spoofHost, "defaultonly"); apperror.As(err).Code != apperror.CodeLinkNotFound {
			t.Fatalf("expected 404 for spoofed host %s, got %v", spoofHost, err)
		}
	}
	for _, k := range mr.Keys() {
		if strings.Contains(k, "spoofed-") {
			t.Fatalf("spoofed host polluted Redis cache with key %q", k)
		}
	}

	// 3. Updating custom-domain link invalidates custom key without affecting default key
	resDef, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "shared")
	if err != nil || resDef.DestinationURL != "https://default.example/shared" {
		t.Fatalf("unexpected default shared result: %+v err=%v", resDef, err)
	}
	resCust, err := linkSvc.ResolveHostSlug(ctx, "go.brand.example:443", "shared")
	if err != nil || resCust.DestinationURL != "https://brand.example/shared-v1" {
		t.Fatalf("unexpected custom shared result: %+v err=%v", resCust, err)
	}

	newBrandURL := "https://brand.example/shared-v2"
	if _, err := linkSvc.UpdateLink(ctx, userID, customShared.ID, domain.UpdateLinkInput{
		DestinationURL: &newBrandURL,
	}); err != nil {
		t.Fatalf("UpdateLink customShared: %v", err)
	}
	resCust2, err := linkSvc.ResolveHostSlug(ctx, "go.brand.example", "shared")
	if err != nil || resCust2.DestinationURL != newBrandURL || resCust2.CacheStatus != cache.StatusMiss {
		t.Fatalf("expected custom link MISS -> shared-v2, got res=%+v err=%v", resCust2, err)
	}
	resDef2, err := linkSvc.ResolveHostSlug(ctx, "ltl.sh", "shared")
	if err != nil || resDef2.DestinationURL != "https://default.example/shared" || resDef2.CacheStatus != cache.StatusHit {
		t.Fatalf("expected default link to remain cached HIT, got res=%+v err=%v", resDef2, err)
	}

	// 4. Deleting custom domain immediately stops serving cached links on that domain
	if err := tenancySvc.DeleteCustomDomain(ctx, userID, wsID, dom.ID); err != nil {
		t.Fatalf("DeleteCustomDomain: %v", err)
	}
	if _, err := linkSvc.ResolveHostSlug(ctx, "go.brand.example", "shared"); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected 404 immediately after deleting custom domain, got %v", err)
	}
}

type countingLinkRepo struct {
	repository.LinkRepository
	calls   atomic.Int64
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *countingLinkRepo) GetByHostAndShortCode(ctx context.Context, domainHost, shortCode string) (*domain.Link, error) {
	c.calls.Add(1)
	if c.started != nil {
		c.once.Do(func() { close(c.started) })
	}
	if c.release != nil {
		select {
		case <-c.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.LinkRepository.GetByHostAndShortCode(ctx, domainHost, shortCode)
}

type missBarrierCache struct {
	cache.LinkCache
	onGet func()
}

func (m *missBarrierCache) Get(ctx context.Context, shortCode string) (*cache.CachedLink, cache.LookupStatus) {
	entry, status := m.LinkCache.Get(ctx, shortCode)
	if m.onGet != nil {
		m.onGet()
	}
	return entry, status
}

func TestResolveHostSlugSingleflightCoalescingAndLeaderCancel(t *testing.T) {
	t.Run("coalesces concurrent cache misses into one repository query", func(t *testing.T) {
		mr := miniredis.RunT(t)
		rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })

		metrics := observability.NewMetrics()
		baseRepo := memory.New("https://ltl.sh")
		wrappedRepo := &countingLinkRepo{
			LinkRepository: baseRepo,
			started:        make(chan struct{}),
			release:        make(chan struct{}),
		}
		const workers = 32
		var allMissed sync.WaitGroup
		allMissed.Add(workers)
		linkCache := &missBarrierCache{
			LinkCache: rediscache.New(rdb, 250*time.Millisecond, time.Hour, time.Minute, metrics, nil),
			onGet:     allMissed.Done,
		}
		val := validator.New([]string{"ltl.sh"}, nil)
		linkSvc := service.NewLinkService(wrappedRepo, baseRepo, linkCache, val, metrics).
			WithDefaultHosts([]string{"ltl.sh"})

		if _, err := linkSvc.CreateLink(context.Background(), domain.CreateLinkInput{
			DestinationURL: "https://example.com/viral",
			CustomSlug:     "viral01",
		}, "127.0.0.1"); err != nil {
			t.Fatalf("CreateLink: %v", err)
		}

		var wg sync.WaitGroup
		errCh := make(chan error, workers)
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				res, err := linkSvc.ResolveHostSlug(context.Background(), "ltl.sh", "viral01")
				if err != nil {
					errCh <- err
					return
				}
				if res.DestinationURL != "https://example.com/viral" {
					errCh <- errors.New("unexpected destination url: " + res.DestinationURL)
				}
			}()
		}

		<-wrappedRepo.started
		// Wait until every worker has completed cache.Get (MISS) and entered singleflight.
		allMissed.Wait()
		time.Sleep(25 * time.Millisecond)
		close(wrappedRepo.release)
		wg.Wait()
		close(errCh)

		for err := range errCh {
			t.Fatalf("concurrent ResolveHostSlug failed: %v", err)
		}
		if got := wrappedRepo.calls.Load(); got != 1 {
			t.Fatalf("expected singleflight to coalesce %d misses into 1 DB call, got %d", workers, got)
		}
		if got := metrics.RedirectsTotal.Load(); got != workers {
			t.Fatalf("expected %d redirect metrics increments, got %d", workers, got)
		}
	})

	t.Run("leader context cancellation does not abort waiting caller", func(t *testing.T) {
		baseRepo := memory.New("https://ltl.sh")
		wrappedRepo := &countingLinkRepo{
			LinkRepository: baseRepo,
			started:        make(chan struct{}),
			release:        make(chan struct{}),
		}
		val := validator.New([]string{"ltl.sh"}, nil)
		linkSvc := service.NewLinkService(wrappedRepo, baseRepo, cache.NoopCache{}, val, observability.NewMetrics()).
			WithDefaultHosts([]string{"ltl.sh"})

		if _, err := linkSvc.CreateLink(context.Background(), domain.CreateLinkInput{
			DestinationURL: "https://example.com/resilient",
			CustomSlug:     "resil01",
		}, "127.0.0.1"); err != nil {
			t.Fatalf("CreateLink: %v", err)
		}

		leaderCtx, cancelLeader := context.WithCancel(context.Background())
		leaderErrCh := make(chan error, 1)
		go func() {
			_, err := linkSvc.ResolveHostSlug(leaderCtx, "ltl.sh", "resil01")
			leaderErrCh <- err
		}()

		<-wrappedRepo.started

		waiterResCh := make(chan *service.ResolveResult, 1)
		waiterErrCh := make(chan error, 1)
		go func() {
			res, err := linkSvc.ResolveHostSlug(context.Background(), "ltl.sh", "resil01")
			waiterResCh <- res
			waiterErrCh <- err
		}()

		time.Sleep(20 * time.Millisecond)
		cancelLeader()
		if err := <-leaderErrCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected leader context.Canceled, got %v", err)
		}

		close(wrappedRepo.release)
		if err := <-waiterErrCh; err != nil {
			t.Fatalf("expected waiter to succeed despite leader cancel, got %v", err)
		}
		res := <-waiterResCh
		if res == nil || res.DestinationURL != "https://example.com/resilient" {
			t.Fatalf("unexpected waiter result: %+v", res)
		}
	})
}
