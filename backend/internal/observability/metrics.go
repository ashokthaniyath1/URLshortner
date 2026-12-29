package observability

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// Redirect SLO buckets: 0.5ms to 1s (directly captures <5ms warm and <20ms cold SLOs).
	redirectLatencyBounds = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.02, 0.05, 0.1, 0.25, 0.5, 1.0}
	// General HTTP request latency buckets: 1ms to 5s.
	httpLatencyBounds = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0}
)

// DBPoolStats captures point-in-time PostgreSQL pool metrics exposed on /metrics.
type DBPoolStats struct {
	AcquiredConns     int32
	IdleConns         int32
	TotalConns        int32
	MaxConns          int32
	EmptyAcquireCount int64
}

type atomicHistogram struct {
	bounds   []float64
	buckets  []atomic.Int64 // len == len(bounds) + 1 (last is +Inf)
	count    atomic.Int64
	sumMicro atomic.Int64
}

func newAtomicHistogram(bounds []float64) *atomicHistogram {
	return &atomicHistogram{
		bounds:  bounds,
		buckets: make([]atomic.Int64, len(bounds)+1),
	}
}

func (h *atomicHistogram) Observe(d time.Duration) {
	if d < 0 {
		d = 0
	}
	sec := d.Seconds()
	h.count.Add(1)
	h.sumMicro.Add(d.Microseconds())
	for i, bound := range h.bounds {
		if sec <= bound {
			h.buckets[i].Add(1)
		}
	}
	h.buckets[len(h.bounds)].Add(1)
}

func (h *atomicHistogram) writePrometheus(b *strings.Builder, name, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s histogram\n", name, help, name)
	for i, bound := range h.bounds {
		fmt.Fprintf(b, "%s_bucket{le=\"%s\"} %d\n", name, strconv.FormatFloat(bound, 'f', -1, 64), h.buckets[i].Load())
	}
	fmt.Fprintf(b, "%s_bucket{le=\"+Inf\"} %d\n", name, h.buckets[len(h.bounds)].Load())
	fmt.Fprintf(b, "%s_sum %.6f\n", name, float64(h.sumMicro.Load())/1e6)
	fmt.Fprintf(b, "%s_count %d\n", name, h.count.Load())
}

// Metrics stores lock-free operational counters, latency histograms, and optional DB pool stats
// rendered in Prometheus text exposition format.
type Metrics struct {
	RedirectsTotal            atomic.Int64
	CacheHitsTotal            atomic.Int64
	CacheMissesTotal          atomic.Int64
	CacheErrorsTotal          atomic.Int64
	AnalyticsEnqueuedTotal    atomic.Int64
	AnalyticsFlushedTotal     atomic.Int64
	AnalyticsDroppedTotal     atomic.Int64
	AnalyticsRetriesTotal     atomic.Int64
	AnalyticsFlushErrorsTotal atomic.Int64
	AnalyticsFailedEvents     atomic.Int64
	AnalyticsQueueDepth       atomic.Int64
	HTTPRequestsTotal         atomic.Int64
	HTTPStatus2xxTotal        atomic.Int64
	HTTPStatus3xxTotal        atomic.Int64
	HTTPStatus4xxTotal        atomic.Int64
	HTTPStatus5xxTotal        atomic.Int64

	redirectLatency *atomicHistogram
	httpLatency     *atomicHistogram

	poolMu       sync.RWMutex
	poolProvider func() DBPoolStats
}

// NewMetrics returns a fresh zeroed Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{
		redirectLatency: newAtomicHistogram(redirectLatencyBounds),
		httpLatency:     newAtomicHistogram(httpLatencyBounds),
	}
}

// SetDBPoolStatsProvider attaches a lazy callback polled on /metrics scrapes for pgxpool stats.
func (m *Metrics) SetDBPoolStatsProvider(fn func() DBPoolStats) {
	m.poolMu.Lock()
	m.poolProvider = fn
	m.poolMu.Unlock()
}

// IncRedirect increments redirect counter.
func (m *Metrics) IncRedirect() { m.RedirectsTotal.Add(1) }

// ObserveRedirectDuration records hot-path redirect latency.
func (m *Metrics) ObserveRedirectDuration(d time.Duration) {
	if m.redirectLatency != nil {
		m.redirectLatency.Observe(d)
	}
}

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

// IncAnalyticsDropped increments dropped analytics event counter (when buffer is saturated).
func (m *Metrics) IncAnalyticsDropped() { m.AnalyticsDroppedTotal.Add(1) }

// AddAnalyticsDropped adds n dropped analytics events (e.g. bounded-memory overflow eviction).
func (m *Metrics) AddAnalyticsDropped(n int64) { m.AnalyticsDroppedTotal.Add(n) }

// IncAnalyticsRetry increments analytics batch retry attempt counter.
func (m *Metrics) IncAnalyticsRetry() { m.AnalyticsRetriesTotal.Add(1) }

// IncAnalyticsFlushError increments failed analytics batch flush counter after retries are exhausted.
func (m *Metrics) IncAnalyticsFlushError() { m.AnalyticsFlushErrorsTotal.Add(1) }

// AddAnalyticsFailedEvents adds n events that failed persistence permanently (dead-lettered or shutdown timeout).
func (m *Metrics) AddAnalyticsFailedEvents(n int64) { m.AnalyticsFailedEvents.Add(n) }

// SetAnalyticsQueueDepth updates the current buffered analytics queue depth gauge.
func (m *Metrics) SetAnalyticsQueueDepth(depth int64) { m.AnalyticsQueueDepth.Store(depth) }

// IncHTTPRequest increments total HTTP request counter.
func (m *Metrics) IncHTTPRequest() { m.HTTPRequestsTotal.Add(1) }

// ObserveHTTPRequest records total request count, status class counter, and request latency histogram.
func (m *Metrics) ObserveHTTPRequest(status int, d time.Duration) {
	m.HTTPRequestsTotal.Add(1)
	switch {
	case status >= 200 && status < 300:
		m.HTTPStatus2xxTotal.Add(1)
	case status >= 300 && status < 400:
		m.HTTPStatus3xxTotal.Add(1)
	case status >= 400 && status < 500:
		m.HTTPStatus4xxTotal.Add(1)
	case status >= 500:
		m.HTTPStatus5xxTotal.Add(1)
	}
	if m.httpLatency != nil {
		m.httpLatency.Observe(d)
	}
}

// PrometheusText serializes all counters, gauges, and histograms using standard Prometheus text format.
func (m *Metrics) PrometheusText() string {
	var b strings.Builder
	writeCounter(&b, "ltl_redirects_total", "Total short-link redirect resolutions.", m.RedirectsTotal.Load())
	writeCounter(&b, "ltl_cache_hits_total", "Total Redis cache hits (including negative hits).", m.CacheHitsTotal.Load())
	writeCounter(&b, "ltl_cache_misses_total", "Total Redis cache misses falling back to database.", m.CacheMissesTotal.Load())
	writeCounter(&b, "ltl_cache_errors_total", "Total Redis cache errors degraded gracefully to database.", m.CacheErrorsTotal.Load())
	writeCounter(&b, "ltl_analytics_enqueued_total", "Total click analytics events enqueued asynchronously.", m.AnalyticsEnqueuedTotal.Load())
	writeCounter(&b, "ltl_analytics_flushed_total", "Total click analytics events persisted in batch.", m.AnalyticsFlushedTotal.Load())
	writeCounter(&b, "ltl_analytics_dropped_total", "Total click analytics events dropped due to full buffer or memory cap.", m.AnalyticsDroppedTotal.Load())
	writeCounter(&b, "ltl_analytics_retries_total", "Total click analytics batch persistence retry attempts.", m.AnalyticsRetriesTotal.Load())
	writeCounter(&b, "ltl_analytics_flush_errors_total", "Total click analytics batch flushes that failed permanently after retries.", m.AnalyticsFlushErrorsTotal.Load())
	writeCounter(&b, "ltl_analytics_failed_events_total", "Total click analytics events that could not be persisted after retries or shutdown.", m.AnalyticsFailedEvents.Load())
	writeGauge(&b, "ltl_analytics_queue_depth", "Current number of buffered and pending click analytics events awaiting persistence.", m.AnalyticsQueueDepth.Load())
	writeCounter(&b, "ltl_http_requests_total", "Total HTTP requests processed.", m.HTTPRequestsTotal.Load())

	b.WriteString("# HELP ltl_http_requests_by_status_total Total HTTP requests grouped by status class.\n")
	b.WriteString("# TYPE ltl_http_requests_by_status_total counter\n")
	fmt.Fprintf(&b, "ltl_http_requests_by_status_total{status_class=\"2xx\"} %d\n", m.HTTPStatus2xxTotal.Load())
	fmt.Fprintf(&b, "ltl_http_requests_by_status_total{status_class=\"3xx\"} %d\n", m.HTTPStatus3xxTotal.Load())
	fmt.Fprintf(&b, "ltl_http_requests_by_status_total{status_class=\"4xx\"} %d\n", m.HTTPStatus4xxTotal.Load())
	fmt.Fprintf(&b, "ltl_http_requests_by_status_total{status_class=\"5xx\"} %d\n", m.HTTPStatus5xxTotal.Load())

	if m.redirectLatency != nil {
		m.redirectLatency.writePrometheus(&b, "ltl_redirect_duration_seconds", "Redirect hot-path resolution latency in seconds.")
	}
	if m.httpLatency != nil {
		m.httpLatency.writePrometheus(&b, "ltl_http_request_duration_seconds", "HTTP request latency in seconds.")
	}

	m.poolMu.RLock()
	provider := m.poolProvider
	m.poolMu.RUnlock()
	if provider != nil {
		st := provider()
		writeGauge(&b, "ltl_db_pool_acquired_conns", "Currently acquired PostgreSQL pool connections.", int64(st.AcquiredConns))
		writeGauge(&b, "ltl_db_pool_idle_conns", "Currently idle PostgreSQL pool connections.", int64(st.IdleConns))
		writeGauge(&b, "ltl_db_pool_total_conns", "Total open PostgreSQL pool connections.", int64(st.TotalConns))
		writeGauge(&b, "ltl_db_pool_max_conns", "Configured maximum PostgreSQL pool connections.", int64(st.MaxConns))
		writeCounter(&b, "ltl_db_pool_empty_acquire_total", "Total pool acquires that waited for a connection.", st.EmptyAcquireCount)
	}

	return b.String()
}

func writeCounter(b *strings.Builder, name, help string, value int64) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", name, help, name, name, value)
}

func writeGauge(b *strings.Builder, name, help string, value int64) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n%s %d\n", name, help, name, name, value)
}
