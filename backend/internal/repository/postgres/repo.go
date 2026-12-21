package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

// Repository implements LinkRepository and AnalyticsRepository backed by PostgreSQL (pgxpool).
type Repository struct {
	pool         *pgxpool.Pool
	baseShortURL string
}

// New constructs a PostgreSQL Repository.
func New(pool *pgxpool.Pool, baseShortURL string) *Repository {
	return &Repository{
		pool:         pool,
		baseShortURL: strings.TrimRight(baseShortURL, "/"),
	}
}

func (r *Repository) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func (r *Repository) formatShortURL(domainHost, shortCode string) string {
	if h := strings.ToLower(strings.TrimSpace(domainHost)); h != "" {
		return "https://" + h + "/" + shortCode
	}
	return r.baseShortURL + "/" + shortCode
}

func (r *Repository) Create(ctx context.Context, link *domain.Link) error {
	const q = `
		INSERT INTO links (
			id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
			utm_source, utm_medium, utm_campaign, utm_term,
			is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12,
			$13, $14, $15, $16, $17, $18, $19
		)`
	_, err := r.pool.Exec(ctx, q,
		link.ID, link.ShortCode, link.DestinationURL, link.OwnerID, link.WorkspaceID, link.DomainID, link.DomainHost, link.Title,
		link.UTM.UTMSource, link.UTM.UTMMedium, link.UTM.UTMCampaign, link.UTM.UTMTerm,
		link.IsActive, link.IsArchived, link.ArchivedAt, link.ExpiresAt, link.ClickCount, link.CreatedAt, link.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return apperror.Conflict(apperror.CodeKeywordAlreadyExists, "Short code is already in use.", "custom_slug")
		}
		return apperror.Internal(fmt.Errorf("insert link: %w", err))
	}
	link.ShortURL = r.formatShortURL(link.DomainHost, link.ShortCode)
	return nil
}

func (r *Repository) GetByID(ctx context.Context, id string) (*domain.Link, error) {
	const q = `
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links
		WHERE id = $1`
	l, err := r.scanSingleLink(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if tags, tErr := r.GetLinkTags(ctx, l.ID); tErr == nil && len(tags) > 0 {
		l.Tags = tags
	}
	return l, nil
}

func (r *Repository) GetByShortCode(ctx context.Context, shortCode string) (*domain.Link, error) {
	return r.GetByHostAndShortCode(ctx, "", shortCode)
}

func (r *Repository) GetByHostAndShortCode(ctx context.Context, domainHost, shortCode string) (*domain.Link, error) {
	host := strings.ToLower(strings.TrimSpace(domainHost))
	if host != "" {
		const qHost = `
			SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
			       utm_source, utm_medium, utm_campaign, utm_term,
			       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
			FROM links
			WHERE domain_host = $1 AND short_code = $2`
		l, err := r.scanSingleLink(ctx, qHost, host, shortCode)
		if err == nil {
			return l, nil
		}
		var appErr *apperror.AppError
		if !errors.As(err, &appErr) || appErr.Code != apperror.CodeLinkNotFound {
			return nil, err
		}
	}
	const qDefault = `
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links
		WHERE domain_host = '' AND short_code = $1`
	return r.scanSingleLink(ctx, qDefault, shortCode)
}

func (r *Repository) scanSingleLink(ctx context.Context, query string, args ...any) (*domain.Link, error) {
	var l domain.Link
	err := r.pool.QueryRow(ctx, query, args...).Scan(
		&l.ID, &l.ShortCode, &l.DestinationURL, &l.OwnerID, &l.WorkspaceID, &l.DomainID, &l.DomainHost, &l.Title,
		&l.UTM.UTMSource, &l.UTM.UTMMedium, &l.UTM.UTMCampaign, &l.UTM.UTMTerm,
		&l.IsActive, &l.IsArchived, &l.ArchivedAt, &l.ExpiresAt, &l.ClickCount, &l.CreatedAt, &l.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("query link: %w", err))
	}
	l.ShortURL = r.formatShortURL(l.DomainHost, l.ShortCode)
	return &l, nil
}

func (r *Repository) List(ctx context.Context, filter domain.LinkListFilter) (*domain.LinkListResult, error) {
	var where []string
	var args []any
	idx := 1

	if filter.OwnerID != nil {
		where = append(where, fmt.Sprintf("owner_id = $%d", idx))
		args = append(args, *filter.OwnerID)
		idx++
	}
	if filter.WorkspaceID != nil {
		where = append(where, fmt.Sprintf("workspace_id = $%d", idx))
		args = append(args, *filter.WorkspaceID)
		idx++
	}
	if filter.DomainID != nil {
		where = append(where, fmt.Sprintf("domain_id = $%d", idx))
		args = append(args, *filter.DomainID)
		idx++
	}
	if tag := strings.TrimSpace(filter.Tag); tag != "" {
		where = append(where, fmt.Sprintf("EXISTS (SELECT 1 FROM link_tags lt JOIN tags t ON t.id = lt.tag_id WHERE lt.link_id = links.id AND LOWER(t.name) = LOWER($%d))", idx))
		args = append(args, tag)
		idx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + q + "%"
		where = append(where, fmt.Sprintf("(short_code ILIKE $%d OR destination_url ILIKE $%d OR title ILIKE $%d OR utm_campaign ILIKE $%d)", idx, idx, idx, idx))
		args = append(args, like)
		idx++
	}
	if filter.Status == "archived" {
		where = append(where, "is_archived = TRUE")
	} else {
		if !filter.IncludeArchived {
			where = append(where, "is_archived = FALSE")
		}
		switch filter.Status {
		case "active":
			where = append(where, "is_active = TRUE")
		case "paused":
			where = append(where, "is_active = FALSE")
		}
	}
	if filter.HasUTM != nil {
		if *filter.HasUTM {
			where = append(where, "(utm_source <> '' OR utm_medium <> '' OR utm_campaign <> '' OR utm_term <> '')")
		} else {
			where = append(where, "(utm_source = '' AND utm_medium = '' AND utm_campaign = '' AND utm_term = '')")
		}
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	countSQL := "SELECT COUNT(*) FROM links" + whereSQL
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, apperror.Internal(fmt.Errorf("count links: %w", err))
	}

	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	listSQL := fmt.Sprintf(`
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d`, whereSQL, idx, idx+1)
	args = append(args, limit, offset)

	rows, err := r.pool.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list links: %w", err))
	}
	defer rows.Close()

	items := make([]domain.Link, 0)
	for rows.Next() {
		var l domain.Link
		if err := rows.Scan(
			&l.ID, &l.ShortCode, &l.DestinationURL, &l.OwnerID, &l.WorkspaceID, &l.DomainID, &l.DomainHost, &l.Title,
			&l.UTM.UTMSource, &l.UTM.UTMMedium, &l.UTM.UTMCampaign, &l.UTM.UTMTerm,
			&l.IsActive, &l.IsArchived, &l.ArchivedAt, &l.ExpiresAt, &l.ClickCount, &l.CreatedAt, &l.UpdatedAt,
		); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan link row: %w", err))
		}
		l.ShortURL = r.formatShortURL(l.DomainHost, l.ShortCode)
		if tags, tErr := r.GetLinkTags(ctx, l.ID); tErr == nil && len(tags) > 0 {
			l.Tags = tags
		}
		items = append(items, l)
	}
	if err := rows.Err(); err != nil {
		return nil, apperror.Internal(fmt.Errorf("iterate link rows: %w", err))
	}

	return &domain.LinkListResult{
		Items:  items,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}, nil
}

func (r *Repository) Update(ctx context.Context, link *domain.Link) error {
	const q = `
		UPDATE links
		SET destination_url = $2,
		    title = $3,
		    utm_source = $4,
		    utm_medium = $5,
		    utm_campaign = $6,
		    utm_term = $7,
		    is_active = $8,
		    is_archived = $9,
		    archived_at = $10,
		    expires_at = $11,
		    updated_at = $12
		WHERE id = $1`
	tag, err := r.pool.Exec(ctx, q,
		link.ID, link.DestinationURL, link.Title,
		link.UTM.UTMSource, link.UTM.UTMMedium, link.UTM.UTMCampaign, link.UTM.UTMTerm,
		link.IsActive, link.IsArchived, link.ArchivedAt, link.ExpiresAt, link.UpdatedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("update link: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	link.ShortURL = r.formatShortURL(link.DomainHost, link.ShortCode)
	return nil
}

func (r *Repository) Delete(ctx context.Context, id string) (string, error) {
	var shortCode string
	err := r.pool.QueryRow(ctx, `DELETE FROM links WHERE id = $1 RETURNING short_code`, id).Scan(&shortCode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return "", apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
		}
		return "", apperror.Internal(fmt.Errorf("delete link: %w", err))
	}
	return shortCode, nil
}

// RecordClicksBatch inserts click_events and atomically updates links.click_count inside one transaction.
func (r *Repository) RecordClicksBatch(ctx context.Context, events []domain.ClickEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin click batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	counts := make(map[string]int64)
	for _, ev := range events {
		ch := ev.Channel
		if ch == "" {
			ch = domain.ChannelLinkClick
		}
		batch.Queue(`
			INSERT INTO click_events (link_id, clicked_at, visitor_hash, referrer_host, country_code, device_type, channel)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			ev.LinkID, ev.ClickedAt.UTC(), ev.VisitorHash, ev.ReferrerHost, ev.CountryCode, ev.DeviceType, ch,
		)
		counts[ev.LinkID]++
	}
	for linkID, delta := range counts {
		batch.Queue(`UPDATE links SET click_count = click_count + $2 WHERE id = $1`, linkID, delta)
	}

	br := tx.SendBatch(ctx, batch)
	for i := 0; i < batch.Len(); i++ {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return fmt.Errorf("exec click batch item %d: %w", i, err)
		}
	}
	if err := br.Close(); err != nil {
		return fmt.Errorf("close click batch: %w", err)
	}
	return tx.Commit(ctx)
}

// GetLinkAnalytics aggregates daily counts, unique visitors, referrers, countries, and devices.
func (r *Repository) GetLinkAnalytics(ctx context.Context, linkID string, days int, now time.Time) (*domain.LinkAnalytics, error) {
	link, err := r.GetByID(ctx, linkID)
	if err != nil {
		return nil, err
	}
	if days < 1 || days > 90 {
		days = 14
	}
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))

	result := &domain.LinkAnalytics{
		LinkID:       link.ID,
		ShortCode:    link.ShortCode,
		Days:         days,
		Daily:        make([]domain.DailyClickStat, 0, days),
		TopReferrers: make([]domain.BreakdownItem, 0),
		TopCountries: make([]domain.BreakdownItem, 0),
		Devices:      make([]domain.BreakdownItem, 0),
	}

	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(DISTINCT visitor_hash)
		FROM click_events
		WHERE link_id = $1 AND clicked_at >= $2`, linkID, since).
		Scan(&result.TotalClicks, &result.UniqueVisitors); err != nil {
		return nil, apperror.Internal(fmt.Errorf("query analytics totals: %w", err))
	}

	dailyMap := make(map[string]domain.DailyClickStat)
	rows, err := r.pool.Query(ctx, `
		SELECT TO_CHAR(clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
		       COUNT(*),
		       COUNT(DISTINCT visitor_hash)
		FROM click_events
		WHERE link_id = $1 AND clicked_at >= $2
		GROUP BY day
		ORDER BY day ASC`, linkID, since)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query daily analytics: %w", err))
	}
	for rows.Next() {
		var d domain.DailyClickStat
		if err := rows.Scan(&d.Date, &d.Clicks, &d.UniqueVisitors); err != nil {
			rows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan daily analytics: %w", err))
		}
		dailyMap[d.Date] = d
	}
	rows.Close()

	for i := 0; i < days; i++ {
		dayKey := since.AddDate(0, 0, i).Format("2006-01-02")
		if stat, ok := dailyMap[dayKey]; ok {
			result.Daily = append(result.Daily, stat)
		} else {
			result.Daily = append(result.Daily, domain.DailyClickStat{Date: dayKey})
		}
	}

	if result.TopReferrers, err = r.queryBreakdown(ctx, `
		SELECT referrer_host, COUNT(*) AS c
		FROM click_events WHERE link_id = $1 AND clicked_at >= $2
		GROUP BY referrer_host ORDER BY c DESC LIMIT 10`, linkID, since); err != nil {
		return nil, err
	}
	if result.TopCountries, err = r.queryBreakdown(ctx, `
		SELECT country_code, COUNT(*) AS c
		FROM click_events WHERE link_id = $1 AND clicked_at >= $2
		GROUP BY country_code ORDER BY c DESC LIMIT 10`, linkID, since); err != nil {
		return nil, err
	}
	if result.Devices, err = r.queryBreakdown(ctx, `
		SELECT device_type, COUNT(*) AS c
		FROM click_events WHERE link_id = $1 AND clicked_at >= $2
		GROUP BY device_type ORDER BY c DESC LIMIT 10`, linkID, since); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) queryBreakdown(ctx context.Context, q, linkID string, since time.Time) ([]domain.BreakdownItem, error) {
	rows, err := r.pool.Query(ctx, q, linkID, since)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query breakdown: %w", err))
	}
	defer rows.Close()
	items := make([]domain.BreakdownItem, 0)
	for rows.Next() {
		var item domain.BreakdownItem
		if err := rows.Scan(&item.Name, &item.Count); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan breakdown: %w", err))
		}
		items = append(items, item)
	}
	return items, nil
}
