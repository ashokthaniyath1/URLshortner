-- 000005_scaling_rollups_and_indexes.down.sql

DROP INDEX IF EXISTS idx_sessions_active_expires;
DROP INDEX IF EXISTS idx_links_expires_at;
DROP INDEX IF EXISTS idx_links_domain_id;
DROP INDEX IF EXISTS idx_links_workspace_owner_created;
DROP INDEX IF EXISTS idx_links_owner_archived_created;
DROP INDEX IF EXISTS idx_click_events_link_channel_clicked;
DROP INDEX IF EXISTS idx_click_events_clicked_at;

DROP TABLE IF EXISTS link_daily_stats;

ALTER TABLE links
    DROP COLUMN IF EXISTS qr_scan_count;
