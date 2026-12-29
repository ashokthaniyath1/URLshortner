package middleware

import (
	"context"
	"crypto/subtle"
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

// InternalAuthFallback attaches a default internal workspace principal when no Authorization header
// was supplied. Must be registered after OptionalAuth so explicit Bearer tokens (JWTs and scoped API
// keys) remain strictly validated and never escalated.
func InternalAuthFallback(defaultPrincipal *domain.AuthPrincipal) gin.HandlerFunc {
	if defaultPrincipal == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		if GetPrincipal(c) == nil {
			copyPrincipal := *defaultPrincipal
			c.Set(principalContextKey, &copyPrincipal)
		}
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

// NoStoreHeaders prevents browsers and shared proxies from caching sensitive auth or API-key responses.
func NoStoreHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Pragma", "no-cache")
		c.Next()
	}
}

// OriginGuard blocks cross-origin browser requests to cookie-authenticated endpoints (e.g. /refresh, /logout).
// Non-browser clients without Origin/Sec-Fetch-Site headers and same-origin requests are permitted.
func OriginGuard(allowedOrigins []string) gin.HandlerFunc {
	allowSet := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		clean := strings.TrimRight(strings.TrimSpace(o), "/")
		if clean != "" {
			allowSet[clean] = struct{}{}
		}
	}
	return func(c *gin.Context) {
		origin := strings.TrimRight(strings.TrimSpace(c.GetHeader("Origin")), "/")
		if origin != "" {
			if _, ok := allowSet[origin]; ok {
				c.Next()
				return
			}
			host := strings.TrimSpace(c.Request.Host)
			if host != "" && (strings.EqualFold(origin, "https://"+host) || strings.EqualFold(origin, "http://"+host)) {
				c.Next()
				return
			}
			WriteError(c, apperror.Forbidden(apperror.CodeForbidden, "Cross-origin request to auth endpoint is not permitted."))
			c.Abort()
			return
		}
		if strings.EqualFold(strings.TrimSpace(c.GetHeader("Sec-Fetch-Site")), "cross-site") {
			WriteError(c, apperror.Forbidden(apperror.CodeForbidden, "Cross-site request to auth endpoint is not permitted."))
			c.Abort()
			return
		}
		c.Next()
	}
}

// MetricsAuth protects the Prometheus /metrics endpoint using constant-time Bearer token comparison.
// When failClosed is true (staging/production) and token is empty, /metrics fails closed with 403 Forbidden.
func MetricsAuth(token string, failClosed bool) gin.HandlerFunc {
	expected := strings.TrimSpace(token)
	return func(c *gin.Context) {
		if expected == "" {
			if failClosed {
				WriteError(c, apperror.Forbidden(apperror.CodeForbidden, "Metrics endpoint requires METRICS_BEARER_TOKEN in this environment."))
				c.Abort()
				return
			}
			c.Next()
			return
		}
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if len(raw) < 7 || !strings.EqualFold(raw[:7], "Bearer ") {
			WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Metrics endpoint requires Bearer authentication."))
			c.Abort()
			return
		}
		got := strings.TrimSpace(raw[7:])
		if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			WriteError(c, apperror.Unauthorized(apperror.CodeUnauthorized, "Invalid metrics credentials."))
			c.Abort()
			return
		}
		c.Next()
	}
}
