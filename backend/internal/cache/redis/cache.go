package redis

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

const (
	positivePrefix = "link:slug:"
	negativePrefix = "link:neg:"
)

// Cache implements cache.LinkCache backed by Redis with tight timeouts and graceful degradation.
type Cache struct {
	client      *goredis.Client
	opTimeout   time.Duration
	positiveTTL time.Duration
	negativeTTL time.Duration
	metrics     *observability.Metrics
	logger      *slog.Logger
}

// New constructs a Redis look-aside cache adapter.
func New(
	client *goredis.Client,
	opTimeout, positiveTTL, negativeTTL time.Duration,
	metrics *observability.Metrics,
	logger *slog.Logger,
) *Cache {
	if opTimeout <= 0 {
		opTimeout = 50 * time.Millisecond
	}
	if positiveTTL <= 0 {
		positiveTTL = 24 * time.Hour
	}
	if negativeTTL <= 0 {
		negativeTTL = 60 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Cache{
		client:      client,
		opTimeout:   opTimeout,
		positiveTTL: positiveTTL,
		negativeTTL: negativeTTL,
		metrics:     metrics,
		logger:      logger,
	}
}

func (c *Cache) Get(ctx context.Context, shortCode string) (*cache.CachedLink, cache.LookupStatus) {
	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()

	// Pipeline positive and negative key lookups in a single network round trip.
	pipe := c.client.Pipeline()
	posCmd := pipe.Get(opCtx, positivePrefix+shortCode)
	negCmd := pipe.Exists(opCtx, negativePrefix+shortCode)
	_, err := pipe.Exec(opCtx)

	if err != nil && !errors.Is(err, goredis.Nil) {
		c.recordError("get", shortCode, err)
		return nil, cache.StatusMiss
	}

	raw, posErr := posCmd.Result()
	if posErr == nil && raw != "" {
		var entry cache.CachedLink
		unmarshalErr := json.Unmarshal([]byte(raw), &entry)
		if unmarshalErr == nil {
			if c.metrics != nil {
				c.metrics.IncCacheHit()
			}
			return &entry, cache.StatusHit
		}
		c.recordError("unmarshal", shortCode, unmarshalErr)
		return nil, cache.StatusMiss
	}

	if negVal, negErr := negCmd.Result(); negErr == nil && negVal > 0 {
		if c.metrics != nil {
			c.metrics.IncCacheHit()
		}
		return nil, cache.StatusNegHit
	}

	if c.metrics != nil {
		c.metrics.IncCacheMiss()
	}
	return nil, cache.StatusMiss
}

func (c *Cache) Set(ctx context.Context, shortCode string, entry *cache.CachedLink) {
	payload, err := json.Marshal(entry)
	if err != nil {
		c.recordError("marshal", shortCode, err)
		return
	}

	ttl := c.positiveTTL
	if entry.ExpiresAt != nil {
		remaining := time.Until(*entry.ExpiresAt)
		if remaining <= 0 {
			// Cache expired links briefly so repeated requests return 410 from Redis
			// without penetrating to PostgreSQL; mutations still evict immediately.
			ttl = c.negativeTTL
		} else if remaining < ttl {
			ttl = remaining
		}
	}

	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()

	pipe := c.client.Pipeline()
	pipe.Set(opCtx, positivePrefix+shortCode, payload, ttl)
	pipe.Del(opCtx, negativePrefix+shortCode)
	if _, err := pipe.Exec(opCtx); err != nil {
		c.recordError("set", shortCode, err)
	}
}

func (c *Cache) SetNotFound(ctx context.Context, shortCode string) {
	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()
	if err := c.client.Set(opCtx, negativePrefix+shortCode, "1", c.negativeTTL).Err(); err != nil {
		c.recordError("set_neg", shortCode, err)
	}
}

func (c *Cache) Invalidate(ctx context.Context, shortCode string) {
	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()
	if err := c.client.Del(opCtx, positivePrefix+shortCode, negativePrefix+shortCode).Err(); err != nil {
		c.recordError("invalidate", shortCode, err)
	}
}

func (c *Cache) Ping(ctx context.Context) error {
	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()
	return c.client.Ping(opCtx).Err()
}

func (c *Cache) recordError(op, shortCode string, err error) {
	if c.metrics != nil {
		c.metrics.IncCacheError()
	}
	c.logger.Warn("redis cache operation degraded to database fallback",
		"op", op,
		"short_code", shortCode,
		"error", err,
	)
}
