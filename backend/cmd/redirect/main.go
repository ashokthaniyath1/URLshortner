package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	rediscache "github.com/ashok/make-the-link-little/backend/internal/cache/redis"
	"github.com/ashok/make-the-link-little/backend/internal/config"
	"github.com/ashok/make-the-link-little/backend/internal/handler"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	pgrepo "github.com/ashok/make-the-link-little/backend/internal/repository/postgres"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

// cmd/redirect is the stateless, high-performance data-plane binary dedicated exclusively
// to resolving Host+slug short links (Redis look-aside -> PostgreSQL fallback) and
// enqueuing non-blocking click telemetry.
func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	metrics := observability.NewMetrics()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		linkRepo      repository.LinkRepository
		analyticsRepo repository.AnalyticsRepository
		tenancyRepo   repository.TenancyRepository
		pgPool        *pgxpool.Pool
	)

	if cfg.StorageDriver == "postgres" {
		redirectStmtTimeout := cfg.DBStatementTimeout
		if redirectStmtTimeout > 2*time.Second {
			redirectStmtTimeout = 2 * time.Second
		}
		pgPool, err = pgrepo.NewPool(ctx, cfg.DatabaseURL, pgrepo.PoolOptions{
			MaxConns:          cfg.DBMaxConns,
			MinConns:          cfg.DBMinConns,
			MaxConnLifetime:   cfg.DBMaxConnLifetime,
			MaxConnIdleTime:   cfg.DBMaxConnIdleTime,
			HealthCheckPeriod: cfg.DBHealthCheckPeriod,
			StatementTimeout:  redirectStmtTimeout,
			ConnectTimeout:    cfg.DBConnectTimeout,
		})
		if err != nil {
			logger.Error("failed to initialize postgres pool", "error", err)
			os.Exit(1)
		}
		defer pgPool.Close()

		pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
		if err := pgPool.Ping(pingCtx); err != nil {
			pingCancel()
			logger.Error("failed to connect to postgres", "error", err)
			os.Exit(1)
		}
		pingCancel()

		repo := pgrepo.New(pgPool, cfg.BaseShortURL)
		linkRepo = repo
		analyticsRepo = repo
		tenancyRepo = repo
		metrics.SetDBPoolStatsProvider(func() observability.DBPoolStats {
			st := pgPool.Stat()
			return observability.DBPoolStats{
				AcquiredConns:     st.AcquiredConns(),
				IdleConns:         st.IdleConns(),
				TotalConns:        st.TotalConns(),
				MaxConns:          st.MaxConns(),
				EmptyAcquireCount: st.EmptyAcquireCount(),
			}
		})
	} else {
		logger.Warn("redirect service running with in-memory storage driver (dev only)")
		repo := memory.New(cfg.BaseShortURL)
		linkRepo = repo
		analyticsRepo = repo
		tenancyRepo = repo
	}

	var (
		linkCache    cache.LinkCache = cache.NoopCache{}
		redisClient  *goredis.Client
		redisEnabled bool
	)
	if cfg.RedisAddr != "" {
		redisClient = goredis.NewClient(&goredis.Options{
			Addr:         cfg.RedisAddr,
			Password:     cfg.RedisPassword,
			DB:           cfg.RedisDB,
			DialTimeout:  2 * time.Second,
			ReadTimeout:  cfg.RedisOpTimeout,
			WriteTimeout: cfg.RedisOpTimeout,
		})
		defer func() { _ = redisClient.Close() }()
		linkCache = rediscache.New(redisClient, cfg.RedisOpTimeout, cfg.CachePositiveTTL, cfg.CacheNegativeTTL, metrics, logger)
		redisEnabled = true
	}

	tracker := analytics.NewTracker(
		analyticsRepo,
		cfg.IPHashSalt,
		cfg.AnalyticsBufferSize,
		cfg.AnalyticsBatchSize,
		cfg.AnalyticsFlushInterval,
		metrics,
		logger,
	)
	tracker.Start()

	val := validator.New(cfg.ShortDomains, cfg.AbuseBlockedHosts)
	svc := service.NewLinkService(linkRepo, analyticsRepo, linkCache, val, metrics).
		WithTenancy(tenancyRepo).
		WithDefaultHosts(cfg.DefaultRedirectHosts())
	h := handler.New(svc, tracker, linkRepo, linkCache, metrics, redisEnabled)

	engine, err := handler.NewRedirectRouter(h, handler.RedirectRouterConfig{
		TrustedProxies:    cfg.TrustedProxies,
		RateLimitReadRPM:  cfg.RateLimitReadRPM,
		RedisClient:       redisClient,
		RedisOpTimeout:    cfg.RedisOpTimeout,
		Logger:            logger,
		Metrics:           metrics,
		IPHashSalt:        cfg.IPHashSalt,
		MetricsToken:      cfg.MetricsToken,
		MetricsFailClosed: cfg.IsProdLike(),
		ReleaseMode:       cfg.IsProdLike(),
	})
	if err != nil {
		logger.Error("failed to initialize redirect router", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.HTTPPort,
		Handler:           engine,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting Make The Link Little Redirect Service",
			"env", cfg.AppEnv,
			"port", cfg.HTTPPort,
			"storage", cfg.StorageDriver,
			"redis_enabled", redisEnabled,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("redirect service shutdown signal received", "signal", sig.String())
	case srvErr := <-errCh:
		logger.Error("redirect service exited unexpectedly", "error", srvErr)
		os.Exit(1)
	}

	httpShutdownCtx, httpCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer httpCancel()
	if err := srv.Shutdown(httpShutdownCtx); err != nil {
		logger.Error("http shutdown error", "error", err)
	}

	analyticsShutdownCtx, analyticsCancel := context.WithTimeout(context.Background(), cfg.AnalyticsShutdownTimeout)
	defer analyticsCancel()
	if err := tracker.Shutdown(analyticsShutdownCtx); err != nil {
		logger.Error("analytics drain incomplete", "error", err)
	}
	logger.Info("redirect service shutdown complete")
}
