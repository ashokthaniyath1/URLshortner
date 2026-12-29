package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func TestAuthLifecycleAndRefreshReuseDetection(t *testing.T) {
	srv, _, _ := setupTestServer(t)

	// 1. Register user
	regRes, regCookies := registerUser(t, srv, "alice@example.com", "StrongPass!2026")
	if regRes.AccessToken == "" || len(regCookies) == 0 {
		t.Fatal("expected access token and refresh cookie on register")
	}

	// Duplicate email -> 409
	dupRec := doJSON(t, srv, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"email":    "ALICE@example.com",
		"password": "AnotherStrongPassword!2026",
	})
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate email, got %d", dupRec.Code)
	}

	// 2. Wrong password -> 401
	badLogin := doJSON(t, srv, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    "alice@example.com",
		"password": "WrongPassword!2026",
	})
	if badLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %d", badLogin.Code)
	}

	// 3. Valid login + /me
	loginRec := doJSON(t, srv, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    "alice@example.com",
		"password": "StrongPass!2026",
	})
	if loginRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d", loginRec.Code)
	}
	var loginRes domain.AuthTokenResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginRes)
	loginCookies := loginRec.Result().Cookies()

	meRec := doJSONAuth(t, srv, http.MethodGet, "/api/v1/auth/me", nil, loginRes.AccessToken, nil)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), "alice@example.com") {
		t.Fatalf("unexpected /me response: %d %s", meRec.Code, meRec.Body.String())
	}

	// 4. Refresh rotation succeeds and issues a new cookie
	ref1 := doJSONAuth(t, srv, http.MethodPost, "/api/v1/auth/refresh", nil, "", loginCookies)
	if ref1.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh, got %d: %s", ref1.Code, ref1.Body.String())
	}
	rotatedCookies := ref1.Result().Cookies()

	// 5. Replaying the ALREADY-ROTATED loginCookies triggers replay defense and revokes ALL sessions
	replay := doJSONAuth(t, srv, http.MethodPost, "/api/v1/auth/refresh", nil, "", loginCookies)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on refresh replay, got %d", replay.Code)
	}
	// Because all sessions were revoked, even the newer rotatedCookies must now fail!
	afterReplay := doJSONAuth(t, srv, http.MethodPost, "/api/v1/auth/refresh", nil, "", rotatedCookies)
	if afterReplay.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after all-session revocation, got %d", afterReplay.Code)
	}

	// 6. Logout clears cookie and revokes session
	logoutRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/auth/logout", nil, "", regCookies)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on logout, got %d", logoutRec.Code)
	}
}

func TestScopedAPIKeysAndPrivilegeSeparation(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	alice, _ := registerUser(t, srv, "keys@example.com", "StrongPass!2026")

	// Mint read-only key
	roRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/api-keys", map[string]any{
		"label":  "Read-only dashboard",
		"scopes": []string{domain.ScopeLinksRead},
	}, alice.AccessToken, nil)
	if roRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating api key, got %d: %s", roRec.Code, roRec.Body.String())
	}
	var roKey domain.CreatedAPIKeyResponse
	_ = json.Unmarshal(roRec.Body.Bytes(), &roKey)
	if !strings.HasPrefix(roKey.Token, "ltl_live_") {
		t.Fatalf("expected ltl_live_ prefix, got %q", roKey.Token)
	}

	// Read-only key can list links (200)
	if listRec := doJSONAuth(t, srv, http.MethodGet, "/api/v1/links", nil, roKey.Token, nil); listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing links with links:read key, got %d", listRec.Code)
	}
	// Read-only key cannot create links (403 INSUFFICIENT_SCOPE)
	writeDeny := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/blocked",
	}, roKey.Token, nil)
	if writeDeny.Code != http.StatusForbidden || !strings.Contains(writeDeny.Body.String(), "INSUFFICIENT_SCOPE") {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE, got %d %s", writeDeny.Code, writeDeny.Body.String())
	}
	// API keys cannot mint other API keys (403 FORBIDDEN - requires JWT)
	mintDeny := doJSONAuth(t, srv, http.MethodPost, "/api/v1/api-keys", map[string]any{
		"label":  "Escalation attempt",
		"scopes": []string{domain.ScopeLinksWrite},
	}, roKey.Token, nil)
	if mintDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when API key attempts to create API key, got %d", mintDeny.Code)
	}

	// Mint write-scoped key and create a link
	rwRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/api-keys", map[string]any{
		"label":  "CI Publisher",
		"scopes": []string{domain.ScopeLinksWrite, domain.ScopeLinksRead},
	}, alice.AccessToken, nil)
	var rwKey domain.CreatedAPIKeyResponse
	_ = json.Unmarshal(rwRec.Body.Bytes(), &rwKey)

	okCreate := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/via-api-key",
	}, rwKey.Token, nil)
	if okCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 with links:write key, got %d: %s", okCreate.Code, okCreate.Body.String())
	}

	// Revoke key -> subsequent calls return 401
	revRec := doJSONAuth(t, srv, http.MethodDelete, "/api/v1/api-keys/"+rwKey.ID, nil, alice.AccessToken, nil)
	if revRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 revoking api key, got %d", revRec.Code)
	}
	afterRevoke := doJSONAuth(t, srv, http.MethodGet, "/api/v1/links", nil, rwKey.Token, nil)
	if afterRevoke.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after key revocation, got %d", afterRevoke.Code)
	}
}

func TestTenantIsolation(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	alice, _ := registerUser(t, srv, "tenant-a@example.com", "StrongPass!2026")
	bob, _ := registerUser(t, srv, "tenant-b@example.com", "StrongPass!2026")

	// Alice creates a link
	cRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/alice-private",
		"custom_slug":     "alice-only",
	}, alice.AccessToken, nil)
	if cRec.Code != http.StatusCreated {
		t.Fatalf("alice create failed: %d", cRec.Code)
	}
	var link domain.Link
	_ = json.Unmarshal(cRec.Body.Bytes(), &link)

	// Bob cannot GET, PATCH, DELETE, or read analytics of Alice's link (404 to avoid ID enumeration)
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/links/" + link.ID, nil},
		{http.MethodPatch, "/api/v1/links/" + link.ID, map[string]any{"is_active": false}},
		{http.MethodDelete, "/api/v1/links/" + link.ID, nil},
		{http.MethodGet, "/api/v1/links/" + link.ID + "/analytics", nil},
	} {
		rec := doJSONAuth(t, srv, tc.method, tc.path, tc.body, bob.AccessToken, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-tenant %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Bob's list must be empty
	listRec := doJSONAuth(t, srv, http.MethodGet, "/api/v1/links", nil, bob.AccessToken, nil)
	var listRes domain.LinkListResult
	_ = json.Unmarshal(listRec.Body.Bytes(), &listRes)
	if listRes.Total != 0 {
		t.Fatalf("expected 0 links for Bob, got %d", listRes.Total)
	}
}

func TestAnonymousLinkBotCheckAndSevenDayExpiryCap(t *testing.T) {
	srv, _, _ := setupTestServerWithBot(t, stubBotVerifier{expectedToken: "valid-turnstile-token"})

	// Missing bot token -> 400 BOT_CHECK_FAILED
	noBot := doJSON(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/anon",
	})
	if noBot.Code != http.StatusBadRequest || !strings.Contains(noBot.Body.String(), "BOT_CHECK_FAILED") {
		t.Fatalf("expected 400 BOT_CHECK_FAILED, got %d: %s", noBot.Code, noBot.Body.String())
	}

	// Valid bot token requesting 30d expiry -> capped to <= 7 days!
	okAnon := doJSON(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/anon-ok",
		"custom_slug":     "anon7d",
		"expires_in":      "30d",
		"bot_token":       "valid-turnstile-token",
	})
	if okAnon.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid anonymous link, got %d: %s", okAnon.Code, okAnon.Body.String())
	}
	var link domain.Link
	_ = json.Unmarshal(okAnon.Body.Bytes(), &link)
	if link.ExpiresAt == nil {
		t.Fatal("expected anonymous link to have an automatic expiration")
	}
	maxExpected := time.Now().UTC().Add(7*24*time.Hour + time.Minute)
	if link.ExpiresAt.After(maxExpected) {
		t.Fatalf("expected anonymous expiry <= 7 days, got %v", link.ExpiresAt)
	}

	// Public redirect works immediately without authentication
	redir := httptest.NewRecorder()
	srv.ServeHTTP(redir, httptest.NewRequest(http.MethodGet, "/anon7d", nil))
	if redir.Code != http.StatusFound || redir.Header().Get("Location") != "https://example.com/anon-ok" {
		t.Fatalf("expected 302 redirect for anonymous link, got %d loc=%q", redir.Code, redir.Header().Get("Location"))
	}
}

func TestAuthOriginGuardAndNoStoreHeaders(t *testing.T) {
	srv, _, _ := setupTestServer(t)

	regRec := doJSON(t, srv, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"email":    "csrf@example.com",
		"password": "StrongPass!2026",
	})
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register failed: %d %s", regRec.Code, regRec.Body.String())
	}
	if regRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on auth response, got %q", regRec.Header().Get("Cache-Control"))
	}
	cookies := regRec.Result().Cookies()

	// Cross-origin POST /refresh must be rejected with 403
	evilRefresh := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	evilRefresh.Header.Set("Origin", "https://evil.attacker.test")
	for _, ck := range cookies {
		evilRefresh.AddCookie(ck)
	}
	evilRec := httptest.NewRecorder()
	srv.ServeHTTP(evilRec, evilRefresh)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin refresh, got %d: %s", evilRec.Code, evilRec.Body.String())
	}

	// Cross-site Sec-Fetch-Site without Origin must also be rejected with 403
	secFetchReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	secFetchReq.Header.Set("Sec-Fetch-Site", "cross-site")
	for _, ck := range cookies {
		secFetchReq.AddCookie(ck)
	}
	secFetchRec := httptest.NewRecorder()
	srv.ServeHTTP(secFetchRec, secFetchReq)
	if secFetchRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site logout, got %d: %s", secFetchRec.Code, secFetchRec.Body.String())
	}

	// Allowed origin still refreshes cleanly
	okRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/auth/refresh", nil, "", cookies)
	if okRec.Code != http.StatusOK || okRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 200 + no-store on allowed origin refresh, got %d cc=%q", okRec.Code, okRec.Header().Get("Cache-Control"))
	}
}

func TestMetricsEndpointAuthAndFailClosed(t *testing.T) {
	metrics := observability.NewMetrics()
	repo := memory.New("http://localhost:8080")
	val := validator.New([]string{"ltl.sh"}, nil)
	svc := service.NewLinkService(repo, repo, cache.NoopCache{}, val, metrics)
	h := New(svc, nil, repo, cache.NoopCache{}, metrics, false)

	const secret = "metrics-scrape-token-must-be-32-chars!!"

	// 1. With METRICS_BEARER_TOKEN configured: requires exact Bearer token
	authedRouter, err := NewRouter(h, RouterConfig{
		CORSAllowedOrigins: []string{"http://localhost:5173"},
		TrustedProxies:     []string{"127.0.0.1"},
		RateLimitWriteRPM:  60,
		RateLimitReadRPM:   600,
		Metrics:            metrics,
		MetricsToken:       secret,
		MetricsFailClosed:  true,
		ReleaseMode:        true,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	noAuth := httptest.NewRecorder()
	authedRouter.ServeHTTP(noAuth, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if noAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without metrics token, got %d", noAuth.Code)
	}

	badAuth := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	badReq.Header.Set("Authorization", "Bearer wrong-token")
	authedRouter.ServeHTTP(badAuth, badReq)
	if badAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong metrics token, got %d", badAuth.Code)
	}

	okAuth := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	okReq.Header.Set("Authorization", "Bearer "+secret)
	authedRouter.ServeHTTP(okAuth, okReq)
	if okAuth.Code != http.StatusOK || !strings.Contains(okAuth.Body.String(), "ltl_http_requests_total") {
		t.Fatalf("expected 200 with valid metrics token, got %d %s", okAuth.Code, okAuth.Body.String())
	}

	// 2. Fail-closed on redirect router when staging/production omits METRICS_BEARER_TOKEN
	closedRedirect, err := NewRedirectRouter(h, RedirectRouterConfig{
		TrustedProxies:    []string{"127.0.0.1"},
		RateLimitReadRPM:  600,
		Metrics:           metrics,
		MetricsToken:      "",
		MetricsFailClosed: true,
		ReleaseMode:       true,
	})
	if err != nil {
		t.Fatalf("NewRedirectRouter: %v", err)
	}
	closedRec := httptest.NewRecorder()
	closedRedirect.ServeHTTP(closedRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if closedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 fail-closed when metrics token omitted in prod, got %d", closedRec.Code)
	}
}
