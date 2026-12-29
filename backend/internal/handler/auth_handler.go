package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/middleware"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

const RefreshCookieName = "ltl_refresh_token"

// AuthHandler handles user registration, login, refresh rotation, logout, and scoped API keys.
type AuthHandler struct {
	authSvc      *service.AuthService
	cookieSecure bool
}

// NewAuthHandler constructs an AuthHandler.
func NewAuthHandler(authSvc *service.AuthService, cookieSecure bool) *AuthHandler {
	return &AuthHandler{
		authSvc:      authSvc,
		cookieSecure: cookieSecure,
	}
}

// Register handles POST /api/v1/auth/register.
func (h *AuthHandler) Register(c *gin.Context) {
	var input domain.RegisterInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	res, rawRefresh, err := h.authSvc.Register(c.Request.Context(), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	h.setRefreshCookie(c, rawRefresh, int(h.authSvc.RefreshTTL().Seconds()))
	c.JSON(http.StatusCreated, res)
}

// Login handles POST /api/v1/auth/login.
func (h *AuthHandler) Login(c *gin.Context) {
	var input domain.LoginInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	res, rawRefresh, err := h.authSvc.Login(c.Request.Context(), input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	h.setRefreshCookie(c, rawRefresh, int(h.authSvc.RefreshTTL().Seconds()))
	c.JSON(http.StatusOK, res)
}

// Refresh handles POST /api/v1/auth/refresh using the HttpOnly refresh cookie.
func (h *AuthHandler) Refresh(c *gin.Context) {
	rawRefresh, err := c.Cookie(RefreshCookieName)
	if err != nil {
		middleware.WriteError(c, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token cookie is missing."))
		return
	}
	res, newRefresh, err := h.authSvc.Refresh(c.Request.Context(), rawRefresh)
	if err != nil {
		h.clearRefreshCookie(c)
		middleware.WriteError(c, err)
		return
	}
	h.setRefreshCookie(c, newRefresh, int(h.authSvc.RefreshTTL().Seconds()))
	c.JSON(http.StatusOK, res)
}

// Logout handles POST /api/v1/auth/logout.
func (h *AuthHandler) Logout(c *gin.Context) {
	var logoutErr error
	if rawRefresh, err := c.Cookie(RefreshCookieName); err == nil {
		logoutErr = h.authSvc.Logout(c.Request.Context(), rawRefresh)
	}
	h.clearRefreshCookie(c)
	if logoutErr != nil {
		middleware.WriteError(c, logoutErr)
		return
	}
	c.Status(http.StatusNoContent)
}

// Me handles GET /api/v1/auth/me.
func (h *AuthHandler) Me(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if principal == nil {
		middleware.WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Authentication is required."))
		return
	}
	user, err := h.authSvc.GetUser(c.Request.Context(), principal.UserID)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, user)
}

// CreateAPIKey handles POST /api/v1/api-keys.
func (h *AuthHandler) CreateAPIKey(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	var input domain.CreateAPIKeyInput
	if err := c.ShouldBindJSON(&input); err != nil {
		middleware.WriteError(c, apperror.BadRequest(apperror.CodeInvalidJSON, "Request body must be valid JSON.", ""))
		return
	}
	created, err := h.authSvc.CreateAPIKey(c.Request.Context(), principal.UserID, input)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, created)
}

// ListAPIKeys handles GET /api/v1/api-keys.
func (h *AuthHandler) ListAPIKeys(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	keys, err := h.authSvc.ListAPIKeys(c.Request.Context(), principal.UserID)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": keys})
}

// RevokeAPIKey handles DELETE /api/v1/api-keys/:id.
func (h *AuthHandler) RevokeAPIKey(c *gin.Context) {
	principal := middleware.GetPrincipal(c)
	if err := h.authSvc.RevokeAPIKey(c.Request.Context(), principal.UserID, c.Param("id")); err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AuthHandler) setRefreshCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(RefreshCookieName, value, maxAge, "/api/v1/auth", "", h.cookieSecure, true)
}

func (h *AuthHandler) clearRefreshCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(RefreshCookieName, "", -1, "/api/v1/auth", "", h.cookieSecure, true)
}
