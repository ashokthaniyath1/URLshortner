package postgres

import (
	"testing"
	"time"
)

func TestBuildPoolConfigAppliesLimitsAndStatementTimeout(t *testing.T) {
	cfg, err := BuildPoolConfig("postgres://user:pass@localhost:5432/ltl?sslmode=disable", PoolOptions{
		MaxConns:          30,
		MinConns:          6,
		MaxConnLifetime:   20 * time.Minute,
		MaxConnIdleTime:   3 * time.Minute,
		HealthCheckPeriod: 15 * time.Second,
		StatementTimeout:  2500 * time.Millisecond,
		ConnectTimeout:    4 * time.Second,
	})
	if err != nil {
		t.Fatalf("BuildPoolConfig: %v", err)
	}
	if cfg.MaxConns != 30 || cfg.MinConns != 6 {
		t.Fatalf("unexpected pool bounds: max=%d min=%d", cfg.MaxConns, cfg.MinConns)
	}
	if cfg.MaxConnLifetime != 20*time.Minute || cfg.MaxConnIdleTime != 3*time.Minute {
		t.Fatalf("unexpected lifetimes: life=%v idle=%v", cfg.MaxConnLifetime, cfg.MaxConnIdleTime)
	}
	if cfg.ConnConfig.ConnectTimeout != 4*time.Second {
		t.Fatalf("unexpected connect timeout: %v", cfg.ConnConfig.ConnectTimeout)
	}
	if got := cfg.ConnConfig.RuntimeParams["statement_timeout"]; got != "2500" {
		t.Fatalf("expected statement_timeout=2500, got %q", got)
	}

	// Explicit statement_timeout in DSN takes precedence over default option.
	cfgOverride, err := BuildPoolConfig("postgres://user:pass@localhost:5432/ltl?sslmode=disable&statement_timeout=9000", PoolOptions{
		MaxConns:         10,
		MinConns:         20, // should clamp to MaxConns
		StatementTimeout: 2500 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("BuildPoolConfig override: %v", err)
	}
	if cfgOverride.MinConns != 10 {
		t.Fatalf("expected MinConns clamped to MaxConns=10, got %d", cfgOverride.MinConns)
	}
	if got := cfgOverride.ConnConfig.RuntimeParams["statement_timeout"]; got != "9000" {
		t.Fatalf("expected DSN statement_timeout=9000 preserved, got %q", got)
	}
}
