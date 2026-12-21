-- 000002_tenancy_domains_tags.down.sql
-- Rolls back Milestone 4 tenancy, custom domains, tags, and link archiving extensions.

DROP TABLE IF EXISTS link_tags;
DROP INDEX IF EXISTS idx_links_workspace_created;
DROP INDEX IF EXISTS uq_links_domain_slug;

ALTER TABLE links
    DROP COLUMN IF EXISTS archived_at,
    DROP COLUMN IF EXISTS is_archived,
    DROP COLUMN IF EXISTS domain_host,
    DROP COLUMN IF EXISTS domain_id,
    DROP COLUMN IF EXISTS workspace_id;

ALTER TABLE links ADD CONSTRAINT links_short_code_key UNIQUE (short_code);

DROP TABLE IF EXISTS tags;
DROP TABLE IF EXISTS custom_domains;
DROP TABLE IF EXISTS usage_counters;
DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS workspace_memberships;
DROP TABLE IF EXISTS org_memberships;
DROP TABLE IF EXISTS workspaces;
DROP TABLE IF EXISTS organizations;
