package config

import (
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all environment-driven runtime settings. Zero credentials are hardcoded.
type Config struct {
	AppEnv                 string
	HTTPPort               string
	BaseShortURL           string
	ShortDomains           []string
	CustomDomainEdgeTarget string

	StorageDriver       string // "postgres" | "memory"
	AutoMigrate         bool
	DatabaseURL         string
	DBMaxConns          int32
	DBMinConns          int32
	DBMaxConnLifetime   time.Duration
	DBMaxConnIdleTime   time.Duration
	DBHealthCheckPeriod time.Duration
	DBStatementTimeout  time.Duration
	DBConnectTimeout    time.Duration

	RedisAddr        string
	RedisPassword    string
	RedisDB          int
	RedisOpTimeout   time.Duration
	CachePositiveTTL time.Duration
	CacheNegativeTTL time.Duration

	IPHashSalt          string
	JWTSecret           string
	MetricsToken        string
	InternalAuthEnabled bool
	InternalUserEmail   string
	JWTAccessTTL        time.Duration
	RefreshTokenTTL     time.Duration
	CookieSecure        bool
	AnonLinkMaxTTL      time.Duration
	TurnstileSecretKey  string
	CORSAllowedOrigins  []string
	TrustedProxies      []string
	AbuseBlockedHosts   []string

	AnalyticsBufferSize      int
	AnalyticsBatchSize       int
	AnalyticsFlushInterval   time.Duration
	AnalyticsShutdownTimeout time.Duration

	RateLimitWriteRPM     int
	RateLimitAnonWriteRPM int
	RateLimitReadRPM      int
}

// Load reads configuration from environment variables with safe development defaults.
func Load() (*Config, error) {
	appEnv := strings.ToLower(getEnv("APP_ENV", "development"))

	// Vercel Services injects PORT; fall back to HTTP_PORT, then 8080.
	httpPort := strings.TrimSpace(os.Getenv("PORT"))
	if httpPort == "" {
		httpPort = getEnv("HTTP_PORT", "8080")
	}

	// Derive default BASE_SHORT_URL from Vercel's runtime host when deployed on Vercel.
	defaultBaseShortURL := "http://localhost:" + httpPort
	vercelHost := strings.TrimSpace(os.Getenv("VERCEL_PROJECT_PRODUCTION_URL"))
	if vercelHost == "" {
		vercelHost = strings.TrimSpace(os.Getenv("VERCEL_URL"))
	}
	if vercelHost != "" {
		defaultBaseShortURL = "https://" + strings.TrimPrefix(strings.TrimPrefix(vercelHost, "https://"), "http://") + "/r"
	}

	shortDomains := splitCSV(getEnv("SHORT_DOMAINS", "localhost,relay.link,ltl.sh"))
	if vercelHost != "" {
		cleanHost := strings.TrimPrefix(strings.TrimPrefix(vercelHost, "https://"), "http://")
		shortDomains = append(shortDomains, cleanHost)
	}

	corsOrigins := splitCSV(getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:5173"))
	if vercelHost != "" {
		cleanHost := strings.TrimPrefix(strings.TrimPrefix(vercelHost, "https://"), "http://")
		corsOrigins = append(corsOrigins, "https://"+cleanHost)
	}

	databaseURL := strings.TrimSpace(getEnv("DATABASE_URL", ""))
	if databaseURL == "" {
		// Also support standard Vercel Postgres / Neon env var name.
		databaseURL = strings.TrimSpace(getEnv("POSTGRES_URL", ""))
	}

	// Default to postgres when a database URL is configured; gracefully fall back to
	// in-memory storage on zero-config previews when no database is attached yet.
	defaultDriver := "postgres"
	if databaseURL == "" {
		defaultDriver = "memory"
	}
	storageDriver := strings.ToLower(getEnv("STORAGE_DRIVER", defaultDriver))

	cfg := &Config{
		AppEnv:                   appEnv,
		HTTPPort:                 httpPort,
		BaseShortURL:             strings.TrimRight(getEnv("BASE_SHORT_URL", defaultBaseShortURL), "/"),
		ShortDomains:             shortDomains,
		CustomDomainEdgeTarget:   strings.ToLower(strings.TrimSpace(getEnv("CUSTOM_DOMAIN_EDGE_TARGET", "edge.relay.link"))),
		StorageDriver:            storageDriver,
		AutoMigrate:              getEnvBool("AUTO_MIGRATE", appEnv == "development" || vercelHost != ""),
		DatabaseURL:              databaseURL,
		DBMaxConns:               int32(getEnvInt("DB_MAX_CONNS", 25)),
		DBMinConns:               int32(getEnvInt("DB_MIN_CONNS", 4)),
		DBMaxConnLifetime:        time.Duration(getEnvInt("DB_MAX_CONN_LIFETIME_SECONDS", 1800)) * time.Second,
		DBMaxConnIdleTime:        time.Duration(getEnvInt("DB_MAX_CONN_IDLE_TIME_SECONDS", 300)) * time.Second,
		DBHealthCheckPeriod:      time.Duration(getEnvInt("DB_HEALTH_CHECK_PERIOD_SECONDS", 30)) * time.Second,
		DBStatementTimeout:       time.Duration(getEnvInt("DB_STATEMENT_TIMEOUT_MS", 5000)) * time.Millisecond,
		DBConnectTimeout:         time.Duration(getEnvInt("DB_CONNECT_TIMEOUT_SECONDS", 5)) * time.Second,
		RedisAddr:                strings.TrimSpace(getEnv("REDIS_ADDR", "")),
		RedisPassword:            getEnv("REDIS_PASSWORD", ""),
		RedisDB:                  getEnvInt("REDIS_DB", 0),
		RedisOpTimeout:           time.Duration(getEnvInt("REDIS_OP_TIMEOUT_MS", 50)) * time.Millisecond,
		CachePositiveTTL:         time.Duration(getEnvInt("CACHE_POSITIVE_TTL_SECONDS", 86400)) * time.Second,
		CacheNegativeTTL:         time.Duration(getEnvInt("CACHE_NEGATIVE_TTL_SECONDS", 60)) * time.Second,
		IPHashSalt:               getEnv("IP_HASH_SALT", ""),
		JWTSecret:                getEnv("JWT_SECRET", ""),
		MetricsToken:             strings.TrimSpace(getEnv("METRICS_BEARER_TOKEN", "")),
		InternalAuthEnabled:      getEnvBool("INTERNAL_AUTH_ENABLED", false),
		InternalUserEmail:        strings.ToLower(strings.TrimSpace(getEnv("INTERNAL_USER_EMAIL", "internal@relay.local"))),
		JWTAccessTTL:             time.Duration(getEnvInt("JWT_ACCESS_TTL_MINUTES", 15)) * time.Minute,
		RefreshTokenTTL:          time.Duration(getEnvInt("REFRESH_TOKEN_TTL_DAYS", 30)) * 24 * time.Hour,
		CookieSecure:             getEnvBool("COOKIE_SECURE", appEnv == "staging" || appEnv == "production" || vercelHost != ""),
		AnonLinkMaxTTL:           time.Duration(getEnvInt("ANON_LINK_MAX_TTL_DAYS", 90)) * 24 * time.Hour,
		TurnstileSecretKey:       strings.TrimSpace(getEnv("TURNSTILE_SECRET_KEY", "")),
		CORSAllowedOrigins:       corsOrigins,
		TrustedProxies:           splitCSV(getEnv("TRUSTED_PROXIES", "127.0.0.1,::1")),
		AbuseBlockedHosts:        splitCSV(getEnv("ABUSE_BLOCKED_HOSTS", "phishing.test,malware.test,scam.example")),
		AnalyticsBufferSize:      getEnvInt("ANALYTICS_BUFFER_SIZE", 4096),
		AnalyticsBatchSize:       getEnvInt("ANALYTICS_BATCH_SIZE", 100),
		AnalyticsFlushInterval:   time.Duration(getEnvInt("ANALYTICS_FLUSH_INTERVAL_MS", 1000)) * time.Millisecond,
		AnalyticsShutdownTimeout: time.Duration(getEnvInt("ANALYTICS_SHUTDOWN_TIMEOUT_MS", 10000)) * time.Millisecond,
		RateLimitWriteRPM:        getEnvInt("RATE_LIMIT_WRITE_RPM", 60),
		RateLimitAnonWriteRPM:    getEnvInt("RATE_LIMIT_ANON_WRITE_RPM", 10),
		RateLimitReadRPM:         getEnvInt("RATE_LIMIT_READ_RPM", 600),
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// IsProdLike reports whether the process is running in staging or production.
func (c *Config) IsProdLike() bool {
	return c.AppEnv == "staging" || c.AppEnv == "production"
}

// Validate enforces production safety invariants.
func (c *Config) Validate() error {
	switch c.AppEnv {
	case "development", "test", "staging", "production":
	default:
		return fmt.Errorf("invalid APP_ENV %q: must be one of development, test, staging, production", c.AppEnv)
	}
	if c.StorageDriver != "postgres" && c.StorageDriver != "memory" {
		return fmt.Errorf("invalid STORAGE_DRIVER %q: must be postgres or memory", c.StorageDriver)
	}
	isProdLike := c.IsProdLike()
	if isProdLike && c.StorageDriver != "postgres" {
		return fmt.Errorf("STORAGE_DRIVER must be postgres in %s", c.AppEnv)
	}
	if c.StorageDriver == "postgres" && c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required when STORAGE_DRIVER=postgres")
	}
	if isProdLike {
		if len(c.IPHashSalt) < 32 || strings.HasPrefix(strings.ToLower(c.IPHashSalt), "dev-only") {
			return fmt.Errorf("IP_HASH_SALT must be a non-placeholder secret of at least 32 characters in %s", c.AppEnv)
		}
		if len(c.JWTSecret) < 32 || strings.HasPrefix(strings.ToLower(c.JWTSecret), "dev-only") {
			return fmt.Errorf("JWT_SECRET must be a non-placeholder secret of at least 32 characters in %s", c.AppEnv)
		}
		if c.MetricsToken != "" && len(c.MetricsToken) < 32 {
			return fmt.Errorf("METRICS_BEARER_TOKEN must be at least 32 characters when set in %s", c.AppEnv)
		}
		for _, origin := range c.CORSAllowedOrigins {
			if strings.TrimSpace(origin) == "*" {
				return fmt.Errorf("CORS_ALLOWED_ORIGINS must not contain wildcard '*' in %s", c.AppEnv)
			}
		}
	} else {
		if c.IPHashSalt == "" {
			c.IPHashSalt = "dev-only-ephemeral-salt-change-in-production"
		}
		if c.JWTSecret == "" {
			c.JWTSecret = "dev-only-ephemeral-jwt-secret-change-in-production"
		}
	}
	if c.AnalyticsBufferSize <= 0 || c.AnalyticsBatchSize <= 0 || c.AnalyticsFlushInterval <= 0 || c.AnalyticsShutdownTimeout <= 0 {
		return fmt.Errorf("analytics buffer, batch size, flush interval, and shutdown timeout must be positive")
	}
	if c.RateLimitWriteRPM <= 0 || c.RateLimitAnonWriteRPM <= 0 || c.RateLimitReadRPM <= 0 {
		return fmt.Errorf("rate limits must be positive")
	}
	if c.DBMaxConns <= 0 || c.DBMinConns < 0 || c.DBMinConns > c.DBMaxConns {
		return fmt.Errorf("invalid DB pool bounds: DB_MIN_CONNS (%d) must be in [0, DB_MAX_CONNS (%d)]", c.DBMinConns, c.DBMaxConns)
	}
	if c.DBStatementTimeout <= 0 || c.DBConnectTimeout <= 0 {
		return fmt.Errorf("DB_STATEMENT_TIMEOUT_MS and DB_CONNECT_TIMEOUT_SECONDS must be positive")
	}
	if c.InternalAuthEnabled {
		addr, err := mail.ParseAddress(c.InternalUserEmail)
		if err != nil || !strings.EqualFold(addr.Address, c.InternalUserEmail) || !strings.Contains(c.InternalUserEmail, "@") {
			return fmt.Errorf("invalid INTERNAL_USER_EMAIL %q: must be a valid email address when INTERNAL_AUTH_ENABLED=true", c.InternalUserEmail)
		}
	}
	return nil
}

// DefaultRedirectHosts returns the normalized hostnames that serve default-domain links.
func (c *Config) DefaultRedirectHosts() []string {
	seen := make(map[string]struct{})
	var hosts []string
	add := func(raw string) {
		h := normalizeRedirectHost(raw)
		if h == "" {
			return
		}
		if _, ok := seen[h]; !ok {
			seen[h] = struct{}{}
			hosts = append(hosts, h)
		}
	}

	for _, d := range c.ShortDomains {
		add(d)
	}
	add(c.BaseShortURL)
	add(os.Getenv("VERCEL_PROJECT_PRODUCTION_URL"))
	add(os.Getenv("VERCEL_URL"))
	if c.AppEnv != "staging" && c.AppEnv != "production" {
		add("localhost")
		add("127.0.0.1")
		add("::1")
	}
	return hosts
}

func normalizeRedirectHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil {
			h = u.Hostname()
		}
	} else if idx := strings.IndexByte(h, '/'); idx >= 0 {
		h = h[:idx]
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.TrimSuffix(h, ".")
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
