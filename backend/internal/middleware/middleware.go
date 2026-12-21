package middleware

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

const RequestIDHeader = "X-Request-ID"
const requestIDContextKey = "request_id"

// GetRequestID retrieves the per-request correlation ID from Gin context.
func GetRequestID(c *gin.Context) string {
	if v, ok := c.Get(requestIDContextKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// RequestID propagates or generates a unique correlation ID for every request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(RequestIDHeader))
		if id == "" || len(id) > 64 {
			id = "req_" + uuid.NewString()
		}
		c.Set(requestIDContextKey, id)
		c.Writer.Header().Set(RequestIDHeader, id)
		c.Next()
	}
}

// SecurityHeaders applies baseline HTTP hardening headers to every response.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Next()
	}
}

// CORS enforces a strict origin allowlist from configuration.
func CORS(allowedOrigins []string) gin.HandlerFunc {
	allowSet := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		clean := strings.TrimRight(strings.TrimSpace(o), "/")
		if clean != "" {
			allowSet[clean] = struct{}{}
		}
	}
	return func(c *gin.Context) {
		origin := strings.TrimRight(c.GetHeader("Origin"), "/")
		if origin != "" {
			if _, ok := allowSet[origin]; ok {
				h := c.Writer.Header()
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Vary", "Origin")
				h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Max-Age", "600")
			}
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// StructuredLogger emits one structured JSON log entry per HTTP request and increments request metrics.
func StructuredLogger(logger *slog.Logger, metrics *observability.Metrics) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if metrics != nil {
			metrics.IncHTTPRequest()
		}
		latency := time.Since(start)
		logger.Info("http_request",
			"request_id", GetRequestID(c),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"latency_ms", float64(latency.Microseconds())/1000.0,
			"client_ip", c.ClientIP(),
		)
	}
}

// Recovery catches panics and returns the canonical JSON 500 error envelope without leaking stack traces.
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("http_panic_recovered",
					"request_id", GetRequestID(c),
					"path", c.Request.URL.Path,
					"panic", rec,
				)
				WriteError(c, apperror.Internal(nil))
				c.Abort()
			}
		}()
		c.Next()
	}
}

// WriteError emits the canonical JSON error envelope specified in API_SPEC.md.
func WriteError(c *gin.Context, err error) {
	appErr := apperror.As(err)
	body := gin.H{
		"code":       appErr.Code,
		"message":    appErr.Message,
		"request_id": GetRequestID(c),
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	}
	if appErr.Field != "" {
		body["field"] = appErr.Field
	}
	c.JSON(appErr.HTTPStatus, gin.H{"error": body})
}

// IPRateLimiter provides lightweight fixed-window token-bucket rate limiting per client IP.
type IPRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	rpm     int
	window  time.Duration
}

type bucket struct {
	tokens int
	reset  time.Time
}

// NewIPRateLimiter constructs an IP rate limiter allowing rpm requests per minute.
func NewIPRateLimiter(rpm int) *IPRateLimiter {
	if rpm <= 0 {
		rpm = 60
	}
	return &IPRateLimiter{
		buckets: make(map[string]*bucket),
		rpm:     rpm,
		window:  time.Minute,
	}
}

// Middleware returns a Gin middleware enforcing the configured IP limit.
func (rl *IPRateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !rl.allow(c.ClientIP(), time.Now()) {
			WriteError(c, apperror.TooManyRequests("Rate limit exceeded. Please retry shortly."))
			c.Abort()
			return
		}
		c.Next()
	}
}

func (rl *IPRateLimiter) allow(key string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	// Occasional bounded cleanup to avoid unbounded map growth.
	if len(rl.buckets) > 10000 {
		for k, b := range rl.buckets {
			if now.After(b.reset) {
				delete(rl.buckets, k)
			}
		}
	}

	b, ok := rl.buckets[key]
	if !ok || now.After(b.reset) {
		rl.buckets[key] = &bucket{
			tokens: rl.rpm - 1,
			reset:  now.Add(rl.window),
		}
		return true
	}
	if b.tokens <= 0 {
		return false
	}
	b.tokens--
	return true
}
