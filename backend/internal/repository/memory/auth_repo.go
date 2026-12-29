package memory

import (
	"context"
	"sort"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) CreateUser(_ context.Context, user *domain.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.usersByEmail[user.Email]; exists {
		return apperror.Conflict(apperror.CodeEmailAlreadyExists, "An account with this email already exists.", "email")
	}
	cp := *user
	r.usersByID[cp.ID] = &cp
	r.usersByEmail[cp.Email] = cp.ID
	return nil
}

func (r *Repository) GetUserByEmail(_ context.Context, email string) (*domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.usersByEmail[email]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
	}
	cp := *r.usersByID[id]
	return &cp, nil
}

func (r *Repository) GetUserByID(_ context.Context, id string) (*domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	u, ok := r.usersByID[id]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "User account not found.")
	}
	cp := *u
	return &cp, nil
}

func (r *Repository) CreateSession(_ context.Context, session *domain.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.sessionsByID[cp.ID] = &cp
	r.sessionsByHash[cp.RefreshTokenHash] = &cp
	return nil
}

func (r *Repository) GetSessionByTokenHash(_ context.Context, tokenHash string) (*domain.Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sessionsByHash[tokenHash]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is invalid or expired.")
	}
	cp := *s
	if s.RevokedAt != nil {
		t := *s.RevokedAt
		cp.RevokedAt = &t
	}
	return &cp, nil
}

func (r *Repository) RotateSession(_ context.Context, currentTokenHash string, nextSession *domain.Session, now time.Time) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessionsByHash[currentTokenHash]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is invalid or expired.")
	}

	if s.RevokedAt != nil {
		t := now
		for _, sess := range r.sessionsByID {
			if sess.UserID == s.UserID && sess.RevokedAt == nil {
				sess.RevokedAt = &t
			}
		}
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token reuse detected. All sessions have been revoked; please sign in again.")
	}

	if !now.Before(s.ExpiresAt) {
		t := now
		s.RevokedAt = &t
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token has expired.")
	}

	u, ok := r.usersByID[s.UserID]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "User account not found.")
	}

	t := now
	s.RevokedAt = &t

	nextSession.UserID = s.UserID
	cp := *nextSession
	r.sessionsByID[cp.ID] = &cp
	r.sessionsByHash[cp.RefreshTokenHash] = &cp

	userCopy := *u
	return &userCopy, nil
}

func (r *Repository) RevokeSession(_ context.Context, sessionID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessionsByID[sessionID]; ok && s.RevokedAt == nil {
		t := revokedAt
		s.RevokedAt = &t
	}
	return nil
}

func (r *Repository) RevokeAllUserSessions(_ context.Context, userID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := revokedAt
	for _, s := range r.sessionsByID {
		if s.UserID == userID && s.RevokedAt == nil {
			s.RevokedAt = &t
		}
	}
	return nil
}

func (r *Repository) CreateAPIKey(_ context.Context, key *domain.APIKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAPIKey(key)
	r.apiKeysByID[cp.ID] = cp
	r.apiKeysByHash[cp.KeyHash] = cp
	return nil
}

func (r *Repository) GetAPIKeyByHash(_ context.Context, keyHash string) (*domain.APIKey, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	k, ok := r.apiKeysByHash[keyHash]
	if !ok {
		return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key is invalid or revoked.")
	}
	return cloneAPIKey(k), nil
}

func (r *Repository) ListAPIKeysByUser(_ context.Context, userID string) ([]domain.APIKey, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.APIKey, 0)
	for _, k := range r.apiKeysByID {
		if k.UserID == userID {
			out = append(out, *cloneAPIKey(k))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (r *Repository) RevokeAPIKey(_ context.Context, userID, keyID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.apiKeysByID[keyID]
	if !ok || k.UserID != userID || k.RevokedAt != nil {
		return apperror.NotFound(apperror.CodeInvalidAPIKey, "API key not found or already revoked.")
	}
	t := revokedAt
	k.RevokedAt = &t
	return nil
}

func (r *Repository) TouchAPIKeyLastUsed(_ context.Context, keyID string, usedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if k, ok := r.apiKeysByID[keyID]; ok {
		t := usedAt
		k.LastUsedAt = &t
	}
	return nil
}

func cloneAPIKey(k *domain.APIKey) *domain.APIKey {
	cp := *k
	cp.Scopes = append([]string(nil), k.Scopes...)
	if k.RevokedAt != nil {
		t := *k.RevokedAt
		cp.RevokedAt = &t
	}
	if k.LastUsedAt != nil {
		t := *k.LastUsedAt
		cp.LastUsedAt = &t
	}
	return &cp
}
