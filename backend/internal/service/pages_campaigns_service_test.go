package service

import (
	"context"
	"errors"
	"testing"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func setupPCTest(t *testing.T) (*PagesCampaignsService, string, string) {
	t.Helper()
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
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
