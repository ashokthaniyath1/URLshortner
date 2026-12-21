package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) CreateOrganizationWithWorkspace(ctx context.Context, org *domain.Organization, ws *domain.Workspace, userID string, ent domain.PlanEntitlements) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return apperror.Internal(fmt.Errorf("begin org tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO organizations (id, slug, name, plan_tier, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		org.ID, org.Slug, org.Name, org.PlanTier, org.CreatedAt, org.UpdatedAt,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert organization: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO org_memberships (org_id, user_id, role, created_at)
		VALUES ($1, $2, $3, $4)`,
		org.ID, userID, domain.OrgRoleOwner, org.CreatedAt,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert org membership: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspaces (id, org_id, slug, name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		ws.ID, ws.OrgID, ws.Slug, ws.Name, ws.CreatedAt, ws.UpdatedAt,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert workspace: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_memberships (workspace_id, user_id, role)
		VALUES ($1, $2, $3)`,
		ws.ID, userID, domain.WorkspaceRoleAdmin,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert workspace membership: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO subscriptions (
			id, org_id, plan_tier, status,
			monthly_links_limit, monthly_custom_backhalves_limit,
			monthly_qr_codes_limit, max_custom_domains, analytics_retention_days, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())`,
		uuid.NewString(), org.ID, ent.PlanTier, ent.Status,
		ent.MonthlyLinksLimit, ent.MonthlyCustomBackhalvesLimit,
		ent.MonthlyQRCodesLimit, ent.MaxCustomDomains, ent.AnalyticsRetentionDays,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert subscription: %w", err))
	}
	return tx.Commit(ctx)
}

func (r *Repository) ListWorkspacesByUser(ctx context.Context, userID, periodYM string) ([]domain.WorkspaceSummary, error) {
	const q = `
		SELECT
			w.id, w.org_id, w.slug, w.name, w.created_at, w.updated_at,
			o.id, o.slug, o.name, o.plan_tier, o.created_at, o.updated_at,
			wm.role,
			COALESCE(s.plan_tier, 'free'), COALESCE(s.status, 'active'),
			COALESCE(s.monthly_links_limit, 50), COALESCE(s.monthly_custom_backhalves_limit, 3),
			COALESCE(s.monthly_qr_codes_limit, 2), COALESCE(s.max_custom_domains, 1),
			COALESCE(s.analytics_retention_days, 30),
			COALESCE(u.links_created, 0), COALESCE(u.custom_backhalves_used, 0), COALESCE(u.qr_codes_created, 0)
		FROM workspace_memberships wm
		JOIN workspaces w ON w.id = wm.workspace_id
		JOIN organizations o ON o.id = w.org_id
		LEFT JOIN subscriptions s ON s.org_id = o.id
		LEFT JOIN usage_counters u ON u.org_id = o.id AND u.period_ym = $2
		WHERE wm.user_id = $1
		ORDER BY w.created_at ASC`

	rows, err := r.pool.Query(ctx, q, userID, periodYM)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list workspaces: %w", err))
	}
	defer rows.Close()

	out := make([]domain.WorkspaceSummary, 0)
	for rows.Next() {
		var s domain.WorkspaceSummary
		if err := rows.Scan(
			&s.Workspace.ID, &s.Workspace.OrgID, &s.Workspace.Slug, &s.Workspace.Name, &s.Workspace.CreatedAt, &s.Workspace.UpdatedAt,
			&s.Organization.ID, &s.Organization.Slug, &s.Organization.Name, &s.Organization.PlanTier, &s.Organization.CreatedAt, &s.Organization.UpdatedAt,
			&s.Role,
			&s.Entitlements.PlanTier, &s.Entitlements.Status,
			&s.Entitlements.MonthlyLinksLimit, &s.Entitlements.MonthlyCustomBackhalvesLimit,
			&s.Entitlements.MonthlyQRCodesLimit, &s.Entitlements.MaxCustomDomains,
			&s.Entitlements.AnalyticsRetentionDays,
			&s.Usage.LinksCreated, &s.Usage.CustomBackhalvesUsed, &s.Usage.QRCodesCreated,
		); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan workspace summary: %w", err))
		}
		s.Usage.OrgID = s.Organization.ID
		s.Usage.PeriodYM = periodYM
		out = append(out, s)
	}
	return out, nil
}

func (r *Repository) GetWorkspaceForUser(ctx context.Context, userID, workspaceID string) (*domain.WorkspaceSummary, error) {
	periodYM := time.Now().UTC().Format("2006-01")
	const q = `
		SELECT
			w.id, w.org_id, w.slug, w.name, w.created_at, w.updated_at,
			o.id, o.slug, o.name, o.plan_tier, o.created_at, o.updated_at,
			wm.role,
			COALESCE(s.plan_tier, 'free'), COALESCE(s.status, 'active'),
			COALESCE(s.monthly_links_limit, 50), COALESCE(s.monthly_custom_backhalves_limit, 3),
			COALESCE(s.monthly_qr_codes_limit, 2), COALESCE(s.max_custom_domains, 1),
			COALESCE(s.analytics_retention_days, 30),
			COALESCE(u.links_created, 0), COALESCE(u.custom_backhalves_used, 0), COALESCE(u.qr_codes_created, 0)
		FROM workspace_memberships wm
		JOIN workspaces w ON w.id = wm.workspace_id
		JOIN organizations o ON o.id = w.org_id
		LEFT JOIN subscriptions s ON s.org_id = o.id
		LEFT JOIN usage_counters u ON u.org_id = o.id AND u.period_ym = $3
		WHERE wm.user_id = $1 AND w.id = $2`

	var s domain.WorkspaceSummary
	err := r.pool.QueryRow(ctx, q, userID, workspaceID, periodYM).Scan(
		&s.Workspace.ID, &s.Workspace.OrgID, &s.Workspace.Slug, &s.Workspace.Name, &s.Workspace.CreatedAt, &s.Workspace.UpdatedAt,
		&s.Organization.ID, &s.Organization.Slug, &s.Organization.Name, &s.Organization.PlanTier, &s.Organization.CreatedAt, &s.Organization.UpdatedAt,
		&s.Role,
		&s.Entitlements.PlanTier, &s.Entitlements.Status,
		&s.Entitlements.MonthlyLinksLimit, &s.Entitlements.MonthlyCustomBackhalvesLimit,
		&s.Entitlements.MonthlyQRCodesLimit, &s.Entitlements.MaxCustomDomains,
		&s.Entitlements.AnalyticsRetentionDays,
		&s.Usage.LinksCreated, &s.Usage.CustomBackhalvesUsed, &s.Usage.QRCodesCreated,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("get workspace: %w", err))
	}
	s.Usage.OrgID = s.Organization.ID
	s.Usage.PeriodYM = periodYM
	return &s, nil
}

func (r *Repository) CreateWorkspace(ctx context.Context, ws *domain.Workspace, userID string) error {
	var role string
	err := r.pool.QueryRow(ctx, `SELECT role FROM org_memberships WHERE org_id = $1 AND user_id = $2`, ws.OrgID, userID).Scan(&role)
	if err != nil || (role != domain.OrgRoleOwner && role != domain.OrgRoleAdmin) {
		return apperror.Forbidden(apperror.CodeForbidden, "Only organization owners or admins can create workspaces.")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return apperror.Internal(fmt.Errorf("begin workspace tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO workspaces (id, org_id, slug, name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		ws.ID, ws.OrgID, ws.Slug, ws.Name, ws.CreatedAt, ws.UpdatedAt,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert workspace: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_memberships (workspace_id, user_id, role)
		VALUES ($1, $2, $3)`,
		ws.ID, userID, domain.WorkspaceRoleAdmin,
	); err != nil {
		return apperror.Internal(fmt.Errorf("insert workspace member: %w", err))
	}
	return tx.Commit(ctx)
}

func (r *Repository) GetEntitlementsAndUsage(ctx context.Context, orgID, periodYM string) (domain.PlanEntitlements, domain.UsageCounter, error) {
	ent := domain.DefaultFreeEntitlements()
	u := domain.UsageCounter{OrgID: orgID, PeriodYM: periodYM}

	_ = r.pool.QueryRow(ctx, `
		SELECT plan_tier, status, monthly_links_limit, monthly_custom_backhalves_limit,
		       monthly_qr_codes_limit, max_custom_domains, analytics_retention_days
		FROM subscriptions WHERE org_id = $1`, orgID).Scan(
		&ent.PlanTier, &ent.Status, &ent.MonthlyLinksLimit, &ent.MonthlyCustomBackhalvesLimit,
		&ent.MonthlyQRCodesLimit, &ent.MaxCustomDomains, &ent.AnalyticsRetentionDays,
	)
	_ = r.pool.QueryRow(ctx, `
		SELECT links_created, custom_backhalves_used, qr_codes_created
		FROM usage_counters WHERE org_id = $1 AND period_ym = $2`, orgID, periodYM).Scan(
		&u.LinksCreated, &u.CustomBackhalvesUsed, &u.QRCodesCreated,
	)
	return ent, u, nil
}

func (r *Repository) IncrementUsage(ctx context.Context, orgID, periodYM string, linksDelta, customSlugDelta, qrDelta int) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO usage_counters (org_id, period_ym, links_created, custom_backhalves_used, qr_codes_created)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id, period_ym) DO UPDATE SET
			links_created = usage_counters.links_created + EXCLUDED.links_created,
			custom_backhalves_used = usage_counters.custom_backhalves_used + EXCLUDED.custom_backhalves_used,
			qr_codes_created = usage_counters.qr_codes_created + EXCLUDED.qr_codes_created`,
		orgID, periodYM, linksDelta, customSlugDelta, qrDelta,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("increment usage: %w", err))
	}
	return nil
}

func (r *Repository) CreateCustomDomain(ctx context.Context, d *domain.CustomDomain) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO custom_domains (
			id, org_id, workspace_id, hostname, verification_token,
			dns_status, tls_status, root_redirect_url, not_found_redirect_url, verified_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		d.ID, d.OrgID, d.WorkspaceID, d.Hostname, d.VerificationToken,
		d.DNSStatus, d.TLSStatus, d.RootRedirectURL, d.NotFoundRedirectURL, d.VerifiedAt, d.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return apperror.Conflict(apperror.CodeDomainAlreadyExists, "Custom domain is already registered.", "hostname")
		}
		return apperror.Internal(fmt.Errorf("insert custom domain: %w", err))
	}
	return nil
}

func (r *Repository) GetCustomDomainByID(ctx context.Context, id string) (*domain.CustomDomain, error) {
	return r.scanCustomDomain(ctx, `
		SELECT id, org_id, workspace_id, hostname, verification_token,
		       dns_status, tls_status, root_redirect_url, not_found_redirect_url, verified_at, created_at
		FROM custom_domains WHERE id = $1`, id)
}

func (r *Repository) GetCustomDomainByHostname(ctx context.Context, hostname string) (*domain.CustomDomain, error) {
	return r.scanCustomDomain(ctx, `
		SELECT id, org_id, workspace_id, hostname, verification_token,
		       dns_status, tls_status, root_redirect_url, not_found_redirect_url, verified_at, created_at
		FROM custom_domains WHERE hostname = $1`, strings.ToLower(strings.TrimSpace(hostname)))
}

func (r *Repository) scanCustomDomain(ctx context.Context, q string, arg any) (*domain.CustomDomain, error) {
	var d domain.CustomDomain
	err := r.pool.QueryRow(ctx, q, arg).Scan(
		&d.ID, &d.OrgID, &d.WorkspaceID, &d.Hostname, &d.VerificationToken,
		&d.DNSStatus, &d.TLSStatus, &d.RootRedirectURL, &d.NotFoundRedirectURL, &d.VerifiedAt, &d.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("query custom domain: %w", err))
	}
	return &d, nil
}

func (r *Repository) ListCustomDomainsByWorkspace(ctx context.Context, workspaceID string) ([]domain.CustomDomain, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, org_id, workspace_id, hostname, verification_token,
		       dns_status, tls_status, root_redirect_url, not_found_redirect_url, verified_at, created_at
		FROM custom_domains WHERE workspace_id = $1 ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list custom domains: %w", err))
	}
	defer rows.Close()
	out := make([]domain.CustomDomain, 0)
	for rows.Next() {
		var d domain.CustomDomain
		if err := rows.Scan(
			&d.ID, &d.OrgID, &d.WorkspaceID, &d.Hostname, &d.VerificationToken,
			&d.DNSStatus, &d.TLSStatus, &d.RootRedirectURL, &d.NotFoundRedirectURL, &d.VerifiedAt, &d.CreatedAt,
		); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan custom domain: %w", err))
		}
		out = append(out, d)
	}
	return out, nil
}

func (r *Repository) UpdateCustomDomainStatus(ctx context.Context, id, dnsStatus, tlsStatus string, verifiedAt *time.Time) (*domain.CustomDomain, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE custom_domains SET dns_status = $2, tls_status = $3, verified_at = $4 WHERE id = $1`,
		id, dnsStatus, tlsStatus, verifiedAt,
	)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("update custom domain status: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	return r.GetCustomDomainByID(ctx, id)
}

func (r *Repository) DeleteCustomDomain(ctx context.Context, workspaceID, domainID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM custom_domains WHERE id = $1 AND workspace_id = $2`, domainID, workspaceID)
	if err != nil {
		return apperror.Internal(fmt.Errorf("delete custom domain: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	return nil
}

func (r *Repository) CreateTag(ctx context.Context, tag *domain.Tag) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO tags (id, workspace_id, name, color, created_at) VALUES ($1, $2, $3, $4, $5)`,
		tag.ID, tag.WorkspaceID, tag.Name, tag.Color, tag.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return apperror.Conflict(apperror.CodeInvalidTag, "Tag already exists in this workspace.", "name")
		}
		return apperror.Internal(fmt.Errorf("insert tag: %w", err))
	}
	return nil
}

func (r *Repository) ListTagsByWorkspace(ctx context.Context, workspaceID string) ([]domain.Tag, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, name, color, created_at
		FROM tags WHERE workspace_id = $1 ORDER BY name ASC`, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list tags: %w", err))
	}
	defer rows.Close()
	out := make([]domain.Tag, 0)
	for rows.Next() {
		var tg domain.Tag
		if err := rows.Scan(&tg.ID, &tg.WorkspaceID, &tg.Name, &tg.Color, &tg.CreatedAt); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan tag: %w", err))
		}
		out = append(out, tg)
	}
	return out, nil
}

func (r *Repository) DeleteTag(ctx context.Context, workspaceID, tagID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM tags WHERE id = $1 AND workspace_id = $2`, tagID, workspaceID)
	if err != nil {
		return apperror.Internal(fmt.Errorf("delete tag: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeTagNotFound, "Tag not found.")
	}
	return nil
}

func (r *Repository) SetLinkTags(ctx context.Context, workspaceID, linkID string, tagNames []string) ([]string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("begin link tags tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM link_tags WHERE link_id = $1`, linkID); err != nil {
		return nil, apperror.Internal(fmt.Errorf("clear link tags: %w", err))
	}

	clean := make([]string, 0, len(tagNames))
	seen := make(map[string]struct{}, len(tagNames))
	for _, raw := range tagNames {
		name := strings.TrimSpace(raw)
		if name == "" || workspaceID == "" {
			continue
		}
		lower := strings.ToLower(name)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}

		var tagID string
		err := tx.QueryRow(ctx, `
			INSERT INTO tags (id, workspace_id, name, color)
			VALUES ($1, $2, $3, '#111111')
			ON CONFLICT (workspace_id, name) DO UPDATE SET name = EXCLUDED.name
			RETURNING id`, uuid.NewString(), workspaceID, name).Scan(&tagID)
		if err != nil {
			return nil, apperror.Internal(fmt.Errorf("upsert tag: %w", err))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO link_tags (link_id, tag_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, linkID, tagID); err != nil {
			return nil, apperror.Internal(fmt.Errorf("attach link tag: %w", err))
		}
		clean = append(clean, name)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, apperror.Internal(fmt.Errorf("commit link tags: %w", err))
	}
	return clean, nil
}

func (r *Repository) GetLinkTags(ctx context.Context, linkID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.name FROM tags t
		JOIN link_tags lt ON lt.tag_id = t.id
		WHERE lt.link_id = $1 ORDER BY t.name ASC`, linkID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("get link tags: %w", err))
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan link tag: %w", err))
		}
		out = append(out, name)
	}
	return out, nil
}
