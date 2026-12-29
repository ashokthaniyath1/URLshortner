package middleware

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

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
// Client-supplied IDs are strictly validated against [A-Za-z0-9._-]{1,64} to prevent log/header injection.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(RequestIDHeader))
		if !isValidRequestID(id) {
			id = "req_" + uuid.NewString()
		}
		c.Set(requestIDContextKey, id)
		c.Writer.Header().Set(RequestIDHeader, id)
		c.Next()
	}
}

func isValidRequestID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if !isAlphaNum && ch != '-' && ch != '_' && ch != '.' {
			return false
		}
	}
	return true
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

// MaxBodyBytes caps incoming request body size to protect memory from oversized payload DoS.
func MaxBodyBytes(limit int64) gin.HandlerFunc {
	return MaxBodyBytesWithOverrides(limit, nil)
}

// MaxBodyBytesWithOverrides caps incoming request body size using defaultLimit,
// allowing specific path suffixes (e.g. "/links/bulk") to specify a custom byte cap.
func MaxBodyBytesWithOverrides(defaultLimit int64, suffixLimits map[string]int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := defaultLimit
		path := c.Request.URL.Path
		for suffix, override := range suffixLimits {
			if suffix != "" && strings.HasSuffix(path, suffix) {
				limit = override
				break
			}
		}
		if limit > 0 {
			if c.Request.ContentLength > limit {
				WriteError(c, apperror.PayloadTooLarge("Request body exceeds maximum allowed size."))
				c.Abort()
				return
			}
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
			}
		}
		c.Next()
	}
}

// IsMaxBytesError reports whether err was caused by http.MaxBytesReader exceeding its limit.
func IsMaxBytesError(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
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

// StructuredLogger emits one structured JSON log entry per HTTP request and updates request metrics.
// Raw client IP addresses are pseudonymized before logging to avoid persisting IP PII in logs.
func StructuredLogger(logger *slog.Logger, metrics *observability.Metrics) gin.HandlerFunc {
	return StructuredLoggerWithSalt(logger, metrics, "")
}

// StructuredLoggerWithSalt emits structured JSON request logs using HMAC-pseudonymized client IPs
// and records HTTP status-class counters and latency histograms.
func StructuredLoggerWithSalt(logger *slog.Logger, metrics *observability.Metrics, ipHashSalt string) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		latency := time.Since(start)
		status := c.Writer.Status()
		if metrics != nil {
			metrics.ObserveHTTPRequest(status, latency)
		}
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		logger.Info("http_request",
			"request_id", GetRequestID(c),
			"method", c.Request.Method,
			"route", route,
			"path", c.Request.URL.Path,
			"status", status,
			"latency_ms", float64(latency.Microseconds())/1000.0,
			"client_ip_hash", PseudonymizeIP(c.ClientIP(), ipHashSalt),
		)
	}
}

// PseudonymizeIP returns a 16-hex-char non-reversible fingerprint of an IP address for log correlation.
func PseudonymizeIP(ip, salt string) string {
	trimmed := strings.TrimSpace(ip)
	if trimmed == "" {
		return ""
	}
	if salt != "" {
		mac := hmac.New(sha256.New, []byte(salt))
		mac.Write([]byte(trimmed))
		return hex.EncodeToString(mac.Sum(nil))[:16]
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])[:16]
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

const (
	numLimiterShards   = 32
	maxBucketsPerShard = 1024
)

// slidingWindowScript atomically enforces a 2-bucket sliding-window rate limit across replicas in 1 RTT.
// KEYS[1]: current window key, KEYS[2]: previous window key
// ARGV[1]: limit, ARGV[2]: window_ms, ARGV[3]: elapsed_ms, ARGV[4]: ttl_seconds
// Returns {allowed (1|0), remaining, retry_after_seconds}.
var slidingWindowScript = goredis.NewScript(`
local cur = tonumber(redis.call("GET", KEYS[1]) or "0")
local prev = tonumber(redis.call("GET", KEYS[2]) or "0")
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local elapsed_ms = tonumber(ARGV[3])
local ttl_sec = tonumber(ARGV[4])

local weight = (window_ms - elapsed_ms) / window_ms
if weight < 0 then weight = 0 end
local approx = prev * weight + cur

if approx + 1 > limit then
	local retry = math.ceil((window_ms - elapsed_ms) / 1000)
	if retry < 1 then retry = 1 end
	return {0, 0, retry}
end

local next_cur = redis.call("INCR", KEYS[1])
if next_cur == 1 then
	redis.call("EXPIRE", KEYS[1], ttl_sec)
end
local rem = math.floor(limit - (prev * weight + next_cur))
if rem < 0 then rem = 0 end
return {1, rem, 0}
`)

type limiterShard struct {
	mu        sync.Mutex
	buckets   map[string]*slidingBucket
	lastSweep time.Time
}

type slidingBucket struct {
	windowStart int64
	curCount    int
	prevCount   int
}

// IPRateLimiter provides horizontally scalable sliding-window rate limiting per client IP.
// When Redis is configured via WithRedis, limits are enforced atomically across all replicas
// with tight timeouts and automatic fallback to a 32-shard bounded in-memory limiter.
type IPRateLimiter struct {
	shards [numLimiterShards]limiterShard
	rpm    int
	window time.Duration

	redisClient   *goredis.Client
	namespace     string
	opTimeout     time.Duration
	logger        *slog.Logger
	lastWarnNanos atomic.Int64
}

// NewIPRateLimiter constructs an IP rate limiter allowing rpm requests per minute.
func NewIPRateLimiter(rpm int) *IPRateLimiter {
	if rpm <= 0 {
		rpm = 60
	}
	rl := &IPRateLimiter{
		rpm:    rpm,
		window: time.Minute,
	}
	for i := range rl.shards {
		rl.shards[i].buckets = make(map[string]*slidingBucket)
	}
	return rl
}

// WithRedis enables distributed atomic sliding-window enforcement backed by Redis
// with automatic graceful degradation to the local sharded fallback on Redis errors.
func (rl *IPRateLimiter) WithRedis(client *goredis.Client, namespace string, opTimeout time.Duration, logger *slog.Logger) *IPRateLimiter {
	if client == nil {
		return rl
	}
	if strings.TrimSpace(namespace) == "" {
		namespace = "default"
	}
	if opTimeout <= 0 {
		opTimeout = 50 * time.Millisecond
	}
	if logger == nil {
		logger = slog.Default()
	}
	rl.redisClient = client
	rl.namespace = namespace
	rl.opTimeout = opTimeout
	rl.logger = logger
	return rl
}

// Middleware returns a Gin middleware enforcing the configured IP limit.
func (rl *IPRateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, remaining, retryAfter := rl.check(c.Request.Context(), c.ClientIP(), time.Now())
		h := c.Writer.Header()
		h.Set("X-RateLimit-Limit", strconv.Itoa(rl.rpm))
		h.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		if !allowed {
			if retryAfter > 0 {
				h.Set("Retry-After", strconv.Itoa(retryAfter))
			}
			WriteError(c, apperror.TooManyRequests("Rate limit exceeded. Please retry shortly."))
			c.Abort()
			return
		}
		c.Next()
	}
}

func (rl *IPRateLimiter) check(ctx context.Context, key string, now time.Time) (allowed bool, remaining int, retryAfterSec int) {
	if rl.redisClient != nil {
		if ok, rem, retry, err := rl.allowRedis(ctx, key, now); err == nil {
			return ok, rem, retry
		} else {
			rl.logRedisDegraded(err, now)
		}
	}
	return rl.allowLocal(key, now)
}

func (rl *IPRateLimiter) allowRedis(ctx context.Context, key string, now time.Time) (bool, int, int, error) {
	windowMs := rl.window.Milliseconds()
	nowMs := now.UnixMilli()
	curWin := nowMs / windowMs
	elapsedMs := nowMs % windowMs
	ttlSec := int((rl.window.Seconds() * 2) + 1)

	curKey := "rl:" + rl.namespace + ":" + key + ":" + strconv.FormatInt(curWin, 10)
	prevKey := "rl:" + rl.namespace + ":" + key + ":" + strconv.FormatInt(curWin-1, 10)

	opCtx, cancel := context.WithTimeout(ctx, rl.opTimeout)
	defer cancel()

	res, err := slidingWindowScript.Run(opCtx, rl.redisClient, []string{curKey, prevKey},
		rl.rpm, windowMs, elapsedMs, ttlSec,
	).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	if len(res) < 3 {
		return false, 0, 0, nil
	}
	return res[0] == 1, int(res[1]), int(res[2]), nil
}

func (rl *IPRateLimiter) logRedisDegraded(err error, now time.Time) {
	if rl.logger == nil {
		return
	}
	nowNs := now.UnixNano()
	prev := rl.lastWarnNanos.Load()
	if nowNs-prev < int64(30*time.Second) {
		return
	}
	if rl.lastWarnNanos.CompareAndSwap(prev, nowNs) {
		rl.logger.Warn("redis rate limiter degraded to local sharded fallback",
			"namespace", rl.namespace,
			"error", err,
		)
	}
}

func (rl *IPRateLimiter) shardFor(key string) *limiterShard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &rl.shards[h.Sum32()%numLimiterShards]
}

func (rl *IPRateLimiter) allowLocal(key string, now time.Time) (bool, int, int) {
	windowMs := rl.window.Milliseconds()
	nowMs := now.UnixMilli()
	curWin := nowMs / windowMs
	elapsedMs := nowMs % windowMs

	shard := rl.shardFor(key)
	shard.mu.Lock()
	defer shard.mu.Unlock()

	if len(shard.buckets) >= maxBucketsPerShard && now.Sub(shard.lastSweep) >= rl.window {
		for k, b := range shard.buckets {
			if curWin-b.windowStart >= 2 {
				delete(shard.buckets, k)
			}
		}
		shard.lastSweep = now
	}

	b, ok := shard.buckets[key]
	if !ok {
		// Enforce hard per-shard memory ceiling under IP-spoofing floods without O(N) thrashing.
		if len(shard.buckets) >= maxBucketsPerShard {
			for k := range shard.buckets {
				delete(shard.buckets, k)
				break
			}
		}
		b = &slidingBucket{windowStart: curWin}
		shard.buckets[key] = b
	} else if curWin > b.windowStart {
		if curWin == b.windowStart+1 {
			b.prevCount = b.curCount
		} else {
			b.prevCount = 0
		}
		b.curCount = 0
		b.windowStart = curWin
	}

	weight := float64(windowMs-elapsedMs) / float64(windowMs)
	if weight < 0 {
		weight = 0
	}
	approx := float64(b.prevCount)*weight + float64(b.curCount)
	if approx+1 > float64(rl.rpm) {
		retry := int(math.Ceil(float64(windowMs-elapsedMs) / 1000.0))
		if retry < 1 {
			retry = 1
		}
		return false, 0, retry
	}

	b.curCount++
	rem := int(math.Floor(float64(rl.rpm) - (float64(b.prevCount)*weight + float64(b.curCount))))
	if rem < 0 {
		rem = 0
	}
	return true, rem, 0
}

// localBucketCount returns the total number of tracked IP entries across all local shards (for testing/diagnostics).
func (rl *IPRateLimiter) localBucketCount() int {
	total := 0
	for i := range rl.shards {
		rl.shards[i].mu.Lock()
		total += len(rl.shards[i].buckets)
		rl.shards[i].mu.Unlock()
	}
	return total
}
