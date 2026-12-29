package handler

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/analytics"
	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

// Handler groups HTTP endpoint handlers for links, redirects, analytics, and operational probes.
type Handler struct {
	svc          *service.LinkService
	tracker      *analytics.Tracker
	linkRepo     repository.LinkRepository
	linkCache    cache.LinkCache
	metrics      *observability.Metrics
	redisEnabled bool
}

// New constructs a Handler.
func New(
	svc *service.LinkService,
	tracker *analytics.Tracker,
	linkRepo repository.LinkRepository,
	linkCache cache.LinkCache,
	metrics *observability.Metrics,
	redisEnabled bool,
) *Handler {
	return &Handler{
		svc:          svc,
		tracker:      tracker,
		linkRepo:     linkRepo,
		linkCache:    linkCache,
		metrics:      metrics,
		redisEnabled: redisEnabled,
	}
}

// CreateLink handles POST /api/v1/links (supports both authenticated users/API keys and rate-limited anonymous callers).
func (h *Handler) CreateLink(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if principal != nil && !principal.HasScope(domain.ScopeLinksWrite) {
		middleware.WriteError(c, apperror.Forbidden(apperror.CodeInsufficientScope, "API key is missing required scope: "+domain.ScopeLinksWrite))
		return
	}

	var input domain.CreateLinkInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	if principal != nil {
		uid := principal.UserID
		input.OwnerID = &uid
	}

	link, err := h.svc.CreateLink(c.Request.Context(), input, c.ClientIP())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, link)
}

// ListLinks handles GET /api/v1/links (scoped to the authenticated user).
func (h *Handler) ListLinks(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	uid := principal.UserID
	filter := domain.LinkListFilter{
		OwnerID: &uid,
		Query:   c.Query("q"),
		Tag:     strings.TrimSpace(c.Query("tag")),
		Status:  strings.ToLower(strings.TrimSpace(c.Query("status"))),
		Limit:   parseIntQuery(c, "limit", 25),
		Offset:  parseIntQuery(c, "offset", 0),
		Cursor:  strings.TrimSpace(c.Query("cursor")),
	}
	if wsID := strings.TrimSpace(c.Query("workspace_id")); wsID != "" {
		filter.WorkspaceID = &wsID
	}
	if domID := strings.TrimSpace(c.Query("domain_id")); domID != "" {
		filter.DomainID = &domID
	}
	if rawIncludeArchived := strings.TrimSpace(c.Query("include_archived")); rawIncludeArchived != "" {
		if b, err := strconv.ParseBool(rawIncludeArchived); err == nil {
			filter.IncludeArchived = b
		}
	}
	if rawHasUTM := strings.TrimSpace(c.Query("has_utm")); rawHasUTM != "" {
		if b, err := strconv.ParseBool(rawHasUTM); err == nil {
			filter.HasUTM = &b
		}
	}

	result, err := h.svc.ListLinks(c.Request.Context(), filter)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// GetLink handles GET /api/v1/links/:id (enforces tenant ownership).
func (h *Handler) GetLink(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	link, err := h.svc.GetLink(c.Request.Context(), principal.UserID, c.Param("id"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, link)
}

// UpdateLink handles PATCH /api/v1/links/:id (enforces tenant ownership).
func (h *Handler) UpdateLink(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.UpdateLinkInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	link, err := h.svc.UpdateLink(c.Request.Context(), principal.UserID, c.Param("id"), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, link)
}

// DeleteLink handles DELETE /api/v1/links/:id (enforces tenant ownership).
func (h *Handler) DeleteLink(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if err := h.svc.DeleteLink(c.Request.Context(), principal.UserID, c.Param("id")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// GetLinkAnalytics handles GET /api/v1/links/:id/analytics (enforces tenant ownership).
func (h *Handler) GetLinkAnalytics(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	days := parseIntQuery(c, "days", 14)
	stats, err := h.svc.GetAnalytics(c.Request.Context(), principal.UserID, c.Param("id"), days)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// GetLiveLinkAnalytics handles GET /api/v1/links/:id/analytics/live.
// Allows real-time analytics for anonymous links by UUID while strictly enforcing ownership for user links.
func (h *Handler) GetLiveLinkAnalytics(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	ownerID := ""
	if principal != nil {
		if !principal.HasScope(domain.ScopeAnalyticsRead) {
			middleware.WriteError(c, apperror.Forbidden(apperror.CodeInsufficientScope, "API key is missing required scope: "+domain.ScopeAnalyticsRead))
			return
		}
		ownerID = principal.UserID
	}
	days := parseIntQuery(c, "days", 14)
	channel := c.Query("channel")
	stats, err := h.svc.GetLiveLinkAnalytics(c.Request.Context(), ownerID, c.Param("id"), channel, days)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// GetWorkspaceAnalytics handles GET /api/v1/workspaces/:wsId/analytics/overview.
func (h *Handler) GetWorkspaceAnalytics(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	days := parseIntQuery(c, "days", 14)
	linkID := strings.TrimSpace(c.Query("link_id"))
	channel := strings.TrimSpace(c.Query("channel"))
	stats, err := h.svc.GetWorkspaceAnalytics(c.Request.Context(), principal.UserID, c.Param("wsId"), linkID, channel, days)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// ExportAnalyticsCSV handles GET /api/v1/workspaces/:wsId/analytics/export.csv.
func (h *Handler) ExportAnalyticsCSV(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	days := parseIntQuery(c, "days", 30)
	linkID := strings.TrimSpace(c.Query("link_id"))
	channel := strings.TrimSpace(c.Query("channel"))
	stats, err := h.svc.GetWorkspaceAnalytics(c.Request.Context(), principal.UserID, c.Param("wsId"), linkID, channel, days)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"date", "engagements", "unique_visitors"})
	for _, d := range stats.Daily {
		_ = w.Write([]string{d.Date, strconv.FormatInt(d.Clicks, 10), strconv.FormatInt(d.UniqueVisitors, 10)})
	}
	w.Flush()
	c.Header("Content-Disposition", `attachment; filename="relay-analytics.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// Redirect handles GET /:code — ultra-fast non-blocking Host+slug hot path.
func (h *Handler) Redirect(c *gin.Context) {
	start := time.Now()
	code := c.Param("code")
	res, err := h.svc.ResolveHostSlug(c.Request.Context(), c.Request.Host, code)
	if h.metrics != nil {
		h.metrics.ObserveRedirectDuration(time.Since(start))
	}
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	// Never block the redirect response on analytics persistence.
	if h.tracker != nil {
		channel := domain.ChannelLinkClick
		if strings.EqualFold(c.Query("r"), "qr") {
			channel = domain.ChannelQRScan
		}
		h.tracker.EnqueueWithChannel(
			res.LinkID,
			c.ClientIP(),
			c.Request.UserAgent(),
			c.Request.Referer(),
			c.GetHeader("CF-IPCountry"),
			channel,
			time.Now().UTC(),
		)
	}

	c.Header("Cache-Control", "private, max-age=0, no-cache")
	c.Header("X-Cache-Status", string(res.CacheStatus))
	c.Redirect(http.StatusFound, res.DestinationURL)
}

// HealthLive handles GET /health/live.
func (h *Handler) HealthLive(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// HealthReady handles GET /health/ready.
// Readiness fails only if the source-of-truth database is unreachable; Redis degradation stays ready.
func (h *Handler) HealthReady(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	dbStatus := "ok"
	httpCode := http.StatusOK
	if err := h.linkRepo.Ping(ctx); err != nil {
		dbStatus = "unavailable"
		httpCode = http.StatusServiceUnavailable
	}

	redisStatus := "disabled"
	if h.redisEnabled && h.linkCache != nil {
		if err := h.linkCache.Ping(ctx); err != nil {
			redisStatus = "degraded"
		} else {
			redisStatus = "ok"
		}
	}

	overall := "ready"
	if httpCode != http.StatusOK {
		overall = "not_ready"
	}
	c.JSON(httpCode, gin.H{
		"status":   overall,
		"database": dbStatus,
		"redis":    redisStatus,
	})
}

// Metrics handles GET /metrics in Prometheus exposition format.
func (h *Handler) Metrics(c *gin.Context) {
	if h.metrics == nil {
		c.String(http.StatusOK, "")
		return
	}
	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(h.metrics.PrometheusText()))
}

func parseIntQuery(c *gin.Context, key string, fallback int) int {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}
