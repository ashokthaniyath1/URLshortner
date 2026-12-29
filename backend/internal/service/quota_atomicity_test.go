package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

type failingLinkRepo struct {
	repository.LinkRepository
	failCreateErr error
}

func (f *failingLinkRepo) CreateWithQuota(ctx context.Context, link *domain.Link, quota *domain.LinkQuotaCharge, tagNames []string) ([]string, error) {
	if f.failCreateErr != nil {
		return nil, f.failCreateErr
	}
	return f.LinkRepository.CreateWithQuota(ctx, link, quota, tagNames)
}

type failingTenancyRepo struct {
	repository.TenancyRepository
	wsErr error
}

func (f *failingTenancyRepo) GetWorkspaceForUser(ctx context.Context, userID, workspaceID string) (*domain.WorkspaceSummary, error) {
	if f.wsErr != nil {
		return nil, f.wsErr
	}
	return f.TenancyRepository.GetWorkspaceForUser(ctx, userID, workspaceID)
}

func (f *failingTenancyRepo) ListWorkspacesByUser(ctx context.Context, userID, periodYM string) ([]domain.WorkspaceSummary, error) {
	if f.wsErr != nil {
		return nil, f.wsErr
	}
	return f.TenancyRepository.ListWorkspacesByUser(ctx, userID, periodYM)
}

func TestAtomicLinkQuotaExhaustionAndConcurrentAccounting(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
		WithTenancy(repo)

	userID := "usr-atomic-quota"
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, "atomic@example.com")
	if err != nil {
		t.Fatalf("EnsurePersonalWorkspace: %v", err)
	}
	orgID := ws.Organization.ID
	wsID := ws.Workspace.ID
	periodYM := time.Now().UTC().Format("2006-01")

	// Set tight monthly quotas: 5 total links, 2 custom aliases.
	repo.SetOrgEntitlements(orgID, domain.PlanEntitlements{
		PlanTier:                     domain.PlanFree,
		Status:                       domain.SubscriptionStatusActive,
		MonthlyLinksLimit:            5,
		MonthlyCustomBackhalvesLimit: 2,
		MonthlyQRCodesLimit:          2,
		MaxCustomDomains:             1,
		AnalyticsRetentionDays:       30,
	})

	// Seed one custom slug ("taken-slug") so concurrent duplicate attempts also run in parallel.
	if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/seed",
		WorkspaceID:    wsID,
		CustomSlug:     "taken-slug",
		OwnerID:        &userID,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("seed create failed: %v", err)
	}

	// Remaining capacity: 4 links total, 1 custom slug.
	// Launch 25 concurrent workers: 8 unique custom slugs, 5 duplicate "taken-slug", 12 auto-slug links.
	const totalWorkers = 25
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okAuto atomic.Int64
	var okCustom atomic.Int64
	var dupErrs atomic.Int64
	var quotaErrs atomic.Int64

	wg.Add(totalWorkers)
	for i := 0; i < totalWorkers; i++ {
		i := i
		go func() {
			defer wg.Done()
			<-start
			in := domain.CreateLinkInput{
				DestinationURL: fmt.Sprintf("https://example.com/item-%d", i),
				WorkspaceID:    wsID,
				OwnerID:        &userID,
			}
			switch {
			case i < 8:
				in.CustomSlug = fmt.Sprintf("custom-%02d", i)
			case i < 13:
				in.CustomSlug = "taken-slug"
			}
			_, cErr := linkSvc.CreateLink(ctx, in, "127.0.0.1")
			if cErr == nil {
				if in.CustomSlug != "" {
					okCustom.Add(1)
				} else {
					okAuto.Add(1)
				}
				return
			}
			appErr := apperror.As(cErr)
			if appErr != nil && appErr.Code == apperror.CodeKeywordAlreadyExists {
				dupErrs.Add(1)
				return
			}
			if appErr != nil && appErr.Code == apperror.CodeQuotaExceeded {
				quotaErrs.Add(1)
				return
			}
			t.Errorf("worker %d unexpected error: %v", i, cErr)
		}()
	}

	close(start)
	wg.Wait()

	// Verify exact invariants:
	// - Total created links (including seed) == 5 (never exceeds MonthlyLinksLimit).
	// - Total custom links (including seed) <= 2 (never exceeds MonthlyCustomBackhalvesLimit).
	// - Recorded usage_counters match persisted links 1-for-1!
	listed, err := linkSvc.ListLinks(ctx, domain.LinkListFilter{OwnerID: &userID, WorkspaceID: &wsID, Limit: 100})
	if err != nil {
		t.Fatalf("ListLinks: %v", err)
	}
	_, usage, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM)
	if err != nil {
		t.Fatalf("GetEntitlementsAndUsage: %v", err)
	}

	totalCreated := 1 + okAuto.Load() + okCustom.Load()
	totalCustom := 1 + okCustom.Load()
	if totalCreated != 5 {
		t.Fatalf("expected exactly 5 total links created, got %d (auto=%d custom=%d)", totalCreated, okAuto.Load(), okCustom.Load())
	}
	if totalCustom > 2 {
		t.Fatalf("custom back-half limit bypassed: got %d > 2", totalCustom)
	}
	if int64(listed.Total) != totalCreated {
		t.Fatalf("persisted link count (%d) != successful creates (%d)", listed.Total, totalCreated)
	}
	if int64(usage.LinksCreated) != totalCreated {
		t.Fatalf("usage.LinksCreated (%d) != persisted link count (%d)", usage.LinksCreated, totalCreated)
	}
	if int64(usage.CustomBackhalvesUsed) != totalCustom {
		t.Fatalf("usage.CustomBackhalvesUsed (%d) != persisted custom link count (%d)", usage.CustomBackhalvesUsed, totalCustom)
	}
	if quotaErrs.Load() == 0 {
		t.Fatalf("expected QUOTA_EXCEEDED errors after exhaustion, got 0 (dupErrs=%d)", dupErrs.Load())
	}
}

func TestSubscriptionEdgeCasesAndFailClosedErrors(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
		WithTenancy(repo)

	userID := "usr-sub-edges"
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, "sub@example.com")
	if err != nil {
		t.Fatalf("EnsurePersonalWorkspace: %v", err)
	}
	orgID := ws.Organization.ID
	wsID := ws.Workspace.ID
	periodYM := time.Now().UTC().Format("2006-01")

	t.Run("missing subscription fails closed on GetEntitlementsAndUsage, CreateLink, and AddCustomDomain", func(t *testing.T) {
		repo.DeleteOrgEntitlements(orgID)

		_, _, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM)
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeSubscriptionNotFound {
			t.Fatalf("expected SUBSCRIPTION_NOT_FOUND from GetEntitlementsAndUsage, got %v", err)
		}

		_, err = linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/missing-sub",
			WorkspaceID:    wsID,
			OwnerID:        &userID,
		}, "127.0.0.1")
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeSubscriptionNotFound {
			t.Fatalf("expected SUBSCRIPTION_NOT_FOUND from CreateLink, got %v", err)
		}

		_, err = tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
			Hostname: "go.missing-sub.example",
		})
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeSubscriptionNotFound {
			t.Fatalf("expected SUBSCRIPTION_NOT_FOUND from AddCustomDomain, got %v", err)
		}
	})

	t.Run("inactive subscription (canceled / past_due) fails closed with SUBSCRIPTION_INACTIVE", func(t *testing.T) {
		for _, status := range []string{"canceled", "past_due", "suspended"} {
			repo.SetOrgEntitlements(orgID, domain.PlanEntitlements{
				PlanTier:                     domain.PlanPremium,
				Status:                       status,
				MonthlyLinksLimit:            1000,
				MonthlyCustomBackhalvesLimit: 100,
				MonthlyQRCodesLimit:          100,
				MaxCustomDomains:             5,
			})
			_, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
				DestinationURL: "https://example.com/inactive",
				WorkspaceID:    wsID,
				OwnerID:        &userID,
			}, "127.0.0.1")
			if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeSubscriptionInactive {
				t.Fatalf("status=%q: expected SUBSCRIPTION_INACTIVE, got %v", status, err)
			}
		}
	})

	t.Run("zero limit rejects creation instead of acting as unlimited", func(t *testing.T) {
		repo.SetOrgEntitlements(orgID, domain.PlanEntitlements{
			PlanTier:                     domain.PlanFree,
			Status:                       domain.SubscriptionStatusActive,
			MonthlyLinksLimit:            10,
			MonthlyCustomBackhalvesLimit: 0,
			MonthlyQRCodesLimit:          0,
			MaxCustomDomains:             0,
		})
		_, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/zero-custom",
			WorkspaceID:    wsID,
			CustomSlug:     "not-allowed",
			OwnerID:        &userID,
		}, "127.0.0.1")
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeQuotaExceeded {
			t.Fatalf("expected QUOTA_EXCEEDED for zero custom back-half limit, got %v", err)
		}
	})

	t.Run("negative corrupted limit fails closed with INTERNAL_ERROR", func(t *testing.T) {
		repo.SetOrgEntitlements(orgID, domain.PlanEntitlements{
			PlanTier:                     domain.PlanFree,
			Status:                       domain.SubscriptionStatusActive,
			MonthlyLinksLimit:            -5,
			MonthlyCustomBackhalvesLimit: 3,
			MonthlyQRCodesLimit:          2,
			MaxCustomDomains:             1,
		})
		_, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/neg-limit",
			WorkspaceID:    wsID,
			OwnerID:        &userID,
		}, "127.0.0.1")
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeInternalError {
			t.Fatalf("expected INTERNAL_ERROR for negative limit, got %v", err)
		}
	})

	t.Run("trialing subscription is permitted within quota", func(t *testing.T) {
		repo.SetOrgEntitlements(orgID, domain.PlanEntitlements{
			PlanTier:                     domain.PlanGrowth,
			Status:                       domain.SubscriptionStatusTrialing,
			MonthlyLinksLimit:            5,
			MonthlyCustomBackhalvesLimit: 2,
			MonthlyQRCodesLimit:          2,
			MaxCustomDomains:             1,
		})
		created, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/trial-ok",
			WorkspaceID:    wsID,
			OwnerID:        &userID,
		}, "127.0.0.1")
		if err != nil || created == nil {
			t.Fatalf("expected trialing subscription create to succeed, got %v", err)
		}
	})

	t.Run("authenticated user with no workspace fails closed instead of bypassing quota", func(t *testing.T) {
		noWSUser := "usr-without-workspace"
		_, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/no-ws",
			OwnerID:        &noWSUser,
		}, "127.0.0.1")
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeWorkspaceNotFound {
			t.Fatalf("expected WORKSPACE_NOT_FOUND for user without workspace, got %v", err)
		}
	})

	t.Run("database failures on workspace lookup or CreateWithQuota fail closed with zero quota consumed", func(t *testing.T) {
		repo.SetOrgEntitlements(orgID, domain.DefaultFreeEntitlements())
		_, beforeUsage, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM)
		if err != nil {
			t.Fatalf("GetEntitlementsAndUsage before: %v", err)
		}

		dbErr := apperror.Internal(errors.New("postgres read-only transaction"))
		svcFailWrite := service.NewLinkService(&failingLinkRepo{LinkRepository: repo, failCreateErr: dbErr}, repo, cache.NoopCache{}, val, nil).
			WithTenancy(repo)
		if _, err := svcFailWrite.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/db-fail",
			WorkspaceID:    wsID,
			OwnerID:        &userID,
		}, "127.0.0.1"); apperror.As(err).Code != apperror.CodeInternalError {
			t.Fatalf("expected INTERNAL_ERROR on CreateWithQuota DB failure, got %v", err)
		}

		svcFailWS := service.NewLinkService(repo, repo, cache.NoopCache{}, val, nil).
			WithTenancy(&failingTenancyRepo{TenancyRepository: repo, wsErr: dbErr})
		if _, err := svcFailWS.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/ws-db-fail",
			WorkspaceID:    wsID,
			OwnerID:        &userID,
		}, "127.0.0.1"); apperror.As(err).Code != apperror.CodeInternalError {
			t.Fatalf("expected INTERNAL_ERROR on workspace DB failure, got %v", err)
		}

		_, afterUsage, err := repo.GetEntitlementsAndUsage(ctx, orgID, periodYM)
		if err != nil {
			t.Fatalf("GetEntitlementsAndUsage after: %v", err)
		}
		if afterUsage != beforeUsage {
			t.Fatalf("failed DB operations mutated usage: before=%+v after=%+v", beforeUsage, afterUsage)
		}
	})
}
