package middleware

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

const principalContextKey = "auth_principal"

// BearerAuthenticator resolves a bearer token (JWT or ltl_live_ API key) into an AuthPrincipal.
type BearerAuthenticator interface {
	AuthenticateBearer(ctx context.Context, token string) (*domain.AuthPrincipal, error)
}

// GetPrincipal extracts the authenticated principal from Gin context, or nil if anonymous.
func GetPrincipal(c *gin.Context) *domain.AuthPrincipal {
	if v, ok := c.Get(principalContextKey); ok {
		if p, ok := v.(*domain.AuthPrincipal); ok {
			return p
		}
	}
	return nil
}

// OptionalAuth authenticates Bearer tokens when present, rejecting malformed/invalid credentials
// with 401 while allowing unauthenticated requests through as anonymous.
func OptionalAuth(authSvc BearerAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if raw == "" {
			c.Next()
			return
		}
		if len(raw) < 7 || !strings.EqualFold(raw[:7], "Bearer ") {
			WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Authorization header must use Bearer scheme."))
			c.Abort()
			return
		}
		token := strings.TrimSpace(raw[7:])
		principal, err := authSvc.AuthenticateBearer(c.Request.Context(), token)
		if err != nil {
			WriteError(c, err)
			c.Abort()
			return
		}
		c.Set(principalContextKey, principal)
		c.Next()
	}
}

// RequireAuth ensures the request is authenticated and, for API keys, carries requiredScope.
func RequireAuth(requiredScope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetPrincipal(c)
		if principal == nil {
			WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Authentication is required."))
			c.Abort()
			return
		}
		if requiredScope != "" && !principal.HasScope(requiredScope) {
			WriteError(c, apperror.Forbidden(apperror.CodeInsufficientScope, "API key is missing required scope: "+requiredScope))
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireJWT restricts sensitive account/API-key management endpoints to interactive JWT sessions.
func RequireJWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetPrincipal(c)
		if principal == nil {
			WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Authentication is required."))
			c.Abort()
			return
		}
		if principal.Method != "jwt" {
			WriteError(c, apperror.Forbidden(apperror.CodeForbidden, "This endpoint requires a user session token, not an API key."))
			c.Abort()
			return
		}
		c.Next()
	}
}

// ConditionalWriteRateLimit applies a stricter IP bucket for anonymous link creation
// and the standard write bucket for authenticated callers.
func ConditionalWriteRateLimit(anonLimiter, authLimiter *IPRateLimiter) gin.HandlerFunc {
	anonMW := anonLimiter.Middleware()
	authMW := authLimiter.Middleware()
	return func(c *gin.Context) {
		if GetPrincipal(c) == nil {
			anonMW(c)
			return
		}
		authMW(c)
	}
}
