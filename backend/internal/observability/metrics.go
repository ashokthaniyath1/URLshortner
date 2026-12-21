package observability

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// Metrics stores lock-free operational counters rendered in Prometheus text format.
type Metrics struct {
	RedirectsTotal         atomic.Int64
	CacheHitsTotal         atomic.Int64
	CacheMissesTotal       atomic.Int64
	CacheErrorsTotal       atomic.Int64
	AnalyticsEnqueuedTotal atomic.Int64
	AnalyticsFlushedTotal  atomic.Int64
	AnalyticsDroppedTotal  atomic.Int64
	HTTPRequestsTotal      atomic.Int64
}

// NewMetrics returns a fresh zeroed Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{}
}

// IncRedirect increments redirect counter.
func (m *Metrics) IncRedirect() { m.RedirectsTotal.Add(1) }

// IncCacheHit increments Redis cache hit counter.
func (m *Metrics) IncCacheHit() { m.CacheHitsTotal.Add(1) }

// IncCacheMiss increments Redis cache miss counter.
func (m *Metrics) IncCacheMiss() { m.CacheMissesTotal.Add(1) }

// IncCacheError increments Redis cache error / graceful fallback counter.
func (m *Metrics) IncCacheError() { m.CacheErrorsTotal.Add(1) }

// IncAnalyticsEnqueued increments queued analytics event counter.
func (m *Metrics) IncAnalyticsEnqueued() { m.AnalyticsEnqueuedTotal.Add(1) }

// AddAnalyticsFlushed adds flushed batch event count.
func (m *Metrics) AddAnalyticsFlushed(n int64) { m.AnalyticsFlushedTotal.Add(n) }

// IncAnalyticsDropped increments dropped analytics event counter (when channel is saturated).
func (m *Metrics) IncAnalyticsDropped() { m.AnalyticsDroppedTotal.Add(1) }

// IncHTTPRequest increments total HTTP request counter.
func (m *Metrics) IncHTTPRequest() { m.HTTPRequestsTotal.Add(1) }

// PrometheusText serializes all counters using the standard Prometheus text exposition format.
func (m *Metrics) PrometheusText() string {
	var b strings.Builder
	writeCounter(&b, "ltl_redirects_total", "Total short-link redirect resolutions.", m.RedirectsTotal.Load())
	writeCounter(&b, "ltl_cache_hits_total", "Total Redis cache hits (including negative hits).", m.CacheHitsTotal.Load())
	writeCounter(&b, "ltl_cache_misses_total", "Total Redis cache misses falling back to database.", m.CacheMissesTotal.Load())
	writeCounter(&b, "ltl_cache_errors_total", "Total Redis cache errors degraded gracefully to database.", m.CacheErrorsTotal.Load())
	writeCounter(&b, "ltl_analytics_enqueued_total", "Total click analytics events enqueued asynchronously.", m.AnalyticsEnqueuedTotal.Load())
	writeCounter(&b, "ltl_analytics_flushed_total", "Total click analytics events persisted in batch.", m.AnalyticsFlushedTotal.Load())
	writeCounter(&b, "ltl_analytics_dropped_total", "Total click analytics events dropped due to full buffer.", m.AnalyticsDroppedTotal.Load())
	writeCounter(&b, "ltl_http_requests_total", "Total HTTP requests processed.", m.HTTPRequestsTotal.Load())
	return b.String()
}

func writeCounter(b *strings.Builder, name, help string, value int64) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", name, help, name, name, value)
}
