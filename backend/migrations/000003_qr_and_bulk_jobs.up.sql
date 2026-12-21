-- 000003_qr_and_bulk_jobs.up.sql
-- Milestone 5: Dynamic QR Codes persistence, Bulk CSV upload jobs, and click_events channel attribution.

CREATE TABLE IF NOT EXISTS qr_codes (
    id UUID PRIMARY KEY,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    link_id UUID NOT NULL REFERENCES links(id) ON DELETE CASCADE,
    title TEXT NOT NULL DEFAULT '',
    fg_color VARCHAR(7) NOT NULL DEFAULT '#111111',
    bg_color VARCHAR(7) NOT NULL DEFAULT '#FFFFFF',
    module_style VARCHAR(16) NOT NULL DEFAULT 'sharp',
    is_archived BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_qr_codes_workspace_created ON qr_codes (workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_qr_codes_link_id ON qr_codes (link_id);

CREATE TABLE IF NOT EXISTS bulk_upload_jobs (
    id UUID PRIMARY KEY,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename TEXT NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'completed',
    total_rows INT NOT NULL DEFAULT 0,
    succeeded_rows INT NOT NULL DEFAULT 0,
    failed_rows INT NOT NULL DEFAULT 0,
    errors_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_bulk_upload_jobs_workspace ON bulk_upload_jobs (workspace_id, created_at DESC);

ALTER TABLE click_events
    ADD COLUMN IF NOT EXISTS channel VARCHAR(16) NOT NULL DEFAULT 'link_click';
