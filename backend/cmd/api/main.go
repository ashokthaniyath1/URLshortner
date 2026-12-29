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
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	rediscache "github.com/ashok/make-the-link-little/backend/internal/cache/redis"
	"github.com/ashok/make-the-link-little/backend/internal/config"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/handler"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	pgrepo "github.com/ashok/make-the-link-little/backend/internal/repository/postgres"
	"github.com/ashok/make-the-link-little/backend/internal/service"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
	"github.com/ashok/make-the-link-little/backend/migrations"
)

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
		authRepo      repository.AuthRepository
		tenancyRepo   repository.TenancyRepository
		qrRepo        repository.QRRepository
		pcRepo        repository.PagesCampaignsRepository
		pgPool        *pgxpool.Pool
	)

	if cfg.StorageDriver == "postgres" {
		pgPool, err = pgrepo.NewPool(ctx, cfg.DatabaseURL, pgrepo.PoolOptions{
			MaxConns:          cfg.DBMaxConns,
			MinConns:          cfg.DBMinConns,
			MaxConnLifetime:   cfg.DBMaxConnLifetime,
			MaxConnIdleTime:   cfg.DBMaxConnIdleTime,
			HealthCheckPeriod: cfg.DBHealthCheckPeriod,
			StatementTimeout:  cfg.DBStatementTimeout,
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

		if cfg.AutoMigrate {
			migCtx, migCancel := context.WithTimeout(ctx, 30*time.Second)
			if err := migrations.ApplyUp(migCtx, pgPool); err != nil {
				migCancel()
				logger.Error("failed to apply database migrations", "error", err)
				os.Exit(1)
			}
			migCancel()
			logger.Info("database migrations applied")
		}

		repo := pgrepo.New(pgPool, cfg.BaseShortURL)
		linkRepo = repo
		analyticsRepo = repo
		authRepo = repo
		tenancyRepo = repo
		qrRepo = repo
		pcRepo = repo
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
		logger.Warn("running with in-memory storage driver (development preview only)")
		repo := memory.New(cfg.BaseShortURL)
		linkRepo = repo
		analyticsRepo = repo
		authRepo = repo
		tenancyRepo = repo
		qrRepo = repo
		pcRepo = repo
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

		rCtx, rCancel := context.WithTimeout(ctx, 2*time.Second)
		if err := linkCache.Ping(rCtx); err != nil {
			logger.Warn("redis unreachable at startup; continuing with postgres fallback", "addr", cfg.RedisAddr, "error", err)
		} else {
			logger.Info("redis cache connected", "addr", cfg.RedisAddr)
		}
		rCancel()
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
	var botVerifier auth.BotVerifier = auth.NoopBotVerifier{}
	if cfg.TurnstileSecretKey != "" {
		botVerifier = auth.NewTurnstileVerifier(cfg.TurnstileSecretKey)
		logger.Info("cloudflare turnstile bot verifier enabled for anonymous link creation")
	}
	svc := service.NewLinkService(linkRepo, analyticsRepo, linkCache, val, metrics).
		WithAnonymousPolicy(botVerifier, cfg.AnonLinkMaxTTL).
		WithTenancy(tenancyRepo).
		WithDefaultHosts(cfg.DefaultRedirectHosts())

	tenancySvc := service.NewTenancyService(tenancyRepo, cfg.CustomDomainEdgeTarget).
		WithValidator(val).
		WithDomainInvalidator(svc.InvalidateCustomDomain)
	tenancyHandler := handler.NewTenancyHandler(tenancySvc)

	qrSvc := service.NewQRService(qrRepo, tenancyRepo, svc)
	qrHandler := handler.NewQRHandler(qrSvc)

	pcSvc := service.NewPagesCampaignsService(pcRepo, tenancyRepo, svc)
	pcSvc.StartViewFlusher(time.Second)
	pcHandler := handler.NewPagesCampaignsHandler(pcSvc)

	jwtMgr := auth.NewJWTManager(cfg.JWTSecret, cfg.JWTAccessTTL)
	authSvc := service.NewAuthService(authRepo, jwtMgr, cfg.RefreshTokenTTL)
	authHandler := handler.NewAuthHandler(authSvc, cfg.CookieSecure)

	var internalPrincipal *domain.AuthPrincipal
	if cfg.InternalAuthEnabled {
		initCtx, initCancel := context.WithTimeout(ctx, 10*time.Second)
		internalUser, err := authSvc.EnsureInternalUser(initCtx, cfg.InternalUserEmail)
		if err != nil {
			initCancel()
			logger.Error("failed to provision internal auth user", "email", cfg.InternalUserEmail, "error", err)
			os.Exit(1)
		}
		internalWS, err := tenancySvc.EnsureInternalWorkspace(initCtx, internalUser.ID)
		initCancel()
		if err != nil {
			logger.Error("failed to provision internal workspace", "user_id", internalUser.ID, "error", err)
			os.Exit(1)
		}
		internalPrincipal = &domain.AuthPrincipal{
			UserID: internalUser.ID,
			Email:  internalUser.Email,
			Role:   internalUser.Role,
			Method: "jwt",
		}
		logger.Warn("internal workspace auth mode enabled: unauthenticated API requests use the default internal workspace",
			"email", internalUser.Email,
			"user_id", internalUser.ID,
			"workspace_id", internalWS.Workspace.ID,
		)
	}

	h := handler.New(svc, tracker, linkRepo, linkCache, metrics, redisEnabled)

	engine, err := handler.NewRouter(h, handler.RouterConfig{
		CORSAllowedOrigins:    cfg.CORSAllowedOrigins,
		TrustedProxies:        cfg.TrustedProxies,
		RateLimitWriteRPM:     cfg.RateLimitWriteRPM,
		RateLimitAnonWriteRPM: cfg.RateLimitAnonWriteRPM,
		RateLimitReadRPM:      cfg.RateLimitReadRPM,
		RedisClient:           redisClient,
		RedisOpTimeout:        cfg.RedisOpTimeout,
		Authenticator:         authSvc,
		InternalPrincipal:     internalPrincipal,
		AuthHandler:           authHandler,
		TenancyHandler:        tenancyHandler,
		QRHandler:             qrHandler,
		PagesCampaignsHandler: pcHandler,
		Logger:                logger,
		Metrics:               metrics,
		IPHashSalt:            cfg.IPHashSalt,
		MetricsToken:          cfg.MetricsToken,
		MetricsFailClosed:     cfg.IsProdLike(),
		ReleaseMode:           cfg.IsProdLike(),
	})
	if err != nil {
		logger.Error("failed to initialize router", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              ":" + cfg.HTTPPort,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting Make The Link Little API server",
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
		logger.Info("shutdown signal received", "signal", sig.String())
	case srvErr := <-errCh:
		logger.Error("server exited unexpectedly", "error", srvErr)
		os.Exit(1)
	}

	// Drain HTTP requests first, then flush remaining buffered click analytics events.
	httpShutdownCtx, httpCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer httpCancel()
	if err := srv.Shutdown(httpShutdownCtx); err != nil {
		logger.Error("http shutdown error", "error", err)
	}

	analyticsShutdownCtx, analyticsCancel := context.WithTimeout(context.Background(), cfg.AnalyticsShutdownTimeout)
	defer analyticsCancel()
	if err := tracker.Shutdown(analyticsShutdownCtx); err != nil {
		logger.Error("analytics shutdown drain incomplete", "error", err)
	}
	if err := pcSvc.Shutdown(analyticsShutdownCtx); err != nil {
		logger.Error("page view flusher shutdown drain timeout", "error", err)
	}
	if err := authSvc.Close(analyticsShutdownCtx); err != nil {
		logger.Error("auth async touch drain timeout", "error", err)
	}
	logger.Info("shutdown complete")
}
