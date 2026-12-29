package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

func TestIPRateLimiterDistributedRedisAndGracefulFallback(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	// Two independent limiter instances representing two horizontally scaled replicas.
	replicaA := NewIPRateLimiter(4).WithRedis(rdb, "api_write", 100*time.Millisecond, nil)
	replicaB := NewIPRateLimiter(4).WithRedis(rdb, "api_write", 100*time.Millisecond, nil)

	now := time.Date(2026, 12, 29, 10, 0, 10, 0, time.UTC)
	ctx := context.Background()

	// Alternating requests across replicas A and B must share the single 4-RPM quota.
	for i := 0; i < 4; i++ {
		rl := replicaA
		if i%2 == 1 {
			rl = replicaB
		}
		ok, _, _ := rl.check(ctx, "203.0.113.42", now)
		if !ok {
			t.Fatalf("expected request %d across replicas to be allowed", i+1)
		}
	}

	// 5th request on either replica must be denied!
	if ok, _, retry := replicaA.check(ctx, "203.0.113.42", now); ok || retry <= 0 {
		t.Fatalf("expected 5th request to be denied with Retry-After > 0, got ok=%v retry=%d", ok, retry)
	}
	if ok, _, _ := replicaB.check(ctx, "203.0.113.42", now); ok {
		t.Fatal("expected 5th request on replica B to be denied")
	}

	// Simulate Redis outage -> gracefully falls back to local sharded limiter without error/blocking.
	mr.Close()
	for i := 0; i < 4; i++ {
		if ok, _, _ := replicaA.check(ctx, "198.51.100.7", now); !ok {
			t.Fatalf("expected fallback request %d to succeed during Redis outage", i+1)
		}
	}
	if ok, _, _ := replicaA.check(ctx, "198.51.100.7", now); ok {
		t.Fatal("expected local fallback limiter to enforce limit on 5th request")
	}
}

func TestIPRateLimiterSlidingWindowHeadersAndBoundedMemory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rl := NewIPRateLimiter(2)

	engine := gin.New()
	engine.GET("/ping", rl.Middleware(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.RemoteAddr = "198.51.100.9:12345"
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i+1, rec.Code)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "2" {
			t.Fatalf("expected X-RateLimit-Limit=2, got %q", rec.Header().Get("X-RateLimit-Limit"))
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.RemoteAddr = "198.51.100.9:12345"
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd request, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}

	// Verify sliding window prevents 2x boundary burst:
	// 2 requests at t=50s + 1 request at t=65s (weighted prev = 2*(55/60) = 1.83; 1.83+1 > 2 -> denied!)
	sw := NewIPRateLimiter(2)
	t1 := time.Date(2026, 12, 29, 10, 0, 50, 0, time.UTC)
	sw.allowLocal("10.1.2.3", t1)
	sw.allowLocal("10.1.2.3", t1)
	t2 := time.Date(2026, 12, 29, 10, 1, 5, 0, time.UTC)
	if ok, _, _ := sw.allowLocal("10.1.2.3", t2); ok {
		t.Fatal("expected sliding window to prevent 2x boundary burst")
	}

	// Verify hard memory bound under IP-spoofing flood (> 40,000 unique IPs)
	flood := NewIPRateLimiter(60)
	now := time.Now()
	for i := 0; i < 40000; i++ {
		flood.allowLocal(fmt.Sprintf("203.0.%d.%d", (i/256)%256, i%256), now)
	}
	maxAllowed := numLimiterShards * maxBucketsPerShard
	if got := flood.localBucketCount(); got > maxAllowed {
		t.Fatalf("expected bounded local bucket count <= %d, got %d", maxAllowed, got)
	}
}

func TestIPRateLimiterConcurrentSafety(t *testing.T) {
	rl := NewIPRateLimiter(10)
	const workers = 32
	var wg sync.WaitGroup
	var allowed atomic.Int64
	now := time.Now()

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if ok, _, _ := rl.check(context.Background(), "203.0.113.99", now); ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != 10 {
		t.Fatalf("expected exactly 10 concurrent requests allowed, got %d", got)
	}
}

func TestMaxBodyBytesWithOverrides(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(MaxBodyBytesWithOverrides(64, map[string]int64{
		"/links/bulk": 256,
	}))
	echo := func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			if IsMaxBytesError(err) {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusOK)
	}
	engine.POST("/api/v1/links", echo)
	engine.POST("/api/v1/workspaces/ws1/links/bulk", echo)

	// Standard route rejects > 64 bytes via Content-Length check
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(strings.Repeat("a", 80))))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Fatalf("expected 413 PAYLOAD_TOO_LARGE, got %d %s", rec.Code, rec.Body.String())
	}

	// Chunked body (ContentLength = -1) still triggers MaxBytesReader
	recChunked := httptest.NewRecorder()
	reqChunked := httptest.NewRequest(http.MethodPost, "/api/v1/links", bytes.NewReader(bytes.Repeat([]byte("b"), 80)))
	reqChunked.ContentLength = -1
	engine.ServeHTTP(recChunked, reqChunked)
	if recChunked.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on chunked oversized body, got %d", recChunked.Code)
	}

	// Bulk override allows 120 bytes (above 64 default, below 256 override)
	recBulkOK := httptest.NewRecorder()
	engine.ServeHTTP(recBulkOK, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws1/links/bulk", strings.NewReader(strings.Repeat("c", 120))))
	if recBulkOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on bulk route within override cap, got %d", recBulkOK.Code)
	}

	// Bulk override rejects > 256 bytes
	recBulkTooBig := httptest.NewRecorder()
	engine.ServeHTTP(recBulkTooBig, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws1/links/bulk", strings.NewReader(strings.Repeat("d", 300))))
	if recBulkTooBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on bulk route exceeding override cap, got %d", recBulkTooBig.Code)
	}
}

func TestRequestIDSanitizationAndLogIPPrivacy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	metrics := observability.NewMetrics()

	engine := gin.New()
	engine.Use(RequestID(), StructuredLoggerWithSalt(logger, metrics, "test-log-salt-32-chars-minimum!!"))
	engine.GET("/ok", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// 1. Safe client Request-ID is preserved
	reqOK := httptest.NewRequest(http.MethodGet, "/ok", nil)
	reqOK.RemoteAddr = "203.0.113.77:5555"
	reqOK.Header.Set(RequestIDHeader, "client_req-123.4")
	recOK := httptest.NewRecorder()
	engine.ServeHTTP(recOK, reqOK)
	if got := recOK.Header().Get(RequestIDHeader); got != "client_req-123.4" {
		t.Fatalf("expected valid client X-Request-ID preserved, got %q", got)
	}

	// 2. Malicious / non-alphanumeric Request-ID is replaced
	for _, bad := range []string{"bad id spaces", `quote"inj`, "ctrl\nline", strings.Repeat("x", 65)} {
		reqBad := httptest.NewRequest(http.MethodGet, "/ok", nil)
		reqBad.RemoteAddr = "203.0.113.77:5555"
		reqBad.Header.Set(RequestIDHeader, bad)
		recBad := httptest.NewRecorder()
		engine.ServeHTTP(recBad, reqBad)
		got := recBad.Header().Get(RequestIDHeader)
		if !strings.HasPrefix(got, "req_") || got == bad {
			t.Fatalf("expected unsafe X-Request-ID %q to be regenerated, got %q", bad, got)
		}
	}

	// 3. Logs must NEVER contain raw client IP PII, and must contain pseudonymized client_ip_hash
	logs := logBuf.String()
	if strings.Contains(logs, "203.0.113.77") {
		t.Fatalf("raw client IP leaked into structured logs:\n%s", logs)
	}
	if !strings.Contains(logs, `"client_ip_hash"`) {
		t.Fatalf("expected client_ip_hash field in structured logs:\n%s", logs)
	}
	if metrics.HTTPStatus2xxTotal.Load() != 5 {
		t.Fatalf("expected 5 2xx requests recorded in metrics, got %d", metrics.HTTPStatus2xxTotal.Load())
	}
}
