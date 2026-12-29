package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func TestInternalWorkspaceAuthModeAndSecurityBoundaries(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	metrics := observability.NewMetrics()
	tracker := analytics.NewTracker(repo, "test-salt", 64, 10, 50*time.Millisecond, metrics, nil)
	tracker.Start()
	t.Cleanup(func() { _ = tracker.Shutdown(context.Background()) })

	val := validator.New([]string{"localhost", "ltl.sh"}, nil)
	linkSvc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, metrics).
		WithTenancy(repo)
	tenancySvc := service.NewTenancyService(repo, "edge.relay.link").WithValidator(val)
	qrSvc := service.NewQRService(repo, repo, linkSvc)
	pcSvc := service.NewPagesCampaignsService(repo, repo, linkSvc)

	jwtMgr := auth.NewJWTManager("internal-mode-test-secret-32-chars", 15*time.Minute)
	authSvc := service.NewAuthService(repo, jwtMgr, 24*time.Hour)

	// Provisioning is idempotent across repeated calls (e.g. restarts / multi-replica boot).
	u1, err := authSvc.EnsureInternalUser(ctx, "internal@relay.local")
	if err != nil {
		t.Fatalf("EnsureInternalUser failed: %v", err)
	}
	u2, err := authSvc.EnsureInternalUser(ctx, "INTERNAL@relay.local")
	if err != nil {
		t.Fatalf("second EnsureInternalUser failed: %v", err)
	}
	if u1.ID != u2.ID {
		t.Fatalf("expected idempotent internal user ID, got %s vs %s", u1.ID, u2.ID)
	}

	ws1, err := tenancySvc.EnsureInternalWorkspace(ctx, u1.ID)
	if err != nil {
		t.Fatalf("EnsureInternalWorkspace failed: %v", err)
	}
	ws2, err := tenancySvc.EnsureInternalWorkspace(ctx, u1.ID)
	if err != nil {
		t.Fatalf("second EnsureInternalWorkspace failed: %v", err)
	}
	if ws1.Workspace.ID != ws2.Workspace.ID {
		t.Fatalf("expected idempotent internal workspace ID, got %s vs %s", ws1.Workspace.ID, ws2.Workspace.ID)
	}
	if ws1.Organization.PlanTier != domain.PlanEnterprise {
		t.Fatalf("expected enterprise plan tier for internal workspace, got %q", ws1.Organization.PlanTier)
	}

	internalPrincipal := &domain.AuthPrincipal{
		UserID: u1.ID,
		Email:  u1.Email,
		Role:   u1.Role,
		Method: "jwt",
	}

	h := New(linkSvc, tracker, repo, cache.NoopCache{}, metrics, false)
	engine, err := NewRouter(h, RouterConfig{
		CORSAllowedOrigins:    []string{"http://localhost:5173"},
		RateLimitWriteRPM:     1000,
		RateLimitAnonWriteRPM: 1000,
		RateLimitReadRPM:      1000,
		Authenticator:         authSvc,
		InternalPrincipal:     internalPrincipal,
		AuthHandler:           NewAuthHandler(authSvc, false),
		TenancyHandler:        NewTenancyHandler(tenancySvc),
		QRHandler:             NewQRHandler(qrSvc),
		PagesCampaignsHandler: NewPagesCampaignsHandler(pcSvc),
		Metrics:               metrics,
	})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}

	// 1. Unauthenticated GET /api/v1/auth/me returns the internal user.
	meRec := doJSON(t, engine, http.MethodGet, "/api/v1/auth/me", nil)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), "internal@relay.local") {
		t.Fatalf("expected 200 internal user from /me, got %d: %s", meRec.Code, meRec.Body.String())
	}

	// 2. Unauthenticated GET /api/v1/workspaces returns the internal workspace.
	wsRec := doJSON(t, engine, http.MethodGet, "/api/v1/workspaces", nil)
	if wsRec.Code != http.StatusOK || !strings.Contains(wsRec.Body.String(), ws1.Workspace.ID) {
		t.Fatalf("expected 200 internal workspace, got %d: %s", wsRec.Code, wsRec.Body.String())
	}

	// 3. Unauthenticated link create, list, patch, and delete succeed under the internal owner.
	createRec := doJSON(t, engine, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/internal-doc",
		"custom_slug":     "int-doc",
		"expires_in":      "never",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating internal link, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var created domain.Link
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal link: %v", err)
	}
	if created.ExpiresAt != nil {
		t.Fatalf("expected permanent internal link (nil expires_at), got %v", created.ExpiresAt)
	}

	listRec := doJSON(t, engine, http.MethodGet, "/api/v1/links", nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "int-doc") {
		t.Fatalf("expected 200 listing internal link, got %d: %s", listRec.Code, listRec.Body.String())
	}

	patchRec := doJSON(t, engine, http.MethodPatch, "/api/v1/links/"+created.ID, map[string]any{
		"title": "Updated Internal Doc",
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating internal link, got %d: %s", patchRec.Code, patchRec.Body.String())
	}

	// 4. Security invariant: explicit invalid Bearer token MUST STILL be rejected with 401 (never fall back!).
	badBearer := doJSONAuth(t, engine, http.MethodGet, "/api/v1/links", nil, "not-a-valid-token", nil)
	if badBearer.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid Bearer token even in internal mode, got %d: %s", badBearer.Code, badBearer.Body.String())
	}

	// 5. Security invariant: explicit read-only API key MUST STILL be scope-restricted (never escalated!).
	mintRec := doJSON(t, engine, http.MethodPost, "/api/v1/api-keys", map[string]any{
		"label":  "Internal read-only bot",
		"scopes": []string{domain.ScopeLinksRead},
	})
	if mintRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 minting API key in internal mode, got %d: %s", mintRec.Code, mintRec.Body.String())
	}
	var keyResp domain.CreatedAPIKeyResponse
	_ = json.Unmarshal(mintRec.Body.Bytes(), &keyResp)

	roWrite := doJSONAuth(t, engine, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/should-deny",
	}, keyResp.Token, nil)
	if roWrite.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only API key write in internal mode, got %d: %s", roWrite.Code, roWrite.Body.String())
	}

	roMint := doJSONAuth(t, engine, http.MethodPost, "/api/v1/api-keys", map[string]any{
		"label":  "Escalation attempt",
		"scopes": []string{domain.ScopeLinksWrite},
	}, keyResp.Token, nil)
	if roMint.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for API key calling RequireJWT endpoint in internal mode, got %d: %s", roMint.Code, roMint.Body.String())
	}

	// 6. Default mode (InternalPrincipal == nil) still requires authentication.
	defaultEngine, err := NewRouter(h, RouterConfig{
		CORSAllowedOrigins:    []string{"http://localhost:5173"},
		RateLimitWriteRPM:     1000,
		RateLimitAnonWriteRPM: 1000,
		RateLimitReadRPM:      1000,
		Authenticator:         authSvc,
		AuthHandler:           NewAuthHandler(authSvc, false),
		TenancyHandler:        NewTenancyHandler(tenancySvc),
		Metrics:               metrics,
	})
	if err != nil {
		t.Fatalf("NewRouter (default mode) failed: %v", err)
	}
	if rec := doJSON(t, defaultEngine, http.MethodGet, "/api/v1/auth/me", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /me when internal mode is disabled, got %d", rec.Code)
	}
	if rec := doJSON(t, defaultEngine, http.MethodGet, "/api/v1/workspaces", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /workspaces when internal mode is disabled, got %d", rec.Code)
	}
	if rec := doJSON(t, defaultEngine, http.MethodGet, "/api/v1/links", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /links when internal mode is disabled, got %d", rec.Code)
	}
}
