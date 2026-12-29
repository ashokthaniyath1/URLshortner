package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) CreateUser(ctx context.Context, user *domain.User) error {
	const q = `
		INSERT INTO users (id, email, password_hash, role, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := r.pool.Exec(ctx, q, user.ID, user.Email, user.PasswordHash, user.Role, user.CreatedAt, user.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return apperror.Conflict(apperror.CodeEmailAlreadyExists, "An account with this email already exists.", "email")
		}
		return apperror.Internal(fmt.Errorf("insert user: %w", err))
	}
	return nil
}

func (r *Repository) GetUserByEmail(ctx context.Context, email string) (*domain.User, error) {
	const q = `SELECT id, email, password_hash, role, created_at, updated_at FROM users WHERE email = $1`
	var u domain.User
	err := r.pool.QueryRow(ctx, q, email).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeInvalidCredentials, "Invalid email or password.")
		}
		return nil, apperror.Internal(fmt.Errorf("query user by email: %w", err))
	}
	return &u, nil
}

func (r *Repository) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	const q = `SELECT id, email, password_hash, role, created_at, updated_at FROM users WHERE id = $1`
	var u domain.User
	err := r.pool.QueryRow(ctx, q, id).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "User account not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("query user by id: %w", err))
	}
	return &u, nil
}

func (r *Repository) CreateSession(ctx context.Context, session *domain.Session) error {
	const q = `
		INSERT INTO sessions (id, user_id, refresh_token_hash, expires_at, revoked_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := r.pool.Exec(ctx, q, session.ID, session.UserID, session.RefreshTokenHash, session.ExpiresAt, session.RevokedAt, session.CreatedAt)
	if err != nil {
		return apperror.Internal(fmt.Errorf("insert session: %w", err))
	}
	return nil
}

func (r *Repository) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.Session, error) {
	const q = `
		SELECT id, user_id, refresh_token_hash, expires_at, revoked_at, created_at
		FROM sessions
		WHERE refresh_token_hash = $1`
	var s domain.Session
	err := r.pool.QueryRow(ctx, q, tokenHash).Scan(&s.ID, &s.UserID, &s.RefreshTokenHash, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is invalid or expired.")
		}
		return nil, apperror.Internal(fmt.Errorf("query session: %w", err))
	}
	return &s, nil
}

func (r *Repository) RotateSession(ctx context.Context, currentTokenHash string, nextSession *domain.Session, now time.Time) (*domain.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("begin rotate session tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		sessionID string
		userID    string
		expiresAt time.Time
		revokedAt *time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, expires_at, revoked_at
		FROM sessions
		WHERE refresh_token_hash = $1
		FOR UPDATE`, currentTokenHash).Scan(&sessionID, &userID, &expiresAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token is invalid or expired.")
		}
		return nil, apperror.Internal(fmt.Errorf("lock session for rotation: %w", err))
	}

	if revokedAt != nil {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL`, userID, now); err != nil {
			return nil, apperror.Internal(fmt.Errorf("revoke all user sessions on replay: %w", err))
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, apperror.Internal(fmt.Errorf("commit replay revocation: %w", err))
		}
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token reuse detected. All sessions have been revoked; please sign in again.")
	}

	if !now.Before(expiresAt) {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, sessionID, now); err != nil {
			return nil, apperror.Internal(fmt.Errorf("revoke expired session: %w", err))
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, apperror.Internal(fmt.Errorf("commit expired session revocation: %w", err))
		}
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token has expired.")
	}

	tag, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, sessionID, now)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("revoke rotated session: %w", err))
	}
	if tag.RowsAffected() != 1 {
		return nil, apperror.Unauthorized(apperror.CodeInvalidRefreshToken, "Refresh token reuse detected. All sessions have been revoked; please sign in again.")
	}

	nextSession.UserID = userID
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (id, user_id, refresh_token_hash, expires_at, revoked_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		nextSession.ID, nextSession.UserID, nextSession.RefreshTokenHash, nextSession.ExpiresAt, nextSession.RevokedAt, nextSession.CreatedAt,
	); err != nil {
		return nil, apperror.Internal(fmt.Errorf("insert rotated session: %w", err))
	}

	var u domain.User
	err = tx.QueryRow(ctx, `SELECT id, email, password_hash, role, created_at, updated_at FROM users WHERE id = $1`, userID).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeUnauthorized, "User account not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("query user during session rotation: %w", err))
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, apperror.Internal(fmt.Errorf("commit rotate session tx: %w", err))
	}
	return &u, nil
}

func (r *Repository) RevokeSession(ctx context.Context, sessionID string, revokedAt time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, sessionID, revokedAt)
	if err != nil {
		return apperror.Internal(fmt.Errorf("revoke session: %w", err))
	}
	return nil
}

func (r *Repository) RevokeAllUserSessions(ctx context.Context, userID string, revokedAt time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE user_id = $1 AND revoked_at IS NULL`, userID, revokedAt)
	if err != nil {
		return apperror.Internal(fmt.Errorf("revoke all user sessions: %w", err))
	}
	return nil
}

func (r *Repository) CreateAPIKey(ctx context.Context, key *domain.APIKey) error {
	const q = `
		INSERT INTO api_keys (id, user_id, label, key_prefix, key_hash, scopes, revoked_at, last_used_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	_, err := r.pool.Exec(ctx, q, key.ID, key.UserID, key.Label, key.KeyPrefix, key.KeyHash, key.Scopes, key.RevokedAt, key.LastUsedAt, key.CreatedAt)
	if err != nil {
		return apperror.Internal(fmt.Errorf("insert api key: %w", err))
	}
	return nil
}

func (r *Repository) GetAPIKeyByHash(ctx context.Context, keyHash string) (*domain.APIKey, error) {
	const q = `
		SELECT id, user_id, label, key_prefix, key_hash, scopes, revoked_at, last_used_at, created_at
		FROM api_keys
		WHERE key_hash = $1`
	var k domain.APIKey
	err := r.pool.QueryRow(ctx, q, keyHash).Scan(&k.ID, &k.UserID, &k.Label, &k.KeyPrefix, &k.KeyHash, &k.Scopes, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.Unauthorized(apperror.CodeInvalidAPIKey, "API key is invalid or revoked.")
		}
		return nil, apperror.Internal(fmt.Errorf("query api key: %w", err))
	}
	return &k, nil
}

func (r *Repository) ListAPIKeysByUser(ctx context.Context, userID string) ([]domain.APIKey, error) {
	const q = `
		SELECT id, user_id, label, key_prefix, key_hash, scopes, revoked_at, last_used_at, created_at
		FROM api_keys
		WHERE user_id = $1
		ORDER BY created_at DESC`
	rows, err := r.pool.Query(ctx, q, userID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list api keys: %w", err))
	}
	defer rows.Close()

	keys := make([]domain.APIKey, 0)
	for rows.Next() {
		var k domain.APIKey
		if err := rows.Scan(&k.ID, &k.UserID, &k.Label, &k.KeyPrefix, &k.KeyHash, &k.Scopes, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan api key: %w", err))
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (r *Repository) RevokeAPIKey(ctx context.Context, userID, keyID string, revokedAt time.Time) error {
	tag, err := r.pool.Exec(ctx, `UPDATE api_keys SET revoked_at = $3 WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, keyID, userID, revokedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return apperror.NotFound(apperror.CodeInvalidAPIKey, "API key not found.")
		}
		return apperror.Internal(fmt.Errorf("revoke api key: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeInvalidAPIKey, "API key not found or already revoked.")
	}
	return nil
}

func (r *Repository) TouchAPIKeyLastUsed(ctx context.Context, keyID string, usedAt time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = $2 WHERE id = $1`, keyID, usedAt)
	return err
}
