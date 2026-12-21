package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) CreatePage(ctx context.Context, page *domain.LandingPage) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return apperror.Internal(fmt.Errorf("begin create page tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	slug := strings.ToLower(strings.TrimSpace(page.Slug))
	_, err = tx.Exec(ctx, `
		INSERT INTO landing_pages (id, workspace_id, slug, title, bio, theme, is_published, view_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		page.ID, page.WorkspaceID, slug, page.Title, page.Bio, page.Theme, page.IsPublished, page.ViewCount, page.CreatedAt, page.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return apperror.Conflict(apperror.CodePageSlugExists, "Page slug is already in use.", "slug")
		}
		return apperror.Internal(fmt.Errorf("insert landing page: %w", err))
	}
	for i, blk := range page.Blocks {
		if _, err := tx.Exec(ctx, `
			INSERT INTO page_blocks (id, page_id, position, block_type, label, url, body, is_visible)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			blk.ID, page.ID, i, blk.BlockType, blk.Label, blk.URL, blk.Body, blk.IsVisible,
		); err != nil {
			return apperror.Internal(fmt.Errorf("insert page block: %w", err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return apperror.Internal(fmt.Errorf("commit create page: %w", err))
	}
	page.Slug = slug
	page.PublicURL = r.baseShortURL + "/p/" + slug
	return nil
}

func (r *Repository) loadPageBlocks(ctx context.Context, pageID string) ([]domain.PageBlock, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, page_id, position, block_type, label, url, body, is_visible
		FROM page_blocks
		WHERE page_id = $1
		ORDER BY position ASC`, pageID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list page blocks: %w", err))
	}
	defer rows.Close()
	blocks := make([]domain.PageBlock, 0)
	for rows.Next() {
		var b domain.PageBlock
		if err := rows.Scan(&b.ID, &b.PageID, &b.Position, &b.BlockType, &b.Label, &b.URL, &b.Body, &b.IsVisible); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan page block: %w", err))
		}
		blocks = append(blocks, b)
	}
	return blocks, nil
}

func (r *Repository) GetPageByID(ctx context.Context, id string) (*domain.LandingPage, error) {
	return r.scanSinglePage(ctx, `
		SELECT id, workspace_id, slug, title, bio, theme, is_published, view_count, created_at, updated_at
		FROM landing_pages WHERE id = $1`, id)
}

func (r *Repository) GetPublishedPageBySlug(ctx context.Context, slug string) (*domain.LandingPage, error) {
	return r.scanSinglePage(ctx, `
		SELECT id, workspace_id, slug, title, bio, theme, is_published, view_count, created_at, updated_at
		FROM landing_pages WHERE slug = $1 AND is_published = TRUE`, strings.ToLower(strings.TrimSpace(slug)))
}

func (r *Repository) scanSinglePage(ctx context.Context, q string, arg any) (*domain.LandingPage, error) {
	var p domain.LandingPage
	err := r.pool.QueryRow(ctx, q, arg).Scan(
		&p.ID, &p.WorkspaceID, &p.Slug, &p.Title, &p.Bio, &p.Theme, &p.IsPublished, &p.ViewCount, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("query landing page: %w", err))
	}
	blocks, err := r.loadPageBlocks(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	p.Blocks = blocks
	p.PublicURL = r.baseShortURL + "/p/" + p.Slug
	return &p, nil
}

func (r *Repository) IncrementPageViews(ctx context.Context, pageID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE landing_pages SET view_count = view_count + 1 WHERE id = $1`, pageID)
	return err
}

func (r *Repository) ListPagesByWorkspace(ctx context.Context, workspaceID string) ([]domain.LandingPage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, slug, title, bio, theme, is_published, view_count, created_at, updated_at
		FROM landing_pages WHERE workspace_id = $1 ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list pages: %w", err))
	}
	defer rows.Close()
	out := make([]domain.LandingPage, 0)
	for rows.Next() {
		var p domain.LandingPage
		if err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Slug, &p.Title, &p.Bio, &p.Theme, &p.IsPublished, &p.ViewCount, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan page: %w", err))
		}
		blocks, bErr := r.loadPageBlocks(ctx, p.ID)
		if bErr != nil {
			return nil, bErr
		}
		p.Blocks = blocks
		p.PublicURL = r.baseShortURL + "/p/" + p.Slug
		out = append(out, p)
	}
	return out, nil
}

func (r *Repository) UpdatePage(ctx context.Context, page *domain.LandingPage) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return apperror.Internal(fmt.Errorf("begin update page tx: %w", err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE landing_pages
		SET title = $2, bio = $3, theme = $4, is_published = $5, updated_at = $6
		WHERE id = $1`,
		page.ID, page.Title, page.Bio, page.Theme, page.IsPublished, page.UpdatedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("update landing page: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM page_blocks WHERE page_id = $1`, page.ID); err != nil {
		return apperror.Internal(fmt.Errorf("clear page blocks: %w", err))
	}
	for i, blk := range page.Blocks {
		if _, err := tx.Exec(ctx, `
			INSERT INTO page_blocks (id, page_id, position, block_type, label, url, body, is_visible)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			blk.ID, page.ID, i, blk.BlockType, blk.Label, blk.URL, blk.Body, blk.IsVisible,
		); err != nil {
			return apperror.Internal(fmt.Errorf("insert updated block: %w", err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return apperror.Internal(fmt.Errorf("commit update page: %w", err))
	}
	page.PublicURL = r.baseShortURL + "/p/" + page.Slug
	return nil
}

func (r *Repository) DeletePage(ctx context.Context, workspaceID, pageID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM landing_pages WHERE id = $1 AND workspace_id = $2`, pageID, workspaceID)
	if err != nil {
		return apperror.Internal(fmt.Errorf("delete page: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	return nil
}

func (r *Repository) CreateCampaign(ctx context.Context, c *domain.Campaign) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO campaigns (id, workspace_id, name, description, default_utm_source, default_utm_medium, default_utm_campaign, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		c.ID, c.WorkspaceID, c.Name, c.Description, c.DefaultUTMSource, c.DefaultUTMMedium, c.DefaultUTMCampaign, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("insert campaign: %w", err))
	}
	if c.Links == nil {
		c.Links = []domain.CampaignLink{}
	}
	return nil
}

func (r *Repository) loadCampaignLinks(ctx context.Context, campaignID string) ([]domain.CampaignLink, int64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT l.id, l.short_code, l.domain_host, l.destination_url, cl.channel_label, l.click_count
		FROM campaign_links cl
		JOIN links l ON l.id = cl.link_id
		WHERE cl.campaign_id = $1
		ORDER BY cl.created_at DESC`, campaignID)
	if err != nil {
		return nil, 0, apperror.Internal(fmt.Errorf("list campaign links: %w", err))
	}
	defer rows.Close()
	links := make([]domain.CampaignLink, 0)
	var total int64
	for rows.Next() {
		var cl domain.CampaignLink
		var host string
		if err := rows.Scan(&cl.LinkID, &cl.ShortCode, &host, &cl.DestinationURL, &cl.ChannelLabel, &cl.ClickCount); err != nil {
			return nil, 0, apperror.Internal(fmt.Errorf("scan campaign link: %w", err))
		}
		cl.ShortURL = r.formatShortURL(host, cl.ShortCode)
		total += cl.ClickCount
		links = append(links, cl)
	}
	return links, total, nil
}

func (r *Repository) GetCampaignByID(ctx context.Context, id string) (*domain.Campaign, error) {
	var c domain.Campaign
	err := r.pool.QueryRow(ctx, `
		SELECT id, workspace_id, name, description, default_utm_source, default_utm_medium, default_utm_campaign, created_at, updated_at
		FROM campaigns WHERE id = $1`, id).Scan(
		&c.ID, &c.WorkspaceID, &c.Name, &c.Description, &c.DefaultUTMSource, &c.DefaultUTMMedium, &c.DefaultUTMCampaign, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("get campaign: %w", err))
	}
	links, total, err := r.loadCampaignLinks(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	c.Links = links
	c.TotalClicks = total
	return &c, nil
}

func (r *Repository) ListCampaignsByWorkspace(ctx context.Context, workspaceID string) ([]domain.Campaign, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, name, description, default_utm_source, default_utm_medium, default_utm_campaign, created_at, updated_at
		FROM campaigns WHERE workspace_id = $1 ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list campaigns: %w", err))
	}
	defer rows.Close()
	out := make([]domain.Campaign, 0)
	for rows.Next() {
		var c domain.Campaign
		if err := rows.Scan(&c.ID, &c.WorkspaceID, &c.Name, &c.Description, &c.DefaultUTMSource, &c.DefaultUTMMedium, &c.DefaultUTMCampaign, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan campaign: %w", err))
		}
		links, total, lErr := r.loadCampaignLinks(ctx, c.ID)
		if lErr != nil {
			return nil, lErr
		}
		c.Links = links
		c.TotalClicks = total
		out = append(out, c)
	}
	return out, nil
}

func (r *Repository) AttachCampaignLink(ctx context.Context, campaignID, linkID, channelLabel string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO campaign_links (campaign_id, link_id, channel_label)
		VALUES ($1, $2, $3)
		ON CONFLICT (campaign_id, link_id) DO UPDATE SET channel_label = EXCLUDED.channel_label`,
		campaignID, linkID, channelLabel,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("attach campaign link: %w", err))
	}
	return nil
}

func (r *Repository) DeleteCampaign(ctx context.Context, workspaceID, campaignID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM campaigns WHERE id = $1 AND workspace_id = $2`, campaignID, workspaceID)
	if err != nil {
		return apperror.Internal(fmt.Errorf("delete campaign: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	return nil
}
