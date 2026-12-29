package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	rediscache "github.com/ashok/make-the-link-little/backend/internal/cache/redis"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

type stubBotVerifier struct {
	expectedToken string
}

func (s stubBotVerifier) Verify(_ context.Context, token, _ string) error {
	if s.expectedToken != "" && token != s.expectedToken {
		return apperror.BadRequest(apperror.CodeBotCheckFailed, "Invalid bot token.", "bot_token")
	}
	return nil
}

func setupTestServer(t *testing.T) (http.Handler, *analytics.Tracker, *miniredis.Miniredis) {
	return setupTestServerWithBot(t, auth.NoopBotVerifier{})
}

func setupTestServerWithBot(t *testing.T, bot auth.BotVerifier) (http.Handler, *analytics.Tracker, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	metrics := observability.NewMetrics()
	repo := memory.New("http://localhost:8080")
	linkCache := rediscache.New(rdb, 100*time.Millisecond, time.Hour, time.Minute, metrics, nil)
	tracker := analytics.NewTracker(repo, "test-salt-1234567890", 128, 10, 20*time.Millisecond, metrics, nil)
	tracker.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tracker.Shutdown(ctx)
	})

	val := validator.New([]string{"ltl.sh"}, []string{"phishing.test"})
	svc := service.NewLinkService(repo, repo, linkCache, val, metrics).
		WithAnonymousPolicy(bot, 7*24*time.Hour)

	jwtMgr := auth.NewJWTManager("test-jwt-secret-must-be-32-bytes-long!!", 15*time.Minute)
	authSvc := service.NewAuthService(repo, jwtMgr, 30*24*time.Hour)
	authHandler := NewAuthHandler(authSvc, false)
	h := New(svc, tracker, repo, linkCache, metrics, true)

	engine, err := NewRouter(h, RouterConfig{
		CORSAllowedOrigins:    []string{"http://localhost:5173"},
		TrustedProxies:        []string{"127.0.0.1"},
		RateLimitWriteRPM:     120,
		RateLimitAnonWriteRPM: 20,
		RateLimitReadRPM:      600,
		Authenticator:         authSvc,
		AuthHandler:           authHandler,
		Metrics:               metrics,
		ReleaseMode:           true,
	})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}
	return engine, tracker, mr
}

func doJSON(t *testing.T, srv http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	return doJSONAuth(t, srv, method, path, body, "", nil)
}

func doJSONAuth(t *testing.T, srv http.Handler, method, path string, body any, bearer string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:5173")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func registerUser(t *testing.T, srv http.Handler, email, password string) (domain.AuthTokenResponse, []*http.Cookie) {
	t.Helper()
	rec := doJSON(t, srv, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"email":    email,
		"password": password,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register %s failed: %d %s", email, rec.Code, rec.Body.String())
	}
	var res domain.AuthTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal register response: %v", err)
	}
	return res, rec.Result().Cookies()
}

func TestEndToEndLinkAndRedirectLifecycle(t *testing.T) {
	srv, tracker, mr := setupTestServer(t)

	// 1. Operational probes
	if rec := doJSON(t, srv, http.MethodGet, "/health/live", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health/live, got %d", rec.Code)
	}
	if rec := doJSON(t, srv, http.MethodGet, "/health/ready", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health/ready, got %d: %s", rec.Code, rec.Body.String())
	}

	// Register an authenticated user for link management tests.
	authRes, _ := registerUser(t, srv, "owner@example.com", "StrongPass!2026")
	token := authRes.AccessToken

	// 2. Reject SSRF, recursive loop, and reserved slug
	for _, tc := range []struct {
		url, slug, wantCode string
	}{
		{"http://127.0.0.1:9000/secret", "", "SSRF_BLOCKED_HOST"},
		{"https://ltl.sh/existing", "", "ALREADY_SHORT_LINK"},
		{"https://example.com/ok", "admin", "RESERVED_SLUG"},
		{"https://phishing.test/login", "", "FAILED_ABUSE_CHECK"},
	} {
		rec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
			"destination_url": tc.url,
			"custom_slug":     tc.slug,
		}, token, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s/%s, got %d: %s", tc.url, tc.slug, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.wantCode) {
			t.Fatalf("expected error code %s, got %s", tc.wantCode, rec.Body.String())
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Fatal("expected X-Request-ID header")
		}
	}

	// 3. Create link with custom slug and UTM tags
	createRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/release",
		"custom_slug":     "launch27",
		"title":           "Launch Post",
		"expires_in":      "30d",
		"utm": map[string]string{
			"utm_source":   "twitter",
			"utm_medium":   "social",
			"utm_campaign": "v2",
		},
	}, token, nil)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var created domain.Link
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created link: %v", err)
	}
	if !strings.Contains(created.DestinationURL, "utm_source=twitter") {
		t.Fatalf("expected UTM merged into destination_url, got %q", created.DestinationURL)
	}

	// 4. Duplicate custom slug -> 409 Conflict
	dupRec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
		"destination_url": "https://example.com/other",
		"custom_slug":     "launch27",
	}, token, nil)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", dupRec.Code, dupRec.Body.String())
	}

	// 5. First redirect: cache MISS -> 302 Found
	r1Req := httptest.NewRequest(http.MethodGet, "/launch27", nil)
	r1Req.Header.Set("User-Agent", "Mozilla/5.0 iPhone Mobile")
	r1Req.Header.Set("Referer", "https://t.co/link")
	r1Req.Header.Set("CF-IPCountry", "US")
	r1Rec := httptest.NewRecorder()
	srv.ServeHTTP(r1Rec, r1Req)
	if r1Rec.Code != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", r1Rec.Code)
	}
	if r1Rec.Header().Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected X-Cache-Status MISS on first hit, got %q", r1Rec.Header().Get("X-Cache-Status"))
	}
	if r1Rec.Header().Get("Cache-Control") != "private, max-age=0, no-cache" {
		t.Fatalf("unexpected Cache-Control: %q", r1Rec.Header().Get("Cache-Control"))
	}

	// 6. Second redirect: cache HIT -> 302 Found
	r2Rec := httptest.NewRecorder()
	srv.ServeHTTP(r2Rec, httptest.NewRequest(http.MethodGet, "/launch27", nil))
	if r2Rec.Code != http.StatusFound || r2Rec.Header().Get("X-Cache-Status") != "HIT" {
		t.Fatalf("expected 302 HIT, got code=%d cache=%q", r2Rec.Code, r2Rec.Header().Get("X-Cache-Status"))
	}

	// 7. Flush analytics via Shutdown and verify counts & breakdowns
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tracker.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("tracker shutdown: %v", err)
	}
	anaRec := doJSONAuth(t, srv, http.MethodGet, "/api/v1/links/"+created.ID+"/analytics?days=14", nil, token, nil)
	if anaRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on analytics, got %d: %s", anaRec.Code, anaRec.Body.String())
	}
	var ana domain.LinkAnalytics
	if err := json.Unmarshal(anaRec.Body.Bytes(), &ana); err != nil {
		t.Fatalf("unmarshal analytics: %v", err)
	}
	if ana.TotalClicks != 2 {
		t.Fatalf("expected 2 total clicks, got %d", ana.TotalClicks)
	}

	// 8. Pause link via PATCH -> synchronously invalidates Redis -> returns 410 Gone immediately
	inactive := false
	patchRec := doJSONAuth(t, srv, http.MethodPatch, "/api/v1/links/"+created.ID, map[string]any{"is_active": inactive}, token, nil)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH, got %d", patchRec.Code)
	}
	pausedRec := httptest.NewRecorder()
	srv.ServeHTTP(pausedRec, httptest.NewRequest(http.MethodGet, "/launch27", nil))
	if pausedRec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone after pause, got %d", pausedRec.Code)
	}

	// 9. Delete link -> 204 No Content -> 404 Not Found
	delRec := doJSONAuth(t, srv, http.MethodDelete, "/api/v1/links/"+created.ID, nil, token, nil)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d", delRec.Code)
	}
	notFoundRec := httptest.NewRecorder()
	srv.ServeHTTP(notFoundRec, httptest.NewRequest(http.MethodGet, "/launch27", nil))
	if notFoundRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found after delete, got %d", notFoundRec.Code)
	}

	// 10. Simulate Redis outage -> /health/ready stays 200 (degraded) and /metrics responds
	mr.Close()
	readyRec := doJSON(t, srv, http.MethodGet, "/health/ready", nil)
	if readyRec.Code != http.StatusOK || !strings.Contains(readyRec.Body.String(), `"degraded"`) {
		t.Fatalf("expected ready=200 degraded during Redis outage, got %d: %s", readyRec.Code, readyRec.Body.String())
	}
	metricsRec := doJSON(t, srv, http.MethodGet, "/metrics", nil)
	if metricsRec.Code != http.StatusOK || !strings.Contains(metricsRec.Body.String(), "ltl_redirects_total 2") {
		t.Fatalf("unexpected /metrics output: %d %s", metricsRec.Code, metricsRec.Body.String())
	}
}

func TestListLinksKeysetCursorPagination(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	authRes, _ := registerUser(t, srv, "cursor@example.com", "StrongPass!2026")
	token := authRes.AccessToken

	for i := 0; i < 5; i++ {
		rec := doJSONAuth(t, srv, http.MethodPost, "/api/v1/links", map[string]any{
			"destination_url": "https://example.com/item",
			"title":           "Link",
		}, token, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create link %d failed: %d %s", i, rec.Code, rec.Body.String())
		}
		time.Sleep(2 * time.Millisecond)
	}

	seen := make(map[string]struct{})
	cursor := ""
	pages := 0
	for {
		path := "/api/v1/links?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := doJSONAuth(t, srv, http.MethodGet, path, nil, token, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("page %d failed: %d %s", pages, rec.Code, rec.Body.String())
		}
		var page domain.LinkListResult
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("unmarshal page %d: %v", pages, err)
		}
		if page.Total != 5 {
			t.Fatalf("expected total=5, got %d", page.Total)
		}
		for _, item := range page.Items {
			if _, dup := seen[item.ID]; dup {
				t.Fatalf("duplicate link ID %s returned across cursor pages", item.ID)
			}
			seen[item.ID] = struct{}{}
		}
		pages++
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
		if pages > 5 {
			t.Fatal("cursor pagination did not terminate")
		}
	}

	if len(seen) != 5 || pages != 3 {
		t.Fatalf("expected 5 unique links across 3 pages, got %d links across %d pages", len(seen), pages)
	}
}
