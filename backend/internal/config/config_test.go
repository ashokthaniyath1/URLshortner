package config

import (
	"strings"
	"testing"
	"time"
)

func validProdConfig() *Config {
	return &Config{
		AppEnv:                   "production",
		StorageDriver:            "postgres",
		DatabaseURL:              "postgres://u:p@db.internal:5432/ltl?sslmode=require",
		BaseShortURL:             "https://go.example.com",
		ShortDomains:             []string{"ltl.sh", "relay.link"},
		IPHashSalt:               strings.Repeat("s", 32),
		JWTSecret:                strings.Repeat("j", 32),
		MetricsToken:             strings.Repeat("m", 32),
		CORSAllowedOrigins:       []string{"https://app.example.com"},
		AnalyticsBufferSize:      4096,
		AnalyticsBatchSize:       100,
		AnalyticsFlushInterval:   time.Second,
		AnalyticsShutdownTimeout: 10 * time.Second,
		RateLimitWriteRPM:        60,
		RateLimitAnonWriteRPM:    10,
		RateLimitReadRPM:         600,
		DBMaxConns:               25,
		DBMinConns:               4,
		DBStatementTimeout:       5 * time.Second,
		DBConnectTimeout:         5 * time.Second,
	}
}

func TestConfigValidateStrictAppEnvAndProdGuards(t *testing.T) {
	if err := validProdConfig().Validate(); err != nil {
		t.Fatalf("expected valid prod config to pass, got %v", err)
	}

	// Typo APP_ENV=prod must fail instead of silently dropping into dev mode!
	c := validProdConfig()
	c.AppEnv = "prod"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid APP_ENV 'prod' to be rejected")
	}

	// Placeholder dev-only secret must fail in production even if >= 32 chars
	c = validProdConfig()
	c.JWTSecret = "dev-only-ephemeral-jwt-secret-change-in-production"
	if err := c.Validate(); err == nil {
		t.Fatal("expected dev-only JWT_SECRET placeholder to be rejected in production")
	}

	c = validProdConfig()
	c.IPHashSalt = "dev-only-ephemeral-salt-change-in-production"
	if err := c.Validate(); err == nil {
		t.Fatal("expected dev-only IP_HASH_SALT placeholder to be rejected in production")
	}

	// Wildcard CORS with credentials is forbidden in production
	c = validProdConfig()
	c.CORSAllowedOrigins = []string{"*"}
	if err := c.Validate(); err == nil {
		t.Fatal("expected wildcard CORS origin to be rejected in production")
	}

	// Short metrics token rejected in production
	c = validProdConfig()
	c.MetricsToken = "too-short"
	if err := c.Validate(); err == nil {
		t.Fatal("expected short METRICS_BEARER_TOKEN to be rejected in production")
	}

	// Invalid DB pool bounds rejected
	c = validProdConfig()
	c.DBMinConns = 30
	c.DBMaxConns = 25
	if err := c.Validate(); err == nil {
		t.Fatal("expected DBMinConns > DBMaxConns to be rejected")
	}
}

func TestConfigDefaultRedirectHosts(t *testing.T) {
	c := validProdConfig()
	hosts := c.DefaultRedirectHosts()
	hostSet := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		hostSet[h] = struct{}{}
	}
	for _, want := range []string{"ltl.sh", "relay.link", "go.example.com"} {
		if _, ok := hostSet[want]; !ok {
			t.Fatalf("expected %q in DefaultRedirectHosts, got %v", want, hosts)
		}
	}
	if _, hasLocal := hostSet["localhost"]; hasLocal {
		t.Fatalf("did not expect localhost auto-added in production, got %v", hosts)
	}
}

func TestConfigValidateInternalAuth(t *testing.T) {
	c := validProdConfig()
	c.InternalAuthEnabled = true
	c.InternalUserEmail = "not-an-email"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid INTERNAL_USER_EMAIL to be rejected when INTERNAL_AUTH_ENABLED=true")
	}

	c.InternalUserEmail = "team@company.internal"
	if err := c.Validate(); err != nil {
		t.Fatalf("expected valid INTERNAL_USER_EMAIL to pass, got %v", err)
	}
}
