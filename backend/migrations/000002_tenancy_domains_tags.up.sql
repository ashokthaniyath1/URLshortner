-- 000002_tenancy_domains_tags.up.sql
-- Milestone 4: Organizations, Workspaces (Groups), RBAC, Quotas, Custom Domains, Tags & Link Archiving.

CREATE TABLE IF NOT EXISTS organizations (
    id UUID PRIMARY KEY,
    slug VARCHAR(64) NOT NULL UNIQUE,
    name TEXT NOT NULL,
    plan_tier VARCHAR(32) NOT NULL DEFAULT 'free',
    stripe_customer_id TEXT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS workspaces (
    id UUID PRIMARY KEY,
    org_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    slug VARCHAR(32) NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_workspaces_org_id ON workspaces (org_id);

CREATE TABLE IF NOT EXISTS org_memberships (
    org_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role VARCHAR(32) NOT NULL DEFAULT 'member',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (org_id, user_id)
);

CREATE TABLE IF NOT EXISTS workspace_memberships (
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role VARCHAR(32) NOT NULL DEFAULT 'editor',
    PRIMARY KEY (workspace_id, user_id)
);

CREATE TABLE IF NOT EXISTS subscriptions (
    id UUID PRIMARY KEY,
    org_id UUID NOT NULL UNIQUE REFERENCES organizations(id) ON DELETE CASCADE,
    plan_tier VARCHAR(32) NOT NULL DEFAULT 'free',
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    monthly_links_limit INT NOT NULL DEFAULT 50,
    monthly_custom_backhalves_limit INT NOT NULL DEFAULT 3,
    monthly_qr_codes_limit INT NOT NULL DEFAULT 2,
    max_custom_domains INT NOT NULL DEFAULT 1,
    analytics_retention_days INT NOT NULL DEFAULT 30,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS usage_counters (
    org_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    period_ym CHAR(7) NOT NULL,
    links_created INT NOT NULL DEFAULT 0,
    custom_backhalves_used INT NOT NULL DEFAULT 0,
    qr_codes_created INT NOT NULL DEFAULT 0,
    PRIMARY KEY (org_id, period_ym)
);

CREATE TABLE IF NOT EXISTS custom_domains (
    id UUID PRIMARY KEY,
    org_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    hostname VARCHAR(253) NOT NULL UNIQUE,
    verification_token VARCHAR(64) NOT NULL,
    dns_status VARCHAR(32) NOT NULL DEFAULT 'pending',
    tls_status VARCHAR(32) NOT NULL DEFAULT 'pending',
    root_redirect_url TEXT NOT NULL DEFAULT '',
    not_found_redirect_url TEXT NOT NULL DEFAULT '',
    verified_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_custom_domains_workspace ON custom_domains (workspace_id);

CREATE TABLE IF NOT EXISTS tags (
    id UUID PRIMARY KEY,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name VARCHAR(64) NOT NULL,
    color VARCHAR(16) NOT NULL DEFAULT '#111111',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, name)
);

ALTER TABLE links
    ADD COLUMN IF NOT EXISTS workspace_id UUID NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    ADD COLUMN IF NOT EXISTS domain_id UUID NULL REFERENCES custom_domains(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS domain_host VARCHAR(253) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_archived BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ NULL;

ALTER TABLE links DROP CONSTRAINT IF EXISTS links_short_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_links_domain_slug ON links (domain_host, short_code);
CREATE INDEX IF NOT EXISTS idx_links_workspace_created ON links (workspace_id, is_archived, created_at DESC);

CREATE TABLE IF NOT EXISTS link_tags (
    link_id UUID NOT NULL REFERENCES links(id) ON DELETE CASCADE,
    tag_id UUID NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (link_id, tag_id)
);

CREATE INDEX IF NOT EXISTS idx_link_tags_tag ON link_tags (tag_id);
