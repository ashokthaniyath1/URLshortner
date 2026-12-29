package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

// pgPool abstracts *pgxpool.Pool methods used by Repository so SQL transaction logic
// can be tested deterministically in unit tests without altering the public constructor.
type pgPool interface {
	Ping(ctx context.Context) error
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Repository implements LinkRepository and AnalyticsRepository backed by PostgreSQL (pgxpool).
type Repository struct {
	pool         pgPool
	baseShortURL string
}

// New constructs a PostgreSQL Repository.
func New(pool *pgxpool.Pool, baseShortURL string) *Repository {
	return newWithPool(pool, baseShortURL)
}

func newWithPool(pool pgPool, baseShortURL string) *Repository {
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

// CreateWithQuota atomically enforces monthly subscription entitlements, increments usage_counters,
// inserts the short link, and attaches any requested tags inside a single PostgreSQL transaction.
// Any failure (quota exceeded, duplicate short code, DB error, or tag failure) rolls back the entire
// transaction so failed link creation never consumes quota and successful creation always accounts for it.
func (r *Repository) CreateWithQuota(ctx context.Context, link *domain.Link, quota *domain.LinkQuotaCharge, tagNames []string) ([]string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("begin create link with quota tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if quota != nil {
		if err := reserveQuotaTx(ctx, tx, quota.OrgID, quota.PeriodYM, quota.LinksDelta, quota.CustomSlugDelta, 0); err != nil {
			return nil, err
		}
	}

	const insertQ = `
		INSERT INTO links (
			id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
			utm_source, utm_medium, utm_campaign, utm_term,
			is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12,
			$13, $14, $15, $16, $17, $18, $19
		)`
	if _, err := tx.Exec(ctx, insertQ,
		link.ID, link.ShortCode, link.DestinationURL, link.OwnerID, link.WorkspaceID, link.DomainID, link.DomainHost, link.Title,
		link.UTM.UTMSource, link.UTM.UTMMedium, link.UTM.UTMCampaign, link.UTM.UTMTerm,
		link.IsActive, link.IsArchived, link.ArchivedAt, link.ExpiresAt, link.ClickCount, link.CreatedAt, link.UpdatedAt,
	); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, apperror.Conflict(apperror.CodeKeywordAlreadyExists, "Short code is already in use.", "custom_slug")
		}
		return nil, apperror.Internal(fmt.Errorf("insert link in quota tx: %w", err))
	}

	var attachedTags []string
	if len(tagNames) > 0 && link.WorkspaceID != nil && *link.WorkspaceID != "" {
		attachedTags, err = setLinkTagsTx(ctx, tx, *link.WorkspaceID, link.ID, tagNames, false)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, apperror.Internal(fmt.Errorf("commit create link with quota tx: %w", err))
	}

	link.ShortURL = r.formatShortURL(link.DomainHost, link.ShortCode)
	if len(attachedTags) > 0 {
		link.Tags = attachedTags
	}
	return attachedTags, nil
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
	tags, tErr := r.GetLinkTags(ctx, l.ID)
	if tErr != nil {
		return nil, tErr
	}
	if len(tags) > 0 {
		l.Tags = tags
	}
	return l, nil
}

func (r *Repository) GetByShortCode(ctx context.Context, shortCode string) (*domain.Link, error) {
	return r.GetByHostAndShortCode(ctx, "", shortCode)
}

func (r *Repository) GetByHostAndShortCode(ctx context.Context, domainHost, shortCode string) (*domain.Link, error) {
	host := strings.ToLower(strings.TrimSpace(domainHost))
	const q = `
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links
		WHERE domain_host = $1 AND short_code = $2`
	return r.scanSingleLink(ctx, q, host, shortCode)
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

	listWhere := append([]string(nil), where...)
	listArgs := append([]any(nil), args...)
	listIdx := idx

	useCursor := false
	if cursorTS, cursorID, ok := domain.DecodeLinkCursor(filter.Cursor); ok {
		if _, parseErr := uuid.Parse(cursorID); parseErr == nil {
			listWhere = append(listWhere, fmt.Sprintf("(created_at, id) < ($%d, $%d)", listIdx, listIdx+1))
			listArgs = append(listArgs, cursorTS, cursorID)
			listIdx += 2
			offset = 0
			useCursor = true
		}
	}

	listWhereSQL := ""
	if len(listWhere) > 0 {
		listWhereSQL = " WHERE " + strings.Join(listWhere, " AND ")
	}

	var listSQL string
	if useCursor {
		listSQL = fmt.Sprintf(`
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links%s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d`, listWhereSQL, listIdx)
		listArgs = append(listArgs, limit+1)
	} else {
		listSQL = fmt.Sprintf(`
		SELECT id, short_code, destination_url, owner_id, workspace_id, domain_id, domain_host, title,
		       utm_source, utm_medium, utm_campaign, utm_term,
		       is_active, is_archived, archived_at, expires_at, click_count, created_at, updated_at
		FROM links%s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d`, listWhereSQL, listIdx, listIdx+1)
		listArgs = append(listArgs, limit+1, offset)
	}

	rows, err := r.pool.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list links: %w", err))
	}

	items := make([]domain.Link, 0, limit)
	for rows.Next() {
		var l domain.Link
		if err := rows.Scan(
			&l.ID, &l.ShortCode, &l.DestinationURL, &l.OwnerID, &l.WorkspaceID, &l.DomainID, &l.DomainHost, &l.Title,
			&l.UTM.UTMSource, &l.UTM.UTMMedium, &l.UTM.UTMCampaign, &l.UTM.UTMTerm,
			&l.IsActive, &l.IsArchived, &l.ArchivedAt, &l.ExpiresAt, &l.ClickCount, &l.CreatedAt, &l.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan link row: %w", err))
		}
		l.ShortURL = r.formatShortURL(l.DomainHost, l.ShortCode)
		items = append(items, l)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, apperror.Internal(fmt.Errorf("iterate link rows: %w", err))
	}
	rows.Close()

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	if len(items) > 0 {
		linkIDs := make([]string, len(items))
		for i := range items {
			linkIDs[i] = items[i].ID
		}
		tagsByLink, tErr := r.GetLinkTagsBatch(ctx, linkIDs)
		if tErr != nil {
			return nil, tErr
		}
		for i := range items {
			if tags := tagsByLink[items[i].ID]; len(tags) > 0 {
				items[i].Tags = tags
			}
		}
	}

	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = domain.EncodeLinkCursor(last.CreatedAt, last.ID)
	}

	return &domain.LinkListResult{
		Items:      items,
		Total:      total,
		Limit:      limit,
		Offset:     offset,
		NextCursor: nextCursor,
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
		WHERE id = $1 AND owner_id IS NOT DISTINCT FROM $13`
	tag, err := r.pool.Exec(ctx, q,
		link.ID, link.DestinationURL, link.Title,
		link.UTM.UTMSource, link.UTM.UTMMedium, link.UTM.UTMCampaign, link.UTM.UTMTerm,
		link.IsActive, link.IsArchived, link.ArchivedAt, link.ExpiresAt, link.UpdatedAt, link.OwnerID,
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
// Surviving links are locked in deterministic ascending UUID order to prevent deadlocks across concurrent
// flush workers, and events targeting already-deleted links are filtered so one deleted link never poisons a batch.
func (r *Repository) RecordClicksBatch(ctx context.Context, events []domain.ClickEvent) error {
	if len(events) == 0 {
		return nil
	}

	candidateIDs := sortedValidLinkIDs(events)
	if len(candidateIDs) == 0 {
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin click batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock surviving link rows in deterministic ascending ID order to prevent 40P01 deadlocks
	// and guard against concurrent DELETEs causing 23503 foreign-key failures mid-batch.
	rows, err := tx.Query(ctx, `
		SELECT id::text
		FROM links
		WHERE id = ANY($1::uuid[])
		ORDER BY id ASC
		FOR UPDATE`, candidateIDs)
	if err != nil {
		return fmt.Errorf("lock links for click batch: %w", err)
	}
	existing := make(map[string]struct{}, len(candidateIDs))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan locked link id: %w", err)
		}
		existing[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate locked link ids: %w", err)
	}
	rows.Close()

	if len(existing) == 0 {
		return tx.Commit(ctx)
	}

	prepared := buildClickBatchPayload(events, existing)
	if len(prepared.linkIDs) == 0 {
		return tx.Commit(ctx)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO click_events (link_id, clicked_at, visitor_hash, referrer_host, country_code, device_type, channel)
		SELECT * FROM UNNEST(
			$1::uuid[],
			$2::timestamptz[],
			$3::char(64)[],
			$4::varchar(255)[],
			$5::char(2)[],
			$6::varchar(16)[],
			$7::varchar(16)[]
		)`,
		prepared.linkIDs,
		prepared.clickedAt,
		prepared.visitorHash,
		prepared.referrerHost,
		prepared.countryCode,
		prepared.deviceType,
		prepared.channel,
	); err != nil {
		return fmt.Errorf("bulk insert click_events: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE links l
		SET click_count = l.click_count + v.delta,
		    qr_scan_count = l.qr_scan_count + v.qr_delta
		FROM UNNEST($1::uuid[], $2::bigint[], $3::bigint[]) AS v(id, delta, qr_delta)
		WHERE l.id = v.id`,
		prepared.updateIDs,
		prepared.updateDeltas,
		prepared.updateQRDeltas,
	); err != nil {
		return fmt.Errorf("bulk update link counters: %w", err)
	}

	if len(prepared.rollupLinkIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO link_daily_stats (link_id, stat_date, channel, clicks)
			SELECT * FROM UNNEST($1::uuid[], $2::date[], $3::varchar(16)[], $4::bigint[])
			ON CONFLICT (link_id, stat_date, channel)
			DO UPDATE SET clicks = link_daily_stats.clicks + EXCLUDED.clicks`,
			prepared.rollupLinkIDs,
			prepared.rollupDates,
			prepared.rollupChannels,
			prepared.rollupClicks,
		); err != nil {
			return fmt.Errorf("bulk upsert link_daily_stats: %w", err)
		}
	}

	return tx.Commit(ctx)
}

type clickBatchPayload struct {
	linkIDs        []string
	clickedAt      []time.Time
	visitorHash    []string
	referrerHost   []string
	countryCode    []string
	deviceType     []string
	channel        []string
	updateIDs      []string
	updateDeltas   []int64
	updateQRDeltas []int64
	rollupLinkIDs  []string
	rollupDates    []string
	rollupChannels []string
	rollupClicks   []int64
}

type dailyRollupKey struct {
	linkID  string
	date    string
	channel string
}

func sortedValidLinkIDs(events []domain.ClickEvent) []string {
	seen := make(map[string]struct{}, len(events))
	out := make([]string, 0, len(events))
	for _, ev := range events {
		parsed, err := uuid.Parse(strings.TrimSpace(ev.LinkID))
		if err != nil {
			continue
		}
		canon := parsed.String()
		if _, dup := seen[canon]; dup {
			continue
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}
	sort.Strings(out)
	return out
}

func buildClickBatchPayload(events []domain.ClickEvent, existing map[string]struct{}) clickBatchPayload {
	p := clickBatchPayload{
		linkIDs:      make([]string, 0, len(events)),
		clickedAt:    make([]time.Time, 0, len(events)),
		visitorHash:  make([]string, 0, len(events)),
		referrerHost: make([]string, 0, len(events)),
		countryCode:  make([]string, 0, len(events)),
		deviceType:   make([]string, 0, len(events)),
		channel:      make([]string, 0, len(events)),
	}
	counts := make(map[string]int64, len(existing))
	qrCounts := make(map[string]int64, len(existing))
	rollups := make(map[dailyRollupKey]int64, len(existing))

	for _, ev := range events {
		parsed, err := uuid.Parse(strings.TrimSpace(ev.LinkID))
		if err != nil {
			continue
		}
		canon := parsed.String()
		if _, ok := existing[canon]; !ok {
			continue
		}
		ch := ev.Channel
		if ch == "" {
			ch = domain.ChannelLinkClick
		}
		tsUTC := ev.ClickedAt.UTC()
		p.linkIDs = append(p.linkIDs, canon)
		p.clickedAt = append(p.clickedAt, tsUTC)
		p.visitorHash = append(p.visitorHash, ev.VisitorHash)
		p.referrerHost = append(p.referrerHost, ev.ReferrerHost)
		p.countryCode = append(p.countryCode, ev.CountryCode)
		p.deviceType = append(p.deviceType, ev.DeviceType)
		p.channel = append(p.channel, ch)
		counts[canon]++
		if ch == domain.ChannelQRScan {
			qrCounts[canon]++
		}
		rollups[dailyRollupKey{
			linkID:  canon,
			date:    tsUTC.Format("2006-01-02"),
			channel: ch,
		}]++
	}

	p.updateIDs = make([]string, 0, len(counts))
	for id := range counts {
		p.updateIDs = append(p.updateIDs, id)
	}
	sort.Strings(p.updateIDs)
	p.updateDeltas = make([]int64, len(p.updateIDs))
	p.updateQRDeltas = make([]int64, len(p.updateIDs))
	for i, id := range p.updateIDs {
		p.updateDeltas[i] = counts[id]
		p.updateQRDeltas[i] = qrCounts[id]
	}

	rollupKeys := make([]dailyRollupKey, 0, len(rollups))
	for k := range rollups {
		rollupKeys = append(rollupKeys, k)
	}
	sort.Slice(rollupKeys, func(i, j int) bool {
		if rollupKeys[i].linkID != rollupKeys[j].linkID {
			return rollupKeys[i].linkID < rollupKeys[j].linkID
		}
		if rollupKeys[i].date != rollupKeys[j].date {
			return rollupKeys[i].date < rollupKeys[j].date
		}
		return rollupKeys[i].channel < rollupKeys[j].channel
	})
	p.rollupLinkIDs = make([]string, len(rollupKeys))
	p.rollupDates = make([]string, len(rollupKeys))
	p.rollupChannels = make([]string, len(rollupKeys))
	p.rollupClicks = make([]int64, len(rollupKeys))
	for i, k := range rollupKeys {
		p.rollupLinkIDs[i] = k.linkID
		p.rollupDates[i] = k.date
		p.rollupChannels[i] = k.channel
		p.rollupClicks[i] = rollups[k]
	}
	return p
}

// GetLinkAnalytics aggregates daily counts, unique visitors, referrers, countries, and devices
// using consolidated single-pass GROUPING SETS and CTE queries.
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

	dailyMap := make(map[string]domain.DailyClickStat)
	rows, err := r.pool.Query(ctx, `
		SELECT TO_CHAR(clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
		       COUNT(*),
		       COUNT(DISTINCT visitor_hash)
		FROM click_events
		WHERE link_id = $1 AND clicked_at >= $2
		GROUP BY GROUPING SETS ((), (TO_CHAR(clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')))`, linkID, since)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query daily analytics: %w", err))
	}
	for rows.Next() {
		var day *string
		var clicks, uniques int64
		if err := rows.Scan(&day, &clicks, &uniques); err != nil {
			rows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan daily analytics: %w", err))
		}
		if day == nil {
			result.TotalClicks = clicks
			result.UniqueVisitors = uniques
		} else {
			dailyMap[*day] = domain.DailyClickStat{Date: *day, Clicks: clicks, UniqueVisitors: uniques}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, apperror.Internal(fmt.Errorf("iterate daily analytics: %w", err))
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

	dimRows, err := r.pool.Query(ctx, `
		WITH filtered AS (
			SELECT referrer_host, country_code, device_type
			FROM click_events
			WHERE link_id = $1 AND clicked_at >= $2
		),
		refs AS (
			SELECT 'referrer' AS dim, referrer_host AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY referrer_host ORDER BY cnt DESC, referrer_host ASC LIMIT 10
		),
		countries AS (
			SELECT 'country' AS dim, country_code AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY country_code ORDER BY cnt DESC, country_code ASC LIMIT 10
		),
		devs AS (
			SELECT 'device' AS dim, device_type AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY device_type ORDER BY cnt DESC, device_type ASC LIMIT 10
		)
		SELECT dim, name, cnt FROM refs
		UNION ALL SELECT dim, name, cnt FROM countries
		UNION ALL SELECT dim, name, cnt FROM devs`, linkID, since)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query link breakdowns: %w", err))
	}
	defer dimRows.Close()
	for dimRows.Next() {
		var dim string
		var item domain.BreakdownItem
		if err := dimRows.Scan(&dim, &item.Name, &item.Count); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan link breakdown: %w", err))
		}
		switch dim {
		case "referrer":
			result.TopReferrers = append(result.TopReferrers, item)
		case "country":
			result.TopCountries = append(result.TopCountries, item)
		case "device":
			result.Devices = append(result.Devices, item)
		}
	}
	if err := dimRows.Err(); err != nil {
		return nil, apperror.Internal(fmt.Errorf("iterate link breakdowns: %w", err))
	}
	return result, nil
}
