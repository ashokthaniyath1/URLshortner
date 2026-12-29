package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.scanFn != nil {
		return r.scanFn(dest...)
	}
	return pgx.ErrNoRows
}

type fakeTx struct {
	pgx.Tx
	queries     []string
	execs       []string
	queryRowFn  func(sql string, args ...any) pgx.Row
	execFn      func(sql string, args ...any) (pgconn.CommandTag, error)
	commitErr   error
	committed   bool
	rolledBack  bool
	rollbackCnt int
}

func (t *fakeTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	t.queries = append(t.queries, sql)
	if t.queryRowFn != nil {
		return t.queryRowFn(sql, args...)
	}
	return fakeRow{}
}

func (t *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	t.execs = append(t.execs, sql)
	if t.execFn != nil {
		return t.execFn(sql, args...)
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (t *fakeTx) Commit(_ context.Context) error {
	if t.commitErr != nil {
		return t.commitErr
	}
	t.committed = true
	return nil
}

func (t *fakeTx) Rollback(_ context.Context) error {
	if !t.committed {
		t.rolledBack = true
	}
	t.rollbackCnt++
	return nil
}

type fakePool struct {
	beginTx    *fakeTx
	beginErr   error
	queryRowFn func(sql string, args ...any) pgx.Row
	execFn     func(sql string, args ...any) (pgconn.CommandTag, error)
}

func (p *fakePool) Ping(_ context.Context) error { return nil }
func (p *fakePool) Begin(_ context.Context) (pgx.Tx, error) {
	if p.beginErr != nil {
		return nil, p.beginErr
	}
	return p.beginTx, nil
}
func (p *fakePool) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if p.execFn != nil {
		return p.execFn(sql, args...)
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}
func (p *fakePool) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}
func (p *fakePool) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if p.queryRowFn != nil {
		return p.queryRowFn(sql, args...)
	}
	return fakeRow{}
}

func scanEntitlementsRow(ent domain.PlanEntitlements) pgx.Row {
	return fakeRow{scanFn: func(dest ...any) error {
		*(dest[0].(*string)) = ent.PlanTier
		*(dest[1].(*string)) = ent.Status
		*(dest[2].(*int)) = ent.MonthlyLinksLimit
		*(dest[3].(*int)) = ent.MonthlyCustomBackhalvesLimit
		*(dest[4].(*int)) = ent.MonthlyQRCodesLimit
		*(dest[5].(*int)) = ent.MaxCustomDomains
		*(dest[6].(*int)) = ent.AnalyticsRetentionDays
		return nil
	}}
}

func scanUsageRow(links, custom, qr int) pgx.Row {
	return fakeRow{scanFn: func(dest ...any) error {
		*(dest[0].(*int)) = links
		*(dest[1].(*int)) = custom
		*(dest[2].(*int)) = qr
		return nil
	}}
}

func TestGetEntitlementsAndUsage_DistinguishesMissingSubscriptionAndDBErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("missing subscription fails closed with SUBSCRIPTION_NOT_FOUND", func(t *testing.T) {
		pool := &fakePool{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
				}
				t.Fatalf("should not query usage_counters after missing subscription: %s", sql)
				return fakeRow{}
			},
		}
		repo := newWithPool(pool, "https://relay.link")
		_, _, err := repo.GetEntitlementsAndUsage(ctx, "org-missing", "2026-12")
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeSubscriptionNotFound || appErr.HTTPStatus != 402 {
			t.Fatalf("expected 402 SUBSCRIPTION_NOT_FOUND, got %v", err)
		}
	})

	t.Run("subscription DB error fails closed with INTERNAL_ERROR", func(t *testing.T) {
		dbErr := errors.New("dial tcp: connection refused")
		pool := &fakePool{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return fakeRow{scanFn: func(...any) error { return dbErr }}
				}
				return fakeRow{}
			},
		}
		repo := newWithPool(pool, "https://relay.link")
		_, _, err := repo.GetEntitlementsAndUsage(ctx, "org-1", "2026-12")
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeInternalError || !errors.Is(err, dbErr) {
			t.Fatalf("expected 500 INTERNAL_ERROR wrapping dbErr, got %v", err)
		}
	})

	t.Run("missing usage row for fresh month returns valid entitlements and zero usage", func(t *testing.T) {
		wantEnt := domain.DefaultFreeEntitlements()
		pool := &fakePool{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(wantEnt)
				}
				if strings.Contains(sql, "FROM usage_counters") {
					return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
				}
				return fakeRow{}
			},
		}
		repo := newWithPool(pool, "https://relay.link")
		ent, usage, err := repo.GetEntitlementsAndUsage(ctx, "org-1", "2026-12")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ent != wantEnt {
			t.Fatalf("entitlements mismatch: got %+v want %+v", ent, wantEnt)
		}
		if usage.LinksCreated != 0 || usage.CustomBackhalvesUsed != 0 || usage.QRCodesCreated != 0 {
			t.Fatalf("expected zero usage, got %+v", usage)
		}
	})

	t.Run("usage query DB error fails closed instead of returning zero usage", func(t *testing.T) {
		dbErr := errors.New("statement timeout")
		pool := &fakePool{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				}
				if strings.Contains(sql, "FROM usage_counters") {
					return fakeRow{scanFn: func(...any) error { return dbErr }}
				}
				return fakeRow{}
			},
		}
		repo := newWithPool(pool, "https://relay.link")
		_, _, err := repo.GetEntitlementsAndUsage(ctx, "org-1", "2026-12")
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeInternalError || !errors.Is(err, dbErr) {
			t.Fatalf("expected 500 INTERNAL_ERROR wrapping dbErr, got %v", err)
		}
	})
}

func TestIncrementUsage_PropagatesDatabaseErrors(t *testing.T) {
	dbErr := errors.New("deadlock detected")
	pool := &fakePool{
		execFn: func(string, ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, dbErr
		},
	}
	repo := newWithPool(pool, "https://relay.link")
	err := repo.IncrementUsage(context.Background(), "org-1", "2026-12", 1, 0, 0)
	appErr := apperror.As(err)
	if appErr == nil || appErr.Code != apperror.CodeInternalError || !errors.Is(err, dbErr) {
		t.Fatalf("expected 500 INTERNAL_ERROR wrapping dbErr, got %v", err)
	}
}

func TestCreateWithQuota_SingleTransactionLockingAndRollbacks(t *testing.T) {
	ctx := context.Background()
	wsID := "ws-1"
	now := time.Now().UTC()
	newLink := func() *domain.Link {
		return &domain.Link{
			ID:             "lnk-1",
			ShortCode:      "launch27",
			DestinationURL: "https://example.com/launch",
			WorkspaceID:    &wsID,
			IsActive:       true,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
	}
	charge := &domain.LinkQuotaCharge{
		OrgID:           "org-1",
		PeriodYM:        "2026-12",
		LinksDelta:      1,
		CustomSlugDelta: 1,
	}

	t.Run("commits subscription FOR SHARE, usage FOR UPDATE, conditional update, link insert, and tags in one tx", func(t *testing.T) {
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				switch {
				case strings.Contains(sql, "FROM subscriptions"):
					if !strings.Contains(sql, "FOR SHARE") {
						t.Errorf("expected FOR SHARE lock on subscriptions query: %s", sql)
					}
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				case strings.Contains(sql, "FROM usage_counters"):
					if !strings.Contains(sql, "FOR UPDATE") {
						t.Errorf("expected FOR UPDATE lock on usage_counters query: %s", sql)
					}
					return scanUsageRow(10, 1, 0)
				case strings.Contains(sql, "INSERT INTO tags"):
					return fakeRow{scanFn: func(dest ...any) error {
						*(dest[0].(*string)) = "tag-1"
						return nil
					}}
				default:
					return fakeRow{}
				}
			},
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		link := newLink()
		tags, err := repo.CreateWithQuota(ctx, link, charge, []string{"launch"})
		if err != nil {
			t.Fatalf("CreateWithQuota failed: %v", err)
		}
		if !tx.committed || tx.rolledBack {
			t.Fatalf("expected committed=true rolledBack=false, got committed=%v rolledBack=%v", tx.committed, tx.rolledBack)
		}
		if len(tags) != 1 || tags[0] != "launch" || link.ShortURL != "https://relay.link/launch27" {
			t.Fatalf("unexpected tags/shortURL: tags=%v shortURL=%q", tags, link.ShortURL)
		}
	})

	t.Run("duplicate short_code rolls back quota update inside the same transaction", func(t *testing.T) {
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				}
				return scanUsageRow(1, 0, 0)
			},
			execFn: func(sql string, _ ...any) (pgconn.CommandTag, error) {
				if strings.Contains(sql, "INSERT INTO links") {
					return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505"}
				}
				return pgconn.NewCommandTag("UPDATE 1"), nil
			},
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		_, err := repo.CreateWithQuota(ctx, newLink(), charge, nil)
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeKeywordAlreadyExists || appErr.HTTPStatus != 409 {
			t.Fatalf("expected 409 KEYWORD_ALREADY_EXISTS, got %v", err)
		}
		if tx.committed || !tx.rolledBack {
			t.Fatalf("expected full transaction rollback on duplicate slug, got committed=%v rolledBack=%v", tx.committed, tx.rolledBack)
		}
	})

	t.Run("tag failure rolls back both link insert and quota consumption", func(t *testing.T) {
		tagErr := errors.New("disk full on tags table")
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				switch {
				case strings.Contains(sql, "FROM subscriptions"):
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				case strings.Contains(sql, "FROM usage_counters"):
					return scanUsageRow(1, 0, 0)
				case strings.Contains(sql, "INSERT INTO tags"):
					return fakeRow{scanFn: func(...any) error { return tagErr }}
				default:
					return fakeRow{}
				}
			},
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		_, err := repo.CreateWithQuota(ctx, newLink(), charge, []string{"launch"})
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeInternalError || !errors.Is(err, tagErr) {
			t.Fatalf("expected 500 INTERNAL_ERROR wrapping tagErr, got %v", err)
		}
		if tx.committed || !tx.rolledBack {
			t.Fatalf("expected full rollback on tag failure, got committed=%v rolledBack=%v", tx.committed, tx.rolledBack)
		}
	})

	t.Run("quota exhaustion rolls back before INSERT INTO links is attempted", func(t *testing.T) {
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				}
				return scanUsageRow(50, 0, 0)
			},
			execFn: func(sql string, _ ...any) (pgconn.CommandTag, error) {
				if strings.Contains(sql, "INSERT INTO links") {
					t.Fatalf("INSERT INTO links must not run when quota is exhausted")
				}
				return pgconn.NewCommandTag("INSERT 0 0"), nil
			},
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		_, err := repo.CreateWithQuota(ctx, newLink(), charge, nil)
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeQuotaExceeded || appErr.HTTPStatus != 402 {
			t.Fatalf("expected 402 QUOTA_EXCEEDED, got %v", err)
		}
		if tx.committed || !tx.rolledBack {
			t.Fatalf("expected rollback on quota exhaustion, got committed=%v rolledBack=%v", tx.committed, tx.rolledBack)
		}
	})

	t.Run("conditional UPDATE affecting 0 rows fails closed with QUOTA_EXCEEDED and rolls back", func(t *testing.T) {
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				}
				return scanUsageRow(1, 0, 0)
			},
			execFn: func(sql string, _ ...any) (pgconn.CommandTag, error) {
				if strings.Contains(sql, "UPDATE usage_counters") {
					return pgconn.NewCommandTag("UPDATE 0"), nil
				}
				if strings.Contains(sql, "INSERT INTO links") {
					t.Fatalf("INSERT INTO links must not run when conditional usage update affected 0 rows")
				}
				return pgconn.NewCommandTag("INSERT 0 0"), nil
			},
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		_, err := repo.CreateWithQuota(ctx, newLink(), charge, nil)
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeQuotaExceeded {
			t.Fatalf("expected QUOTA_EXCEEDED on 0 affected rows, got %v", err)
		}
		if tx.committed || !tx.rolledBack {
			t.Fatalf("expected rollback, got committed=%v rolledBack=%v", tx.committed, tx.rolledBack)
		}
	})

	t.Run("subscription edge cases fail closed before link insertion", func(t *testing.T) {
		cases := []struct {
			name     string
			row      pgx.Row
			wantCode string
		}{
			{
				name:     "missing subscription",
				row:      fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }},
				wantCode: apperror.CodeSubscriptionNotFound,
			},
			{
				name:     "subscription DB error",
				row:      fakeRow{scanFn: func(...any) error { return errors.New("connection lost") }},
				wantCode: apperror.CodeInternalError,
			},
			{
				name: "canceled subscription",
				row: scanEntitlementsRow(domain.PlanEntitlements{
					PlanTier: domain.PlanFree, Status: "canceled",
					MonthlyLinksLimit: 50, MonthlyCustomBackhalvesLimit: 3, MonthlyQRCodesLimit: 2,
				}),
				wantCode: apperror.CodeSubscriptionInactive,
			},
			{
				name: "zero link limit denies instead of treating as unlimited",
				row: scanEntitlementsRow(domain.PlanEntitlements{
					PlanTier: domain.PlanFree, Status: domain.SubscriptionStatusActive,
					MonthlyLinksLimit: 0, MonthlyCustomBackhalvesLimit: 3, MonthlyQRCodesLimit: 2,
				}),
				wantCode: apperror.CodeQuotaExceeded,
			},
			{
				name: "negative corrupted limit fails closed",
				row: scanEntitlementsRow(domain.PlanEntitlements{
					PlanTier: domain.PlanFree, Status: domain.SubscriptionStatusActive,
					MonthlyLinksLimit: -1, MonthlyCustomBackhalvesLimit: 3, MonthlyQRCodesLimit: 2,
				}),
				wantCode: apperror.CodeInternalError,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tx := &fakeTx{
					queryRowFn: func(sql string, _ ...any) pgx.Row {
						if strings.Contains(sql, "FROM subscriptions") {
							return tc.row
						}
						return scanUsageRow(0, 0, 0)
					},
					execFn: func(sql string, _ ...any) (pgconn.CommandTag, error) {
						if strings.Contains(sql, "INSERT INTO links") {
							t.Fatalf("INSERT INTO links must not execute for %s", tc.name)
						}
						return pgconn.NewCommandTag("INSERT 0 0"), nil
					},
				}
				repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
				_, err := repo.CreateWithQuota(ctx, newLink(), charge, nil)
				appErr := apperror.As(err)
				if appErr == nil || appErr.Code != tc.wantCode {
					t.Fatalf("%s: expected %s, got %v", tc.name, tc.wantCode, err)
				}
				if tx.committed || !tx.rolledBack {
					t.Fatalf("%s: expected rollback, got committed=%v rolledBack=%v", tc.name, tx.committed, tx.rolledBack)
				}
			})
		}
	})

	t.Run("commit failure returns INTERNAL_ERROR", func(t *testing.T) {
		commitErr := errors.New("serialization failure on commit")
		tx := &fakeTx{
			queryRowFn: func(sql string, _ ...any) pgx.Row {
				if strings.Contains(sql, "FROM subscriptions") {
					return scanEntitlementsRow(domain.DefaultFreeEntitlements())
				}
				return scanUsageRow(0, 0, 0)
			},
			commitErr: commitErr,
		}
		repo := newWithPool(&fakePool{beginTx: tx}, "https://relay.link")
		_, err := repo.CreateWithQuota(ctx, newLink(), charge, nil)
		appErr := apperror.As(err)
		if appErr == nil || appErr.Code != apperror.CodeInternalError || !errors.Is(err, commitErr) {
			t.Fatalf("expected 500 INTERNAL_ERROR wrapping commitErr, got %v", err)
		}
	})
}
