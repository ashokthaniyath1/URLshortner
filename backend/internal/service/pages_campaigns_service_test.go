package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func setupPCTest(t *testing.T) (*PagesCampaignsService, string, string) {
	t.Helper()
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, []string{"phishing.test"})
	linkSvc := NewLinkService(repo, repo, cache.NoopCache{}, val, nil).WithTenancy(repo)
	tenancySvc := NewTenancyService(repo, "edge.relay.link")
	pcSvc := NewPagesCampaignsService(repo, repo, linkSvc)

	userID := "usr_pc_1"
	ws, err := tenancySvc.EnsurePersonalWorkspace(context.Background(), userID, "pc@example.com")
	if err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	return pcSvc, userID, ws.Workspace.ID
}

func TestPages_FreeQuotaAndPublicView(t *testing.T) {
	pcSvc, userID, wsID := setupPCTest(t)
	ctx := context.Background()

	p1, err := pcSvc.CreatePage(ctx, userID, wsID, domain.CreatePageInput{
		Slug:        "launch-hub",
		Title:       "Launch Hub",
		Bio:         "Official release links",
		Theme:       domain.PageThemeMonochrome,
		IsPublished: true,
		Blocks: []domain.PageBlock{
			{BlockType: domain.BlockTypeLink, Label: "Docs", URL: "https://example.com/docs", IsVisible: true},
		},
	})
	if err != nil {
		t.Fatalf("create page 1: %v", err)
	}

	viewed, err := pcSvc.ViewPublicPage(ctx, p1.Slug)
	if err != nil || viewed.ViewCount != 1 {
		t.Fatalf("expected 1 view on published page, got %+v err=%v", viewed, err)
	}

	// Second page succeeds (Free plan allows 2).
	if _, err := pcSvc.CreatePage(ctx, userID, wsID, domain.CreatePageInput{
		Slug:  "second-hub",
		Title: "Second Hub",
	}); err != nil {
		t.Fatalf("create page 2: %v", err)
	}

	// Third page must return 402 QUOTA_EXCEEDED.
	_, err = pcSvc.CreatePage(ctx, userID, wsID, domain.CreatePageInput{
		Slug:  "third-hub",
		Title: "Third Hub",
	})
	var appErr *apperror.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeQuotaExceeded || appErr.HTTPStatus != 402 {
		t.Fatalf("expected 402 QUOTA_EXCEEDED, got %v", err)
	}
}

func TestCampaigns_MultiChannelLinks(t *testing.T) {
	pcSvc, userID, wsID := setupPCTest(t)
	ctx := context.Background()

	camp, err := pcSvc.CreateCampaign(ctx, userID, wsID, domain.CreateCampaignInput{
		Name:               "Q4 Release",
		DefaultUTMCampaign: "q4_release",
		DefaultUTMMedium:   "social",
	})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}

	updated, err := pcSvc.AddCampaignLink(ctx, userID, wsID, camp.ID, domain.AddCampaignLinkInput{
		DestinationURL: "https://example.com/launch",
		ChannelLabel:   "LinkedIn",
		UTMSource:      "linkedin",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("add campaign link: %v", err)
	}
	if len(updated.Links) != 1 || updated.Links[0].ChannelLabel != "LinkedIn" {
		t.Fatalf("unexpected campaign links: %+v", updated.Links)
	}
}

func TestPages_RejectsSSRFAndAbuseBlockURLs(t *testing.T) {
	pcSvc, userID, wsID := setupPCTest(t)
	ctx := context.Background()

	cases := []struct {
		name     string
		url      string
		wantCode string
	}{
		{"ssrf metadata", "http://169.254.169.254/latest/meta-data", apperror.CodeSSRFBlockedHost},
		{"abuse host", "https://phishing.test/steal", apperror.CodeFailedAbuseCheck},
		{"javascript scheme", "javascript:alert(1)", apperror.CodeInvalidLongURL},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pcSvc.CreatePage(ctx, userID, wsID, domain.CreatePageInput{
				Slug:  "bad-page-" + string(rune('a'+i)),
				Title: "Bad Page",
				Blocks: []domain.PageBlock{
					{BlockType: domain.BlockTypeLink, Label: "Click", URL: tc.url, IsVisible: true},
				},
			})
			appErr := apperror.As(err)
			if appErr == nil || appErr.Code != tc.wantCode {
				t.Fatalf("expected %s for %q, got %v", tc.wantCode, tc.url, err)
			}
		})
	}
}

func TestPages_BatchedViewFlusherCoalescesConcurrentViews(t *testing.T) {
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	linkSvc := NewLinkService(repo, repo, cache.NoopCache{}, val, nil).WithTenancy(repo)
	tenancySvc := NewTenancyService(repo, "edge.relay.link")
	pcSvc := NewPagesCampaignsService(repo, repo, linkSvc)
	pcSvc.StartViewFlusher(20 * time.Millisecond)

	ctx := context.Background()
	userID := "usr_views_1"
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, "views@example.com")
	if err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	page, err := pcSvc.CreatePage(ctx, userID, ws.Workspace.ID, domain.CreatePageInput{
		Slug:        "viral-bio",
		Title:       "Viral Bio",
		IsPublished: true,
	})
	if err != nil {
		t.Fatalf("create page: %v", err)
	}

	const views = 50
	var wg sync.WaitGroup
	wg.Add(views)
	for i := 0; i < views; i++ {
		go func() {
			defer wg.Done()
			if _, err := pcSvc.ViewPublicPage(ctx, page.Slug); err != nil {
				t.Errorf("ViewPublicPage: %v", err)
			}
		}()
	}
	wg.Wait()

	drainCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := pcSvc.Shutdown(drainCtx); err != nil {
		t.Fatalf("pcSvc.Shutdown: %v", err)
	}

	persisted, err := repo.GetPageByID(ctx, page.ID)
	if err != nil {
		t.Fatalf("GetPageByID: %v", err)
	}
	if persisted.ViewCount != views {
		t.Fatalf("expected persisted ViewCount=%d after batched flush drain, got %d", views, persisted.ViewCount)
	}
}
