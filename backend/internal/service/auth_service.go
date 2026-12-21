package service

import (
	"context"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

// AuthService manages user registration, Argon2id login, rotating refresh sessions, and scoped API keys.
type AuthService struct {
	repo       repository.AuthRepository
	jwt        *auth.JWTManager
	refreshTTL time.Duration
	now        func() time.Time
}

// NewAuthService constructs an AuthService.
func NewAuthService(repo repository.AuthRepository, jwt *auth.JWTManager, refreshTTL time.Duration) *AuthService {
	if refreshTTL <= 0 {
		refreshTTL = 30 * 24 * time.Hour
	}
	return &AuthService{
		repo:       repo,
		jwt:        jwt,
		refreshTTL: refreshTTL,
		now:        time.Now,
	}
}

// Register creates a new user account with an Argon2id password hash and issues initial tokens.
func (s *AuthService) Register(ctx context.Context, input domain.RegisterInput) (*domain.AuthTokenResponse, string, error) {
	email, err := normalizeAndValidateEmail(input.Email)
	if err != nil {
		return nil, "", err
	}
	if err := auth.ValidatePassword(input.Password); err != nil {
		return nil, "", err
	}

	pwHash, err := auth.HashPassword(input.Password)
	if err != nil {
		return nil, "", apperror.Internal(err)
	}

	now := s.now().UTC()
	user := &domain.User{
		ID:           uuid.NewString(),
		Email:        email,
		PasswordHash: pwHash,
		Role:         "user",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateUser(ctx, user); err != nil {
		return nil, "", err
	}
	return s.issueTokens(ctx, user, now)
}

// Login authenticates an email/password pair and starts a rotating refresh session.
func (s *AuthService) Login(ctx context.Context, input domain.LoginInput) (*domain.AuthTokenResponse, string, error) {
	email, err := normalizeAndValidateEmail(input.Email)
	if err != nil {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}
	if input.Password == "" {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}

	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}

	ok, err := auth.VerifyPassword(input.Password, user.PasswordHash)
	if err != nil || !ok {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}
	return s.issueTokens(ctx, user, s.now().UTC())
}

// Refresh rotates a valid refresh token. If an already-revoked token is replayed,
// all active sessions for that user are immediately revoked as a compromise defense.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (*domain.AuthTokenResponse, string, error) {
	raw := strings.TrimSpace(rawRefreshToken)
	if raw == "" {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is required.")
	}

	now := s.now().UTC()
	tokenHash := auth.HashToken(raw)
	session, err := s.repo.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return nil, "", err
	}

	if session.RevokedAt != nil {
		// Replay of a rotated/revoked token: revoke all active sessions for this user.
		_ = s.repo.RevokeAllUserSessions(ctx, session.UserID, now)
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token reuse detected. All sessions have been revoked; please sign in again.")
	}
	if !now.Before(session.ExpiresAt) {
		_ = s.repo.RevokeSession(ctx, session.ID, now)
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token has expired.")
	}

	if err := s.repo.RevokeSession(ctx, session.ID, now); err != nil {
		return nil, "", err
	}
	user, err := s.repo.GetUserByID(ctx, session.UserID)
	if err != nil {
		return nil, "", err
	}
	return s.issueTokens(ctx, user, now)
}

// Logout revokes the session associated with the provided refresh token (if valid).
func (s *AuthService) Logout(ctx context.Context, rawRefreshToken string) error {
	raw := strings.TrimSpace(rawRefreshToken)
	if raw == "" {
		return nil
	}
	session, err := s.repo.GetSessionByTokenHash(ctx, auth.HashToken(raw))
	if err != nil {
		return nil
	}
	return s.repo.RevokeSession(ctx, session.ID, s.now().UTC())
}

// GetUser retrieves the authenticated user profile.
func (s *AuthService) GetUser(ctx context.Context, userID string) (*domain.User, error) {
	return s.repo.GetUserByID(ctx, userID)
}

// CreateAPIKey mints a scoped ltl_live_ API key and persists only its SHA-256 hash.
func (s *AuthService) CreateAPIKey(ctx context.Context, userID string, input domain.CreateAPIKeyInput) (*domain.CreatedAPIKeyResponse, error) {
	label := strings.TrimSpace(input.Label)
	if label == "" || len(label) > 100 {
		return nil, apperror.BadRequest(apperror.CodeInvalidJSON, "API key label must be between 1 and 100 characters.", "label")
	}
	if len(input.Scopes) == 0 {
		return nil, apperror.BadRequest(apperror.CodeInvalidScope, "At least one valid scope is required (links:read, links:write, analytics:read).", "scopes")
	}

	seen := make(map[string]struct{}, len(input.Scopes))
	cleanScopes := make([]string, 0, len(input.Scopes))
	for _, sc := range input.Scopes {
		sc = strings.TrimSpace(sc)
		if _, ok := domain.AllScopes[sc]; !ok {
			return nil, apperror.BadRequest(apperror.CodeInvalidScope, "Unsupported scope: "+sc, "scopes")
		}
		if _, dup := seen[sc]; !dup {
			seen[sc] = struct{}{}
			cleanScopes = append(cleanScopes, sc)
		}
	}

	raw, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		return nil, apperror.Internal(err)
	}

	now := s.now().UTC()
	key := &domain.APIKey{
		ID:        uuid.NewString(),
		UserID:    userID,
		Label:     label,
		KeyPrefix: prefix,
		KeyHash:   hash,
		Scopes:    cleanScopes,
		CreatedAt: now,
	}
	if err := s.repo.CreateAPIKey(ctx, key); err != nil {
		return nil, err
	}
	return &domain.CreatedAPIKeyResponse{
		APIKey: *key,
		Token:  raw,
	}, nil
}

// ListAPIKeys lists all API keys owned by userID (without hashes or plaintext).
func (s *AuthService) ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	return s.repo.ListAPIKeysByUser(ctx, userID)
}

// RevokeAPIKey revokes a user-owned API key.
func (s *AuthService) RevokeAPIKey(ctx context.Context, userID, keyID string) error {
	return s.repo.RevokeAPIKey(ctx, userID, keyID, s.now().UTC())
}

// AuthenticateBearer resolves either an ltl_live_ API key or an HS256 JWT access token.
func (s *AuthService) AuthenticateBearer(ctx context.Context, bearerToken string) (*domain.AuthPrincipal, error) {
	tok := strings.TrimSpace(bearerToken)
	if tok == "" {
		return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "Missing bearer token.")
	}

	now := s.now().UTC()
	if strings.HasPrefix(tok, auth.APIKeyPrefix) {
		key, err := s.repo.GetAPIKeyByHash(ctx, auth.HashToken(tok))
		if err != nil {
			return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key is invalid or revoked.")
		}
		if key.RevokedAt != nil {
			return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key has been revoked.")
		}
		_ = s.repo.TouchAPIKeyLastUsed(ctx, key.ID, now)

		scopeSet := make(map[string]struct{}, len(key.Scopes))
		for _, sc := range key.Scopes {
			scopeSet[sc] = struct{}{}
		}
		return &domain.AuthPrincipal{
			UserID: key.UserID,
			Method: "api_key",
			Scopes: scopeSet,
		}, nil
	}

	claims, err := s.jwt.Verify(tok, now)
	if err != nil {
		return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "Access token is invalid or expired.")
	}
	return &domain.AuthPrincipal{
		UserID: claims.Subject,
		Email:  claims.Email,
		Role:   claims.Role,
		Method: "jwt",
		Scopes: domain.AllScopes,
	}, nil
}

// RefreshTTL returns the configured refresh token cookie lifetime.
func (s *AuthService) RefreshTTL() time.Duration { return s.refreshTTL }

func (s *AuthService) issueTokens(ctx context.Context, user *domain.User, now time.Time) (*domain.AuthTokenResponse, string, error) {
	accessToken, err := s.jwt.Sign(user.ID, user.Email, user.Role, now)
	if err != nil {
		return nil, "", apperror.Internal(err)
	}
	rawRefresh, refreshHash, err := auth.GenerateRefreshToken()
	if err != nil {
		return nil, "", apperror.Internal(err)
	}
	session := &domain.Session{
		ID:               uuid.NewString(),
		UserID:           user.ID,
		RefreshTokenHash: refreshHash,
		ExpiresAt:        now.Add(s.refreshTTL),
		CreatedAt:        now,
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, "", err
	}
	return &domain.AuthTokenResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		ExpiresIn:   int64(s.jwt.TTL().Seconds()),
		User:        *user,
	}, rawRefresh, nil
}

func normalizeAndValidateEmail(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || len(trimmed) > 254 {
		return "", apperror.BadRequest(apperror.CodeInvalidEmail, "A valid email address is required.", "email")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address != trimmed || !strings.Contains(trimmed, "@") {
		return "", apperror.BadRequest(apperror.CodeInvalidEmail, "A valid email address is required.", "email")
	}
	parts := strings.Split(trimmed, "@")
	if len(parts) != 2 || !strings.Contains(parts[1], ".") {
		return "", apperror.BadRequest(apperror.CodeInvalidEmail, "A valid email address is required.", "email")
	}
	return trimmed, nil
}
