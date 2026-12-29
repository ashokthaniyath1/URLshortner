package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

type mockDNSResolver struct {
	txtRecords map[string][]string
	cnames     map[string]string
}

func (m *mockDNSResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if recs, ok := m.txtRecords[name]; ok {
		return recs, nil
	}
	return nil, errors.New("nxdomain")
}

func (m *mockDNSResolver) LookupCNAME(_ context.Context, host string) (string, error) {
	if c, ok := m.cnames[host]; ok {
		return c, nil
	}
	return "", errors.New("no cname")
}

func TestTenancyCustomDomainVerificationAndHostSlugRouting(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	mockDNS := &mockDNSResolver{
		txtRecords: make(map[string][]string),
		cnames:     make(map[string]string),
	}
	tenancySvc := service.NewTenancyService(repo, "edge.little.link").WithDNSResolver(mockDNS)
	val := validator.New([]string{"localhost", "ltl.sh"}, nil)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
		WithTenancy(repo)

	userID := "user-m4-1"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "alice@brand.example")
	if err != nil {
		t.Fatalf("ListWorkspaces failed: %v", err)
	}
	if len(wsList) != 1 {
		t.Fatalf("expected 1 auto-provisioned workspace, got %d", len(wsList))
	}
	wsID := wsList[0].Workspace.ID

	// 1. Add custom domain
	dom, err := tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
		Hostname: "go.brand.example",
	})
	if err != nil {
		t.Fatalf("AddCustomDomain failed: %v", err)
	}
	if dom.DNSStatus != domain.DomainStatusPending {
		t.Fatalf("expected pending DNS status, got %s", dom.DNSStatus)
	}

	// 2. Creating a link on an unverified domain must fail with DOMAIN_NOT_VERIFIED
	_, err = linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/docs",
		WorkspaceID:    wsID,
		DomainID:       dom.ID,
		CustomSlug:     "launch",
		OwnerID:        &userID,
	}, "127.0.0.1")
	if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeDomainNotVerified {
		t.Fatalf("expected DOMAIN_NOT_VERIFIED, got %v", err)
	}

	// 3. Configure mock DNS TXT + CNAME and verify
	mockDNS.txtRecords["_little-verify.go.brand.example"] = []string{dom.VerificationToken}
	mockDNS.cnames["go.brand.example"] = "edge.little.link."
	verifiedDom, err := tenancySvc.VerifyCustomDomain(ctx, userID, wsID, dom.ID)
	if err != nil {
		t.Fatalf("VerifyCustomDomain failed: %v", err)
	}
	if verifiedDom.DNSStatus != domain.DomainStatusVerified || verifiedDom.TLSStatus != domain.TLSStatusActive {
		t.Fatalf("expected verified/active domain, got dns=%s tls=%s", verifiedDom.DNSStatus, verifiedDom.TLSStatus)
	}

	// 4. Create same slug "launch" on BOTH custom domain and default domain -> must not collide!
	customLink, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://brand.example/custom-target",
		WorkspaceID:    wsID,
		DomainID:       dom.ID,
		CustomSlug:     "launch",
		Tags:           []string{"q4", "launch"},
		OwnerID:        &userID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create custom domain link failed: %v", err)
	}
	if customLink.ShortURL != "https://go.brand.example/launch" {
		t.Fatalf("unexpected custom short URL: %s", customLink.ShortURL)
	}

	defaultLink, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://default.example/target",
		WorkspaceID:    wsID,
		CustomSlug:     "launch",
		OwnerID:        &userID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create default domain link with same slug failed: %v", err)
	}

	// 5. ResolveHostSlug isolates custom host from default host
	resCustom, err := linkSvc.ResolveHostSlug(ctx, "go.brand.example:443", "launch")
	if err != nil || resCustom.DestinationURL != "https://brand.example/custom-target" {
		t.Fatalf("expected custom target, got res=%+v err=%v", resCustom, err)
	}
	resDefault, err := linkSvc.ResolveHostSlug(ctx, "localhost:8080", "launch")
	if err != nil || resDefault.DestinationURL != "https://default.example/target" {
		t.Fatalf("expected default target, got res=%+v err=%v", resDefault, err)
	}

	// 6. Archive link -> returns 410 Gone on redirect and hidden from default ListLinks
	archived := true
	if _, err := linkSvc.UpdateLink(ctx, userID, defaultLink.ID, domain.UpdateLinkInput{IsArchived: &archived}); err != nil {
		t.Fatalf("archive link failed: %v", err)
	}
	if _, err := linkSvc.ResolveHostSlug(ctx, "localhost:8080", "launch"); apperror.As(err).Code != apperror.CodeLinkInactiveExpired {
		t.Fatalf("expected LINK_INACTIVE_OR_EXPIRED for archived link, got %v", err)
	}
	activeList, err := linkSvc.ListLinks(ctx, domain.LinkListFilter{OwnerID: &userID, Tag: "q4"})
	if err != nil || activeList.Total != 1 || activeList.Items[0].ID != customLink.ID {
		t.Fatalf("expected 1 link tagged q4, got %+v err=%v", activeList, err)
	}
}

func TestMonthlyCustomBackhalfQuotaEnforcement(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	tenancySvc := service.NewTenancyService(repo, "edge.little.link")
	val := validator.New([]string{"localhost", "ltl.sh"}, nil)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
		WithTenancy(repo)

	userID := "user-quota-1"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "quota@example.com")
	if err != nil {
		t.Fatalf("ListWorkspaces failed: %v", err)
	}
	wsID := wsList[0].Workspace.ID

	// Free plan allows 3 custom back-halves per month; 4th must return 402 QUOTA_EXCEEDED.
	for i, slug := range []string{"alias1", "alias2", "alias3"} {
		if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/" + slug,
			WorkspaceID:    wsID,
			CustomSlug:     slug,
			OwnerID:        &userID,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("custom alias %d failed unexpectedly: %v", i+1, err)
		}
	}

	_, err = linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/alias4",
		WorkspaceID:    wsID,
		CustomSlug:     "alias4",
		OwnerID:        &userID,
	}, "127.0.0.1")
	appErr := apperror.As(err)
	if appErr == nil || appErr.Code != apperror.CodeQuotaExceeded || appErr.HTTPStatus != 402 {
		t.Fatalf("expected 402 QUOTA_EXCEEDED on 4th custom alias, got %v", err)
	}
}

func TestConcurrentCustomSlugQuotaNoBypassAndDuplicateRefund(t *testing.T) {
	t.Run("atomic quota prevents concurrent custom back-half bypass", func(t *testing.T) {
		ctx := context.Background()
		repo := memory.New("http://localhost:8080")
		tenancySvc := service.NewTenancyService(repo, "edge.little.link")
		val := validator.New([]string{"localhost", "ltl.sh"}, nil)
		linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
			WithTenancy(repo)

		userID := "user-quota-race"
		wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "race@example.com")
		if err != nil {
			t.Fatalf("ListWorkspaces: %v", err)
		}
		wsID := wsList[0].Workspace.ID

		const workers = 15
		start := make(chan struct{})
		var wg sync.WaitGroup
		var createdCount atomic.Int64
		var quotaErrCount atomic.Int64

		wg.Add(workers)
		for i := 0; i < workers; i++ {
			slug := fmt.Sprintf("conc-%02d", i)
			go func(s string) {
				defer wg.Done()
				<-start
				_, cErr := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
					DestinationURL: "https://example.com/" + s,
					WorkspaceID:    wsID,
					CustomSlug:     s,
					OwnerID:        &userID,
				}, "127.0.0.1")
				if cErr == nil {
					createdCount.Add(1)
					return
				}
				if appErr := apperror.As(cErr); appErr != nil && appErr.Code == apperror.CodeQuotaExceeded {
					quotaErrCount.Add(1)
					return
				}
				t.Errorf("unexpected error for %s: %v", s, cErr)
			}(slug)
		}

		close(start)
		wg.Wait()

		if got := createdCount.Load(); got != 3 {
			t.Fatalf("expected exactly 3 custom links created under free quota, got %d", got)
		}
		if got := quotaErrCount.Load(); got != workers-3 {
			t.Fatalf("expected %d QUOTA_EXCEEDED responses, got %d", workers-3, got)
		}
	})

	t.Run("duplicate slug conflict refunds reserved quota", func(t *testing.T) {
		ctx := context.Background()
		repo := memory.New("http://localhost:8080")
		tenancySvc := service.NewTenancyService(repo, "edge.little.link")
		val := validator.New([]string{"localhost", "ltl.sh"}, nil)
		linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
			WithTenancy(repo)

		userID := "user-quota-refund"
		wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "refund@example.com")
		if err != nil {
			t.Fatalf("ListWorkspaces: %v", err)
		}
		wsID := wsList[0].Workspace.ID

		// Create first custom slug
		if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: "https://example.com/1",
			WorkspaceID:    wsID,
			CustomSlug:     "dup-slug",
			OwnerID:        &userID,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("first create: %v", err)
		}

		// Duplicate slug conflicts (409) several times — must NOT burn quota!
		for i := 0; i < 4; i++ {
			_, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
				DestinationURL: "https://example.com/dup",
				WorkspaceID:    wsID,
				CustomSlug:     "dup-slug",
				OwnerID:        &userID,
			}, "127.0.0.1")
			if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeKeywordAlreadyExists {
				t.Fatalf("expected KEYWORD_ALREADY_EXISTS on attempt %d, got %v", i+1, err)
			}
		}

		// Remaining 2 unique custom slugs under Free plan (limit 3) must still succeed!
		for _, slug := range []string{"unique-2", "unique-3"} {
			if _, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
				DestinationURL: "https://example.com/" + slug,
				WorkspaceID:    wsID,
				CustomSlug:     slug,
				OwnerID:        &userID,
			}, "127.0.0.1"); err != nil {
				t.Fatalf("expected %s to succeed after refunded conflicts, got %v", slug, err)
			}
		}
	})
}

func TestCustomDomainRejectsShortDomainsAndInvalidRedirects(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	val := validator.New([]string{"ltl.sh", "relay.link"}, []string{"phishing.test"})
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)

	userID := "user-dom-val"
	wsList, err := tenancySvc.ListWorkspaces(ctx, userID, "dom@example.com")
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	wsID := wsList[0].Workspace.ID

	for _, badHost := range []string{"ltl.sh", "sub.ltl.sh", "edge.relay.link", "phishing.test"} {
		_, err := tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
			Hostname: badHost,
		})
		if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeInvalidDomain {
			t.Fatalf("expected INVALID_DOMAIN for %q, got %v", badHost, err)
		}
	}

	if _, err := tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
		Hostname:        "go.cleanbrand.example",
		RootRedirectURL: "javascript:alert(1)",
	}); err == nil {
		t.Fatal("expected error for javascript: root_redirect_url")
	}

	if _, err := tenancySvc.AddCustomDomain(ctx, userID, wsID, domain.CreateCustomDomainInput{
		Hostname:            "go.cleanbrand.example",
		NotFoundRedirectURL: "http://127.0.0.1/internal",
	}); apperror.As(err).Code != apperror.CodeSSRFBlockedHost {
		t.Fatalf("expected SSRF_BLOCKED_HOST for internal not_found_redirect_url, got %v", err)
	}
}

func TestTenantIsolationWorkspaceListingAndOwnsLinkFailClosed(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	val := validator.New([]string{"ltl.sh"}, nil)
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, observability.NewMetrics()).
		WithTenancy(repo)

	aliceID := "user-alice"
	bobID := "user-bob"
	aliceWS, err := tenancySvc.ListWorkspaces(ctx, aliceID, "alice@example.com")
	if err != nil {
		t.Fatalf("alice workspace: %v", err)
	}
	if _, err := tenancySvc.ListWorkspaces(ctx, bobID, "bob@example.com"); err != nil {
		t.Fatalf("bob workspace: %v", err)
	}

	aliceLink, err := linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: "https://example.com/alice-secret",
		WorkspaceID:    aliceWS[0].Workspace.ID,
		OwnerID:        &aliceID,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create alice link: %v", err)
	}

	// Bob passing Alice's workspace_id to ListLinks must fail with 404 WORKSPACE_NOT_FOUND
	aliceWSID := aliceWS[0].Workspace.ID
	if _, err := linkSvc.ListLinks(ctx, domain.LinkListFilter{
		OwnerID:     &bobID,
		WorkspaceID: &aliceWSID,
	}); apperror.As(err).Code != apperror.CodeWorkspaceNotFound {
		t.Fatalf("expected WORKSPACE_NOT_FOUND when Bob queries Alice workspace, got %v", err)
	}

	// Empty ownerID MUST NOT access an owned link (ownsLink fails closed)
	if _, err := linkSvc.GetLink(ctx, "", aliceLink.ID); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected LINK_NOT_FOUND for empty ownerID accessing owned link, got %v", err)
	}
	if err := linkSvc.DeleteLink(ctx, "", aliceLink.ID); apperror.As(err).Code != apperror.CodeLinkNotFound {
		t.Fatalf("expected LINK_NOT_FOUND for empty ownerID deleting owned link, got %v", err)
	}
}
