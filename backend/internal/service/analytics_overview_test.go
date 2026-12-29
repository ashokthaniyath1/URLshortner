package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func TestWorkspaceAnalytics_RealTimeChannelsAndDeltas(t *testing.T) {
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	linkSvc := NewLinkService(repo, repo, cache.NoopCache{}, val, nil).WithTenancy(repo)
	tenancySvc := NewTenancyService(repo, "edge.relay.link")

	ctx := context.Background()
	userID := "usr_analytics_1"
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, "analytics@example.com")
	if err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}

	link, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/live",
		WorkspaceID:    ws.Workspace.ID,
		OwnerID:        &userID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create link: %v", err)
	}

	now := time.Now().UTC()
	prev := now.AddDate(0, 0, -9)
	err = repo.RecordClicksBatch(ctx, []domain.ClickEvent{
		{LinkID: link.ID, ClickedAt: prev, VisitorHash: "v0", ReferrerHost: "google.com", CountryCode: "US", DeviceType: "desktop", Channel: domain.ChannelLinkClick},
		{LinkID: link.ID, ClickedAt: now.Add(-2 * time.Minute), VisitorHash: "v1", ReferrerHost: "linkedin.com", CountryCode: "US", DeviceType: "mobile", Channel: domain.ChannelLinkClick},
		{LinkID: link.ID, ClickedAt: now.Add(-1 * time.Minute), VisitorHash: "v2", ReferrerHost: "direct", CountryCode: "IN", DeviceType: "mobile", Channel: domain.ChannelQRScan},
	})
	if err != nil {
		t.Fatalf("record clicks: %v", err)
	}

	stats, err := linkSvc.GetWorkspaceAnalytics(ctx, userID, ws.Workspace.ID, "", "all", 7)
	if err != nil {
		t.Fatalf("get workspace analytics: %v", err)
	}
	if stats.TotalClicks != 2 || stats.PrevTotalClicks != 1 || stats.DeltaPct != 100 {
		t.Fatalf("unexpected totals/delta: cur=%d prev=%d delta=%.1f", stats.TotalClicks, stats.PrevTotalClicks, stats.DeltaPct)
	}
	if stats.LinkClicks != 1 || stats.QRScans != 1 {
		t.Fatalf("expected 1 link click and 1 qr scan, got link=%d qr=%d", stats.LinkClicks, stats.QRScans)
	}
	if len(stats.RecentEvents) != 2 || stats.RecentEvents[0].Channel != domain.ChannelQRScan {
		t.Fatalf("unexpected recent events: %+v", stats.RecentEvents)
	}

	// Unscoped (workspace_id = nil) or other-workspace links must NOT leak into ws analytics.
	unscopedLink := &domain.Link{
		ID:             "lnk-unscoped-1",
		ShortCode:      "unscop1",
		DestinationURL: "https://example.com/unscoped",
		OwnerID:        &userID,
		WorkspaceID:    nil,
		IsActive:       true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := repo.Create(ctx, unscopedLink); err != nil {
		t.Fatalf("create unscoped link: %v", err)
	}
	if err := repo.RecordClicksBatch(ctx, []domain.ClickEvent{
		{LinkID: unscopedLink.ID, ClickedAt: now, VisitorHash: "v99", ReferrerHost: "direct", CountryCode: "US", DeviceType: "desktop", Channel: domain.ChannelLinkClick},
	}); err != nil {
		t.Fatalf("record unscoped click: %v", err)
	}
	statsAfter, err := linkSvc.GetWorkspaceAnalytics(ctx, userID, ws.Workspace.ID, "", "all", 7)
	if err != nil {
		t.Fatalf("get workspace analytics after unscoped click: %v", err)
	}
	if statsAfter.TotalClicks != 2 {
		t.Fatalf("unscoped link leaked into workspace analytics: expected 2 clicks, got %d", statsAfter.TotalClicks)
	}
}

func TestWorkspaceAnalytics_EmptyWorkspaceSerializesEmptyJSONArrays(t *testing.T) {
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	linkSvc := NewLinkService(repo, repo, cache.NoopCache{}, val, nil).WithTenancy(repo)
	tenancySvc := NewTenancyService(repo, "edge.relay.link")

	ctx := context.Background()
	userID := "usr_analytics_empty"
	ws, err := tenancySvc.EnsurePersonalWorkspace(ctx, userID, "empty@example.com")
	if err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}

	stats, err := linkSvc.GetWorkspaceAnalytics(ctx, userID, ws.Workspace.ID, "", "all", 14)
	if err != nil {
		t.Fatalf("get workspace analytics: %v", err)
	}
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatalf("marshal analytics: %v", err)
	}
	payload := string(raw)
	for _, field := range []string{`"top_referrers":[]`, `"top_countries":[]`, `"devices":[]`, `"recent_events":[]`} {
		if !strings.Contains(payload, field) {
			t.Fatalf("expected non-null empty array %s in JSON payload, got %s", field, payload)
		}
	}
}
