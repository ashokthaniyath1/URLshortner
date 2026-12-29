package cache

import (
	"context"
	"net"
	"strings"
	"time"
)

// NormalizeHost strips any port suffix, IPv6 brackets, trailing dot, and lowercases an HTTP Host header.
func NormalizeHost(raw string) string {
	h := strings.TrimSpace(strings.ToLower(raw))
	if h == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.TrimSuffix(h, ".")
}

// HostSlugKey builds a domain-scoped cache key when domainHost is non-empty,
// preserving plain shortCode keys for default-domain lookups.
func HostSlugKey(domainHost, shortCode string) string {
	h := NormalizeHost(domainHost)
	if h == "" {
		return shortCode
	}
	return h + ":" + shortCode
}

// LookupStatus distinguishes cache hit, negative 404 hit, miss, and degraded error.
type LookupStatus string

const (
	StatusHit    LookupStatus = "HIT"
	StatusNegHit LookupStatus = "NEG_HIT"
	StatusMiss   LookupStatus = "MISS"
	StatusBypass LookupStatus = "BYPASS"
)

// CachedLink stores the minimal fields required on the GET /:code hot path.
type CachedLink struct {
	ID             string     `json:"id"`
	DestinationURL string     `json:"destination_url"`
	IsActive       bool       `json:"is_active"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
}

// LinkCache abstracts the look-aside cache (Redis in staging/production).
type LinkCache interface {
	Get(ctx context.Context, shortCode string) (*CachedLink, LookupStatus)
	Set(ctx context.Context, shortCode string, entry *CachedLink)
	SetNotFound(ctx context.Context, shortCode string)
	Invalidate(ctx context.Context, shortCode string)
	Ping(ctx context.Context) error
}

// NoopCache disables caching cleanly when REDIS_ADDR is unset.
type NoopCache struct{}

func (NoopCache) Get(_ context.Context, _ string) (*CachedLink, LookupStatus) {
	return nil, StatusBypass
}
func (NoopCache) Set(_ context.Context, _ string, _ *CachedLink) {}
func (NoopCache) SetNotFound(_ context.Context, _ string)        {}
func (NoopCache) Invalidate(_ context.Context, _ string)         {}
func (NoopCache) Ping(_ context.Context) error                   { return nil }
