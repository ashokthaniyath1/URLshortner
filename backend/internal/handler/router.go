package handler

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
)

// RouterConfig configures middleware and security settings for the Gin engine.
type RouterConfig struct {
	CORSAllowedOrigins    []string
	TrustedProxies        []string
	RateLimitWriteRPM     int
	RateLimitAnonWriteRPM int
	RateLimitReadRPM      int
	Authenticator         middleware.BearerAuthenticator
	AuthHandler           *AuthHandler
	TenancyHandler        *TenancyHandler
	QRHandler             *QRHandler
	PagesCampaignsHandler *PagesCampaignsHandler
	Logger                *slog.Logger
	Metrics               *observability.Metrics
	ReleaseMode           bool
}

// NewRouter builds the configured Gin HTTP engine matching API_SPEC.md.
func NewRouter(h *Handler, cfg RouterConfig) (*gin.Engine, error) {
	if cfg.ReleaseMode {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()
	if err := engine.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, err
	}

	engine.Use(
		middleware.RequestID(),
		middleware.Recovery(cfg.Logger),
		middleware.SecurityHeaders(),
		middleware.CORS(cfg.CORSAllowedOrigins),
		middleware.StructuredLogger(cfg.Logger, cfg.Metrics),
	)

	// Operational endpoints
	engine.GET("/health/live", h.HealthLive)
	engine.GET("/health/ready", h.HealthReady)
	engine.GET("/metrics", h.Metrics)

	writeLimiter := middleware.NewIPRateLimiter(cfg.RateLimitWriteRPM)
	anonWriteLimiter := middleware.NewIPRateLimiter(cfg.RateLimitAnonWriteRPM)
	readLimiter := middleware.NewIPRateLimiter(cfg.RateLimitReadRPM).Middleware()
	conditionalWriteLimiter := middleware.ConditionalWriteRateLimit(anonWriteLimiter, writeLimiter)

	v1 := engine.Group("/api/v1")
	if cfg.Authenticator != nil {
		v1.Use(middleware.OptionalAuth(cfg.Authenticator))
	}
	{
		if cfg.AuthHandler != nil {
			authGroup := v1.Group("/auth")
			{
				authGroup.POST("/register", writeLimiter.Middleware(), cfg.AuthHandler.Register)
				authGroup.POST("/login", writeLimiter.Middleware(), cfg.AuthHandler.Login)
				authGroup.POST("/refresh", writeLimiter.Middleware(), cfg.AuthHandler.Refresh)
				authGroup.POST("/logout", writeLimiter.Middleware(), cfg.AuthHandler.Logout)
				authGroup.GET("/me", readLimiter, middleware.RequireAuth(""), cfg.AuthHandler.Me)
			}

			keyGroup := v1.Group("/api-keys", middleware.RequireJWT())
			{
				keyGroup.POST("", writeLimiter.Middleware(), cfg.AuthHandler.CreateAPIKey)
				keyGroup.GET("", readLimiter, cfg.AuthHandler.ListAPIKeys)
				keyGroup.DELETE("/:id", writeLimiter.Middleware(), cfg.AuthHandler.RevokeAPIKey)
			}
		}

		if cfg.TenancyHandler != nil {
			wsGroup := v1.Group("/workspaces", middleware.RequireAuth(""))
			{
				wsGroup.GET("", readLimiter, cfg.TenancyHandler.ListWorkspaces)
				wsGroup.POST("", writeLimiter.Middleware(), middleware.RequireJWT(), cfg.TenancyHandler.CreateWorkspace)

				wsGroup.GET("/:wsId/domains", readLimiter, middleware.RequireAuth(domain.ScopeDomainsRead), cfg.TenancyHandler.ListCustomDomains)
				wsGroup.POST("/:wsId/domains", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeDomainsWrite), cfg.TenancyHandler.AddCustomDomain)
				wsGroup.POST("/:wsId/domains/:domainId/verify", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeDomainsWrite), cfg.TenancyHandler.VerifyCustomDomain)
				wsGroup.DELETE("/:wsId/domains/:domainId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeDomainsWrite), cfg.TenancyHandler.DeleteCustomDomain)

				wsGroup.GET("/:wsId/tags", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), cfg.TenancyHandler.ListTags)
				wsGroup.POST("/:wsId/tags", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.TenancyHandler.CreateTag)
				wsGroup.DELETE("/:wsId/tags/:tagId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.TenancyHandler.DeleteTag)

				if cfg.QRHandler != nil {
					wsGroup.GET("/:wsId/qrcodes", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), cfg.QRHandler.ListQRCodes)
					wsGroup.POST("/:wsId/qrcodes", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.QRHandler.CreateQRCode)
					wsGroup.PATCH("/:wsId/qrcodes/:qrId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.QRHandler.UpdateQRCode)
					wsGroup.DELETE("/:wsId/qrcodes/:qrId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.QRHandler.DeleteQRCode)

					wsGroup.GET("/:wsId/links/bulk", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), cfg.QRHandler.ListBulkJobs)
					wsGroup.POST("/:wsId/links/bulk", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.QRHandler.UploadBulkCSV)
				}

				if cfg.PagesCampaignsHandler != nil {
					wsGroup.GET("/:wsId/pages", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), cfg.PagesCampaignsHandler.ListPages)
					wsGroup.POST("/:wsId/pages", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.CreatePage)
					wsGroup.PATCH("/:wsId/pages/:pageId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.UpdatePage)
					wsGroup.DELETE("/:wsId/pages/:pageId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.DeletePage)

					wsGroup.GET("/:wsId/campaigns", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), cfg.PagesCampaignsHandler.ListCampaigns)
					wsGroup.POST("/:wsId/campaigns", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.CreateCampaign)
					wsGroup.POST("/:wsId/campaigns/:campaignId/links", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.AddCampaignLink)
					wsGroup.DELETE("/:wsId/campaigns/:campaignId", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), cfg.PagesCampaignsHandler.DeleteCampaign)
				}

				wsGroup.GET("/:wsId/analytics/overview", readLimiter, middleware.RequireAuth(domain.ScopeAnalyticsRead), h.GetWorkspaceAnalytics)
				wsGroup.GET("/:wsId/analytics/export.csv", readLimiter, middleware.RequireAuth(domain.ScopeAnalyticsRead), h.ExportAnalyticsCSV)
			}
		}

		// POST /api/v1/links allows anonymous creation (stricter rate limit + bot check + 7d expiry)
		// OR authenticated creation (JWT or API key with links:write).
		v1.POST("/links", conditionalWriteLimiter, h.CreateLink)

		// Link management & analytics require authentication + tenant ownership.
		v1.GET("/links", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), h.ListLinks)
		v1.GET("/links/:id", readLimiter, middleware.RequireAuth(domain.ScopeLinksRead), h.GetLink)
		v1.PATCH("/links/:id", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), h.UpdateLink)
		v1.DELETE("/links/:id", writeLimiter.Middleware(), middleware.RequireAuth(domain.ScopeLinksWrite), h.DeleteLink)
		v1.GET("/links/:id/analytics", readLimiter, middleware.RequireAuth(domain.ScopeAnalyticsRead), h.GetLinkAnalytics)
		v1.GET("/links/:id/analytics/live", readLimiter, h.GetLiveLinkAnalytics)
	}

	// Public Link-in-Bio landing pages
	if cfg.PagesCampaignsHandler != nil {
		engine.GET("/p/:slug", readLimiter, cfg.PagesCampaignsHandler.RenderPublicPage)
	}

	// Public redirect hot paths (/r/:code for shared-domain deployments like Vercel Services,
	// and /:code for dedicated short domains).
	engine.GET("/r/:code", readLimiter, h.Redirect)
	engine.GET("/:code", readLimiter, h.Redirect)

	return engine, nil
}

// RedirectRouterConfig configures the standalone high-performance cmd/redirect HTTP engine.
type RedirectRouterConfig struct {
	TrustedProxies   []string
	RateLimitReadRPM int
	Logger           *slog.Logger
	Metrics          *observability.Metrics
	ReleaseMode      bool
}

// NewRedirectRouter builds a minimal, low-overhead Gin engine dedicated solely to redirects and probes.
func NewRedirectRouter(h *Handler, cfg RedirectRouterConfig) (*gin.Engine, error) {
	if cfg.ReleaseMode {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()
	if err := engine.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, err
	}

	engine.Use(
		middleware.RequestID(),
		middleware.Recovery(cfg.Logger),
		middleware.SecurityHeaders(),
		middleware.StructuredLogger(cfg.Logger, cfg.Metrics),
	)

	engine.GET("/health/live", h.HealthLive)
	engine.GET("/health/ready", h.HealthReady)
	engine.GET("/metrics", h.Metrics)

	readLimiter := middleware.NewIPRateLimiter(cfg.RateLimitReadRPM).Middleware()
	engine.GET("/r/:code", readLimiter, h.Redirect)
	engine.GET("/:code", readLimiter, h.Redirect)

	return engine, nil
}
