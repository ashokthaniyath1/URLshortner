# DATABASE_SCHEMA.md — PostgreSQL 17 Schema & Migration Strategy

PostgreSQL 17 is the **permanent source of truth**. All schema changes are managed via paired, sequential SQL migration files in `backend/migrations/` tracked in `schema_migrations`.

## 1. Entity Relationship Diagram

```mermaid
erDiagram
    users ||--o{ sessions : "owns"
    users ||--o{ api_keys : "owns"
    users ||--o{ links : "creates (optional in M1)"
    links ||--o{ click_events : "records"

    users {
        uuid id PK
        text email UK
        text password_hash
        text role
        timestamptz created_at
        timestamptz updated_at
    }
    sessions {
        uuid id PK
        uuid user_id FK
        char64 refresh_token_hash UK
        timestamptz expires_at
        timestamptz revoked_at
        timestamptz created_at
    }
    api_keys {
        uuid id PK
        uuid user_id FK
        text label
        varchar16 key_prefix
        char64 key_hash UK
        text_arr scopes
        timestamptz revoked_at
        timestamptz last_used_at
        timestamptz created_at
    }
    links {
        uuid id PK
        varchar32 short_code UK
        text destination_url
        uuid owner_id FK
        text title
        text utm_source
        text utm_medium
        text utm_campaign
        text utm_term
        boolean is_active
        timestamptz expires_at
        bigint click_count
        timestamptz created_at
        timestamptz updated_at
    }
    click_events {
        bigserial id PK
        uuid link_id FK
        timestamptz clicked_at
        char64 visitor_hash
        varchar255 referrer_host
        char2 country_code
        varchar16 device_type
    }
```

## 2. Table Specifications

### `links`
Primary link registry powering both management APIs and cold-cache redirect lookups.
- `short_code VARCHAR(32) NOT NULL UNIQUE`: Case-sensitive Base62 or custom back-half (`^[A-Za-z0-9_-]{3,32}$`). Unique B-tree index provides `O(log N)` redirect lookups.
- `destination_url TEXT NOT NULL`: Validated absolute `http://` or `https://` URL (including merged UTM query parameters).
- `owner_id UUID NULL REFERENCES users(id) ON DELETE SET NULL`: Nullable during Milestone 1 / optional anonymous creation; populated for authenticated Milestone 2+ links.
- `utm_source`, `utm_medium`, `utm_campaign`, `utm_term TEXT NOT NULL DEFAULT ''`: Stored separately alongside merged destination URL for clean UI editing and campaign filtering.
- `is_active BOOLEAN NOT NULL DEFAULT TRUE`: Setting to `false` pauses redirects (returns `410 Gone`) and immediately invalidates Redis.
- `expires_at TIMESTAMPTZ NULL`: Optional expiration timestamp; expired links return `410 Gone`.
- `click_count BIGINT NOT NULL DEFAULT 0`: Fast denormalized counter atomically incremented in batch by the analytics worker.
- `qr_scan_count BIGINT NOT NULL DEFAULT 0`: Fast denormalized QR scan counter atomically incremented in batch so QR code listings never scan raw `click_events`.

### `link_daily_stats`
Pre-aggregated daily rollup table (`PRIMARY KEY (link_id, stat_date, channel)`) updated atomically alongside `click_events` inside `RecordClicksBatch`, enabling fast time-series, channel totals, and previous-period delta calculations without scanning raw click telemetry.

### `click_events`
Append-only telemetry table populated exclusively by the asynchronous analytics batch worker.
- `visitor_hash CHAR(64) NOT NULL`: Hex-encoded `HMAC-SHA256(ip|ua|UTC_date, IP_HASH_SALT)`. Raw client IP addresses are **never** stored.
- `referrer_host VARCHAR(255) NOT NULL DEFAULT 'direct'`: Normalized lowercase hostname (or `'direct'`).
- `country_code CHAR(2) NOT NULL DEFAULT 'XX'`: ISO-3166-1 alpha-2 from Cloudflare `CF-IPCountry` header (or `'XX'` when unknown).
- `device_type VARCHAR(16) NOT NULL DEFAULT 'desktop'`: `'mobile'`, `'desktop'`, `'tablet'`, or `'bot'`.

## 3. Index Strategy

| Table | Index | Purpose |
| :--- | :--- | :--- |
| `links` | `UNIQUE (short_code)` | Hot-path cold-cache redirect resolution & slug collision enforcement |
| `links` | `idx_links_created_at (created_at DESC)` | Default paginated inventory listing |
| `links` | `idx_links_owner_created_at (owner_id, created_at DESC)` | Multi-tenant user dashboard listings (Milestone 2+) |
| `links` | `idx_links_owner_archived_created (owner_id, is_archived, created_at DESC, id DESC)` | Keyset-paginated & filtered user dashboard listings at 10M+ links |
| `links` | `idx_links_workspace_owner_created (workspace_id, owner_id, is_archived, created_at DESC, id DESC)` | Workspace-scoped filtered link listings |
| `links` | `idx_links_domain_id (domain_id) WHERE domain_id IS NOT NULL` | Partial index for custom-domain filtered listings |
| `links` | `idx_links_expires_at (expires_at) WHERE expires_at IS NOT NULL` | Partial index for expired-link maintenance |
| `click_events` | `idx_click_events_link_clicked (link_id, clicked_at DESC)` | Fast 14d/30d per-link analytics time-series & breakdowns |
| `click_events` | `idx_click_events_link_channel_clicked (link_id, channel, clicked_at DESC)` | Channel-filtered (`link_click` / `qr_scan`) analytics breakdowns |
| `click_events` | `idx_click_events_clicked_at (clicked_at DESC)` | Fast live recent-events lookup (`ORDER BY clicked_at DESC LIMIT 15`) |
| `link_daily_stats` | `PRIMARY KEY (link_id, stat_date, channel)` & `idx_link_daily_stats_date_link (stat_date DESC, link_id)` | Pre-aggregated daily & channel rollup queries |
| `sessions` | `UNIQUE (refresh_token_hash)` & `idx_sessions_active_expires (expires_at) WHERE revoked_at IS NULL` | Refresh token rotation lookup & expired session cleanup |
| `api_keys` | `UNIQUE (key_hash)` | Constant-time API key lookup by SHA-256 hash |

## 4. Redis Keyspace Design (Cache-Only)

| Key Pattern | Value | TTL | Notes |
| :--- | :--- | :--- | :--- |
| `link:slug:{short_code}` | JSON `{id, destination_url, is_active, expires_at}` | `24h` (capped at `expires_at`) | Invalidated on `PATCH` and `DELETE` |
| `link:neg:{short_code}` | `"1"` | `60s` | Shields PostgreSQL from 404 slug-scan bursts |

## 5. Future Scaling Path

Beyond **50M rows** in `click_events`:
- Partition `click_events` by `RANGE (clicked_at)` monthly, keeping hot recent partitions in RAM and archiving older months to cold storage or object-store Parquet.
- Add a daily rollup table (`link_daily_stats`) updated alongside `click_events` batches so year-long charts never scan raw click logs.
