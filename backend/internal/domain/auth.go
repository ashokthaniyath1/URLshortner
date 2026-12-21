package domain

import "time"

// API key scopes.
const (
	ScopeLinksRead     = "links:read"
	ScopeLinksWrite    = "links:write"
	ScopeAnalyticsRead = "analytics:read"
	ScopeDomainsRead   = "domains:read"
	ScopeDomainsWrite  = "domains:write"
)

// AllScopes lists every valid API key scope.
var AllScopes = map[string]struct{}{
	ScopeLinksRead:     {},
	ScopeLinksWrite:    {},
	ScopeAnalyticsRead: {},
	ScopeDomainsRead:   {},
	ScopeDomainsWrite:  {},
}

// User represents a registered platform account.
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Session represents a refresh-token-backed login session.
type Session struct {
	ID               string
	UserID           string
	RefreshTokenHash string
	ExpiresAt        time.Time
	RevokedAt        *time.Time
	CreatedAt        time.Time
}

// APIKey represents a scoped programmatic access token (only SHA-256 hash is persisted).
type APIKey struct {
	ID         string     `json:"id"`
	UserID     string     `json:"-"`
	Label      string     `json:"label"`
	KeyPrefix  string     `json:"key_prefix"`
	KeyHash    string     `json:"-"`
	Scopes     []string   `json:"scopes"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// CreatedAPIKeyResponse is returned once on POST /api/v1/api-keys with the plaintext token.
type CreatedAPIKeyResponse struct {
	APIKey
	Token string `json:"token"`
}

// AuthPrincipal is attached to request context when authenticated via JWT or API key.
type AuthPrincipal struct {
	UserID string
	Email  string
	Role   string
	Method string // "jwt" | "api_key"
	Scopes map[string]struct{}
}

// HasScope reports whether the principal is authorized for the given scope.
func (p *AuthPrincipal) HasScope(scope string) bool {
	if p == nil {
		return false
	}
	if p.Method == "jwt" || scope == "" {
		return true
	}
	_, ok := p.Scopes[scope]
	return ok
}

// RegisterInput is the request payload for POST /api/v1/auth/register.
type RegisterInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// LoginInput is the request payload for POST /api/v1/auth/login.
type LoginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// AuthTokenResponse is returned by register, login, and refresh endpoints.
type AuthTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	User        User   `json:"user"`
}

// CreateAPIKeyInput is the request payload for POST /api/v1/api-keys.
type CreateAPIKeyInput struct {
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"`
}
