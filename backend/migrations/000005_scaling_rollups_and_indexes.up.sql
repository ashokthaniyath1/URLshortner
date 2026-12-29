-- 000005_scaling_rollups_and_indexes.up.sql
-- Scaling optimizations for 10M+ links and 1B+ redirects:
--   1. Denormalized qr_scan_count on links to eliminate correlated click_events scans in QR listings.
--   2. Pre-aggregated link_daily_stats rollup table updated atomically with click batches.
--   3. Composite & partial indexes aligned with hot-path listing, analytics, and maintenance queries.

ALTER TABLE links
    ADD COLUMN IF NOT EXISTS qr_scan_count BIGINT NOT NULL DEFAULT 0;

UPDATE links l
SET qr_scan_count = sub.cnt
FROM (
    SELECT link_id, COUNT(*) AS cnt
    FROM click_events
    WHERE channel = 'qr_scan'
    GROUP BY link_id
) sub
WHERE l.id = sub.link_id AND l.qr_scan_count = 0;

CREATE TABLE IF NOT EXISTS link_daily_stats (
    link_id UUID NOT NULL REFERENCES links(id) ON DELETE CASCADE,
    stat_date DATE NOT NULL,
    channel VARCHAR(16) NOT NULL DEFAULT 'link_click',
    clicks BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (link_id, stat_date, channel)
);

CREATE INDEX IF NOT EXISTS idx_link_daily_stats_date_link ON link_daily_stats (stat_date DESC, link_id);

INSERT INTO link_daily_stats (link_id, stat_date, channel, clicks)
SELECT link_id, (clicked_at AT TIME ZONE 'UTC')::date, channel, COUNT(*)
FROM click_events
GROUP BY link_id, (clicked_at AT TIME ZONE 'UTC')::date, channel
ON CONFLICT (link_id, stat_date, channel) DO UPDATE SET clicks = EXCLUDED.clicks;

-- Analytics & high-volume listing indexes
CREATE INDEX IF NOT EXISTS idx_click_events_clicked_at ON click_events (clicked_at DESC);
CREATE INDEX IF NOT EXISTS idx_click_events_link_channel_clicked ON click_events (link_id, channel, clicked_at DESC);
CREATE INDEX IF NOT EXISTS idx_links_owner_archived_created ON links (owner_id, is_archived, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_links_workspace_owner_created ON links (workspace_id, owner_id, is_archived, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_links_domain_id ON links (domain_id) WHERE domain_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_links_expires_at ON links (expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_active_expires ON sessions (expires_at) WHERE revoked_at IS NULL;
