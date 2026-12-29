package service_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/service"
)

func TestRefreshAtomicConcurrencyAndReplayRevocation(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	jwtMgr := auth.NewJWTManager("test-jwt-secret-must-be-32-bytes-long!!", 15*time.Minute)
	authSvc := service.NewAuthService(repo, jwtMgr, 30*24*time.Hour)

	_, initialRefresh, err := authSvc.Register(ctx, domain.RegisterInput{
		Email:    "race@example.com",
		Password: "StrongPassword!2026",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	const workers = 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successes atomic.Int64
	var failures atomic.Int64
	winnerRefreshCh := make(chan string, workers)

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, nextRefresh, rErr := authSvc.Refresh(ctx, initialRefresh)
			if rErr == nil {
				successes.Add(1)
				winnerRefreshCh <- nextRefresh
				return
			}
			appErr := apperror.As(rErr)
			if appErr == nil || appErr.Code != apperror.CodeInvalidRefreshToken {
				t.Errorf("unexpected error on concurrent refresh: %v", rErr)
				return
			}
			failures.Add(1)
		}()
	}

	close(start)
	wg.Wait()
	close(winnerRefreshCh)

	if got := successes.Load(); got != 1 {
		t.Fatalf("expected exactly 1 concurrent refresh to succeed, got %d", got)
	}
	if got := failures.Load(); got != workers-1 {
		t.Fatalf("expected %d concurrent refresh replay rejections, got %d", workers-1, got)
	}

	winnerRefresh := <-winnerRefreshCh
	if _, _, err := authSvc.Refresh(ctx, winnerRefresh); apperror.As(err).Code != apperror.CodeInvalidRefreshToken {
		t.Fatalf("expected winner refresh token to be revoked after concurrent replay detection, got %v", err)
	}
}

func TestRefreshExpiredSessionRejected(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	jwtMgr := auth.NewJWTManager("test-jwt-secret-must-be-32-bytes-long!!", 15*time.Minute)
	authSvc := service.NewAuthService(repo, jwtMgr, 20*time.Millisecond)

	_, rawRefresh, err := authSvc.Register(ctx, domain.RegisterInput{
		Email:    "expired@example.com",
		Password: "StrongPassword!2026",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	time.Sleep(35 * time.Millisecond)

	if _, _, err := authSvc.Refresh(ctx, rawRefresh); apperror.As(err).Code != apperror.CodeInvalidRefreshToken {
		t.Fatalf("expected INVALID_REFRESH_TOKEN for expired session, got %v", err)
	}
}

type failingAuthRepo struct {
	repository.AuthRepository
	err error
}

func (f failingAuthRepo) GetUserByEmail(_ context.Context, _ string) (*domain.User, error) {
	return nil, f.err
}

func (f failingAuthRepo) GetSessionByTokenHash(_ context.Context, _ string) (*domain.Session, error) {
	return nil, f.err
}

func (f failingAuthRepo) GetAPIKeyByHash(_ context.Context, _ string) (*domain.APIKey, error) {
	return nil, f.err
}

func TestAuthPropagatesDBErrorsAndEqualizesUnknownEmailLogin(t *testing.T) {
	ctx := context.Background()
	repo := memory.New("http://localhost:8080")
	jwtMgr := auth.NewJWTManager("test-jwt-secret-must-be-32-bytes-long!!", 15*time.Minute)
	authSvc := service.NewAuthService(repo, jwtMgr, time.Hour)

	// Unknown email must execute Argon2id work (not instant sub-millisecond return) and return 401.
	start := time.Now()
	_, _, err := authSvc.Login(ctx, domain.LoginInput{
		Email:    "nobody@example.com",
		Password: "SomeCandidatePassword!2026",
	})
	elapsed := time.Since(start)
	if appErr := apperror.As(err); appErr == nil || appErr.Code != apperror.CodeInvalidCredentials {
		t.Fatalf("expected INVALID_CREDENTIALS for unknown email, got %v", err)
	}
	if elapsed < 5*time.Millisecond {
		t.Fatalf("expected Argon2id work on unknown email login, returned suspiciously fast in %v", elapsed)
	}

	// Database outage errors must propagate as 500 INTERNAL_ERROR, not be masked as 401 or nil.
	dbDown := apperror.Internal(errors.New("postgres unavailable"))
	brokenSvc := service.NewAuthService(failingAuthRepo{AuthRepository: repo, err: dbDown}, jwtMgr, time.Hour)

	if _, _, err := brokenSvc.Login(ctx, domain.LoginInput{
		Email:    "alice@example.com",
		Password: "StrongPassword!2026",
	}); apperror.As(err).Code != apperror.CodeInternalError {
		t.Fatalf("expected INTERNAL_ERROR on Login DB outage, got %v", err)
	}

	if err := brokenSvc.Logout(ctx, "some-refresh-token"); apperror.As(err).Code != apperror.CodeInternalError {
		t.Fatalf("expected INTERNAL_ERROR on Logout DB outage, got %v", err)
	}

	if _, err := brokenSvc.AuthenticateBearer(ctx, auth.APIKeyPrefix+"abcdefghijklmnopqrstuvwxyz123456"); apperror.As(err).Code != apperror.CodeInternalError {
		t.Fatalf("expected INTERNAL_ERROR on API key DB outage, got %v", err)
	}
}

type touchCountingAuthRepo struct {
	repository.AuthRepository
	touches atomic.Int64
}

func (r *touchCountingAuthRepo) TouchAPIKeyLastUsed(ctx context.Context, keyID string, usedAt time.Time) error {
	r.touches.Add(1)
	return r.AuthRepository.TouchAPIKeyLastUsed(ctx, keyID, usedAt)
}

func TestAuthenticateBearerCoalescesAPIKeyLastUsedTouches(t *testing.T) {
	ctx := context.Background()
	baseRepo := memory.New("http://localhost:8080")
	wrapped := &touchCountingAuthRepo{AuthRepository: baseRepo}
	jwtMgr := auth.NewJWTManager("test-jwt-secret-must-be-32-bytes-long!!", 15*time.Minute)
	authSvc := service.NewAuthService(wrapped, jwtMgr, time.Hour).WithAPIKeyTouchInterval(time.Minute)

	reg, _, err := authSvc.Register(ctx, domain.RegisterInput{
		Email:    "apikey-debounce@example.com",
		Password: "StrongPassword!2026",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	createdKey, err := authSvc.CreateAPIKey(ctx, reg.User.ID, domain.CreateAPIKeyInput{
		Label:  "Load Generator",
		Scopes: []string{domain.ScopeLinksRead},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	const calls = 50
	var wg sync.WaitGroup
	wg.Add(calls)
	for i := 0; i < calls; i++ {
		go func() {
			defer wg.Done()
			if _, err := authSvc.AuthenticateBearer(ctx, createdKey.Token); err != nil {
				t.Errorf("AuthenticateBearer: %v", err)
			}
		}()
	}
	wg.Wait()

	closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := authSvc.Close(closeCtx); err != nil {
		t.Fatalf("authSvc.Close: %v", err)
	}

	if got := wrapped.touches.Load(); got != 1 {
		t.Fatalf("expected %d concurrent API key auths to coalesce into 1 last_used_at write, got %d", calls, got)
	}
}
