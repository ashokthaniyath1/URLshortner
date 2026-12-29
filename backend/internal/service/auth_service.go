package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

const (
	defaultAPIKeyTouchInterval = 60 * time.Second
	maxAPIKeyTouchCacheEntries = 4096
	maxConcurrentAPIKeyTouches = 16
)

// AuthService manages user registration, Argon2id login, rotating refresh sessions, and scoped API keys.
type AuthService struct {
	repo          repository.AuthRepository
	jwt           *auth.JWTManager
	refreshTTL    time.Duration
	touchInterval time.Duration
	logger        *slog.Logger
	now           func() time.Time

	touchMu        sync.Mutex
	lastTouchByKey map[string]time.Time
	touchSem       chan struct{}
	touchWG        sync.WaitGroup
}

// NewAuthService constructs an AuthService.
func NewAuthService(repo repository.AuthRepository, jwt *auth.JWTManager, refreshTTL time.Duration) *AuthService {
	if refreshTTL <= 0 {
		refreshTTL = 30 * 24 * time.Hour
	}
	return &AuthService{
		repo:           repo,
		jwt:            jwt,
		refreshTTL:     refreshTTL,
		touchInterval:  defaultAPIKeyTouchInterval,
		logger:         slog.Default(),
		now:            time.Now,
		lastTouchByKey: make(map[string]time.Time),
		touchSem:       make(chan struct{}, maxConcurrentAPIKeyTouches),
	}
}

// WithAPIKeyTouchInterval configures the minimum interval between asynchronous last_used_at writes per API key.
func (s *AuthService) WithAPIKeyTouchInterval(d time.Duration) *AuthService {
	if d >= 0 {
		s.touchInterval = d
	}
	return s
}

// Close waits for any in-flight asynchronous API-key touch writes to complete until ctx expires.
func (s *AuthService) Close(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.touchWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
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
// Unknown emails still execute Argon2id work to prevent timing-based email enumeration.
func (s *AuthService) Login(ctx context.Context, input domain.LoginInput) (*domain.AuthTokenResponse, string, error) {
	email, err := normalizeAndValidateEmail(input.Email)
	if err != nil {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}
	if input.Password == "" || len(input.Password) > auth.MaxPasswordLength {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}

	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		var appErr *apperror.AppError
		if errors.As(err, &appErr) && appErr.Code == apperror.CodeInvalidCredentials {
			auth.VerifyDummyPassword(input.Password)
			return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
		}
		return nil, "", err
	}

	ok, err := auth.VerifyPassword(input.Password, user.PasswordHash)
	if err != nil || !ok {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}
	return s.issueTokens(ctx, user, s.now().UTC())
}

// Refresh atomically rotates a valid refresh token. If an already-revoked token is replayed,
// all active sessions for that user are atomically revoked inside the same transaction.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (*domain.AuthTokenResponse, string, error) {
	raw := strings.TrimSpace(rawRefreshToken)
	if raw == "" {
		return nil, "", apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is required.")
	}

	now := s.now().UTC()
	rawRefresh, refreshHash, err := auth.GenerateRefreshToken()
	if err != nil {
		return nil, "", apperror.Internal(err)
	}
	nextSession := &domain.Session{
		ID:               uuid.NewString(),
		RefreshTokenHash: refreshHash,
		ExpiresAt:        now.Add(s.refreshTTL),
		CreatedAt:        now,
	}

	user, err := s.repo.RotateSession(ctx, auth.HashToken(raw), nextSession, now)
	if err != nil {
		return nil, "", err
	}
	accessToken, err := s.jwt.Sign(user.ID, user.Email, user.Role, now)
	if err != nil {
		return nil, "", apperror.Internal(err)
	}
	return &domain.AuthTokenResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		ExpiresIn:   int64(s.jwt.TTL().Seconds()),
		User:        *user,
	}, rawRefresh, nil
}

// Logout revokes the session associated with the provided refresh token (idempotent if unknown).
func (s *AuthService) Logout(ctx context.Context, rawRefreshToken string) error {
	raw := strings.TrimSpace(rawRefreshToken)
	if raw == "" {
		return nil
	}
	session, err := s.repo.GetSessionByTokenHash(ctx, auth.HashToken(raw))
	if err != nil {
		var appErr *apperror.AppError
		if errors.As(err, &appErr) && appErr.Code == apperror.CodeInvalidRefreshToken {
			return nil
		}
		return err
	}
	return s.repo.RevokeSession(ctx, session.ID, s.now().UTC())
}

// GetUser retrieves the authenticated user profile.
func (s *AuthService) GetUser(ctx context.Context, userID string) (*domain.User, error) {
	return s.repo.GetUserByID(ctx, userID)
}

// EnsureInternalUser idempotently returns or creates the default service account used when
// INTERNAL_AUTH_ENABLED=true. The generated password is random and never returned or logged.
func (s *AuthService) EnsureInternalUser(ctx context.Context, rawEmail string) (*domain.User, error) {
	email, err := normalizeAndValidateEmail(rawEmail)
	if err != nil {
		return nil, err
	}
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err == nil {
		return user, nil
	}
	var appErr *apperror.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeInvalidCredentials {
		return nil, err
	}

	rawSecret := make([]byte, 32)
	if _, err := rand.Read(rawSecret); err != nil {
		return nil, apperror.Internal(err)
	}
	pwHash, err := auth.HashPassword(base64.RawURLEncoding.EncodeToString(rawSecret))
	if err != nil {
		return nil, apperror.Internal(err)
	}

	now := s.now().UTC()
	created := &domain.User{
		ID:           uuid.NewString(),
		Email:        email,
		PasswordHash: pwHash,
		Role:         "admin",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateUser(ctx, created); err != nil {
		// Handle concurrent startup races across multiple replicas cleanly.
		if errors.As(err, &appErr) && appErr.Code == apperror.CodeEmailAlreadyExists {
			return s.repo.GetUserByEmail(ctx, email)
		}
		return nil, err
	}
	return created, nil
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
			var appErr *apperror.AppError
			if errors.As(err, &appErr) && appErr.Code == apperror.CodeInvalidAPIKey {
				return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key is invalid or revoked.")
			}
			return nil, err
		}
		if key.RevokedAt != nil {
			return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key has been revoked.")
		}
		s.touchAPIKeyAsync(ctx, key.ID, now)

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

func (s *AuthService) shouldTouchAPIKey(keyID string, now time.Time) bool {
	s.touchMu.Lock()
	defer s.touchMu.Unlock()

	if last, ok := s.lastTouchByKey[keyID]; ok && now.Sub(last) < s.touchInterval {
		return false
	}
	if len(s.lastTouchByKey) >= maxAPIKeyTouchCacheEntries {
		for k, ts := range s.lastTouchByKey {
			if now.Sub(ts) >= s.touchInterval {
				delete(s.lastTouchByKey, k)
			}
		}
		if len(s.lastTouchByKey) >= maxAPIKeyTouchCacheEntries {
			for k := range s.lastTouchByKey {
				delete(s.lastTouchByKey, k)
				break
			}
		}
	}
	s.lastTouchByKey[keyID] = now
	return true
}

func (s *AuthService) touchAPIKeyAsync(ctx context.Context, keyID string, now time.Time) {
	if !s.shouldTouchAPIKey(keyID, now) {
		return
	}
	select {
	case s.touchSem <- struct{}{}:
	default:
		return
	}
	s.touchWG.Add(1)
	go func() {
		defer s.touchWG.Done()
		defer func() { <-s.touchSem }()
		tCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := s.repo.TouchAPIKeyLastUsed(tCtx, keyID, now); err != nil && s.logger != nil {
			s.logger.Warn("failed to update api key last_used_at", "key_id", keyID, "error", err)
		}
	}()
}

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
