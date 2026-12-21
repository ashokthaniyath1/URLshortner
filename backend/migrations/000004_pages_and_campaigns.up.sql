-- 000004_pages_and_campaigns.up.sql
-- Milestone 6: Link-in-Bio Landing Pages (with blocks) and UTM Campaigns.

CREATE TABLE IF NOT EXISTS landing_pages (
    id UUID PRIMARY KEY,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    slug VARCHAR(64) NOT NULL UNIQUE,
    title TEXT NOT NULL,
    bio TEXT NOT NULL DEFAULT '',
    theme VARCHAR(24) NOT NULL DEFAULT 'monochrome',
    is_published BOOLEAN NOT NULL DEFAULT FALSE,
    view_count BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_landing_pages_workspace ON landing_pages (workspace_id, created_at DESC);

CREATE TABLE IF NOT EXISTS page_blocks (
    id UUID PRIMARY KEY,
    page_id UUID NOT NULL REFERENCES landing_pages(id) ON DELETE CASCADE,
    position INT NOT NULL DEFAULT 0,
    block_type VARCHAR(24) NOT NULL DEFAULT 'link',
    label TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    is_visible BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE INDEX IF NOT EXISTS idx_page_blocks_page_pos ON page_blocks (page_id, position ASC);

CREATE TABLE IF NOT EXISTS campaigns (
    id UUID PRIMARY KEY,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    default_utm_source TEXT NOT NULL DEFAULT '',
    default_utm_medium TEXT NOT NULL DEFAULT '',
    default_utm_campaign TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_campaigns_workspace ON campaigns (workspace_id, created_at DESC);

CREATE TABLE IF NOT EXISTS campaign_links (
    campaign_id UUID NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    link_id UUID NOT NULL REFERENCES links(id) ON DELETE CASCADE,
    channel_label VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (campaign_id, link_id)
);

CREATE INDEX IF NOT EXISTS idx_campaign_links_link ON campaign_links (link_id);
