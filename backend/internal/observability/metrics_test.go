package observability

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMetricsHistogramsStatusClassesAndDBPoolStats(t *testing.T) {
	m := NewMetrics()
	m.SetDBPoolStatsProvider(func() DBPoolStats {
		return DBPoolStats{
			AcquiredConns:     7,
			IdleConns:         18,
			TotalConns:        25,
			MaxConns:          25,
			EmptyAcquireCount: 3,
		}
	})

	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); m.ObserveHTTPRequest(200, 3*time.Millisecond) }()
	go func() { defer wg.Done(); m.ObserveHTTPRequest(302, 1*time.Millisecond) }()
	go func() { defer wg.Done(); m.ObserveHTTPRequest(404, 2*time.Millisecond) }()
	go func() { defer wg.Done(); m.ObserveHTTPRequest(500, 120*time.Millisecond) }()
	wg.Wait()

	m.ObserveRedirectDuration(2 * time.Millisecond)
	m.ObserveRedirectDuration(15 * time.Millisecond)

	text := m.PrometheusText()
	for _, want := range []string{
		`ltl_http_requests_total 4`,
		`ltl_http_requests_by_status_total{status_class="2xx"} 1`,
		`ltl_http_requests_by_status_total{status_class="3xx"} 1`,
		`ltl_http_requests_by_status_total{status_class="4xx"} 1`,
		`ltl_http_requests_by_status_total{status_class="5xx"} 1`,
		`ltl_redirect_duration_seconds_bucket{le="0.005"} 1`,
		`ltl_redirect_duration_seconds_bucket{le="0.02"} 2`,
		`ltl_redirect_duration_seconds_count 2`,
		`ltl_http_request_duration_seconds_count 4`,
		`ltl_db_pool_acquired_conns 7`,
		`ltl_db_pool_idle_conns 18`,
		`ltl_db_pool_total_conns 25`,
		`ltl_db_pool_max_conns 25`,
		`ltl_db_pool_empty_acquire_total 3`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected Prometheus text to contain %q, got:\n%s", want, text)
		}
	}
}
