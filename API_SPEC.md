# API_SPEC.md — REST API Contract Specification

All JSON endpoints use `Content-Type: application/json`, return `X-Request-ID`, and use RFC 3339 UTC timestamps.

## 1. Canonical Error Envelope

Every `4xx` / `5xx` API response uses this uniform structure:

```json
{
  "error": {
    "code": "ALREADY_SHORT_LINK",
    "message": "Recursive shortening of ltl.sh links is blocked to prevent redirect loops.",
    "field": "destination_url",
    "request_id": "req_01J9E5Z7PQ",
    "timestamp": "2026-12-19T11:32:10Z"
  }
}
```

### Error Codes

| Code | HTTP Status | Description |
| :--- | :---: | :--- |
| `INVALID_JSON` | `400` | Malformed request body |
| `INVALID_ARG_LONG_URL` | `400` | Missing, malformed, or `> 2048`-char destination URL |
| `INVALID_ARG_SCHEME` | `400` | Non-`http`/`https` destination scheme |
| `ALREADY_SHORT_LINK` | `400` | Destination hostname matches a configured short domain |
| `SSRF_BLOCKED_HOST` | `400` | Loopback, private RFC 1918, link-local, metadata, or internal hostname |
| `FAILED_ABUSE_CHECK` | `400` | Destination hostname matched the AUP/abuse blocklist |
| `INVALID_ARG_KEYWORD` | `400` | Custom back-half failed `^[A-Za-z0-9_-]{3,32}$` |
| `RESERVED_SLUG` | `400` | Custom back-half conflicts with a reserved system route |
| `INVALID_EXPIRY` | `400` | Invalid `expires_in` or `expires_at` value |
| `KEYWORD_ALREADY_EXISTS` | `409` | Requested custom back-half is already claimed |
| `LINK_NOT_FOUND` | `404` | Short code or link ID does not exist |
| `LINK_INACTIVE_OR_EXPIRED` | `410` | Link is paused or past its `expires_at` timestamp |
| `QUOTA_EXCEEDED` | `402` | Monthly link, custom back-half, QR code, or custom domain plan quota exhausted |
| `SUBSCRIPTION_NOT_FOUND` | `402` | Organization subscription record is missing (entitlements fail closed; distinct from `500 INTERNAL_ERROR` DB failures) |
| `SUBSCRIPTION_INACTIVE` | `402` | Organization subscription status is not `active` or `trialing` |
| `RATE_LIMIT_EXCEEDED` | `429` | Client IP exceeded configured RPM bucket |
| `INTERNAL_ERROR` | `500` | Unexpected server failure (internal details logged, never returned) |

## 2. Public Redirect Endpoint (Milestone 1)

### `GET /:code`
Resolves `short_code` via Redis look-aside cache with graceful PostgreSQL fallback.
- **302 Found**:
  - `Location: <destination_url>`
  - `Cache-Control: private, max-age=0, no-cache`
  - `X-Cache-Status: HIT | MISS | BYPASS`
  - `X-Request-ID: <id>`
  - Enqueues click telemetry asynchronously (non-blocking).
- **404 Not Found**: Unknown slug (negative-cached for 60 s).
- **410 Gone**: Link is paused (`is_active = false`) or expired (`expires_at <= now`).

## 3. Link Management API (Milestone 1)

### `POST /api/v1/links`
Creates a new short link.
- **Request**:
```json
{
  "destination_url": "https://product.example.com/v2-release",
  "custom_slug": "launch27",
  "title": "Product Launch",
  "expires_in": "30d",
  "utm": {
    "utm_source": "newsletter",
    "utm_medium": "email",
    "utm_campaign": "q4_launch",
    "utm_term": ""
  }
}
```
(`custom_slug`, `title`, `expires_in` (`never|24h|7d|30d|90d`), `expires_at`, and `utm` are optional.)
- **Response `201 Created`**:
```json
{
  "id": "5b1f3b8c-1f2e-4c9d-9a4e-8e5c0a1b2c3d",
  "short_code": "launch27",
  "short_url": "http://localhost:8080/launch27",
  "destination_url": "https://product.example.com/v2-release?utm_campaign=q4_launch&utm_medium=email&utm_source=newsletter",
  "title": "Product Launch",
  "utm": {
    "utm_source": "newsletter",
    "utm_medium": "email",
    "utm_campaign": "q4_launch",
    "utm_term": ""
  },
  "is_active": true,
  "expires_at": "2027-01-18T11:30:00Z",
  "click_count": 0,
  "created_at": "2026-12-19T11:30:00Z",
  "updated_at": "2026-12-19T11:30:00Z"
}
```

### `GET /api/v1/links`
Lists links with filtering and pagination.
- Query params: `q` (search slug/destination/title), `status` (`all|active|paused|archived`), `has_utm` (`true|false`), `workspace_id`, `domain_id`, `tag`, `include_archived` (`true|false`), `limit` (default `25`, max `100`), `offset` (default `0`), `cursor` (optional opaque keyset cursor returned in `next_cursor` for `O(log N)` deep pagination; takes precedence over `offset`).
- **Response `200 OK`**:
```json
{
  "items": [ /* Link objects */ ],
  "total": 4,
  "limit": 25,
  "offset": 0,
  "next_cursor": "2026-12-19T11:30:00Z|5b1f3b8c-1f2e-4c9d-9a4e-8e5c0a1b2c3d"
}
```
(`next_cursor` is omitted when there are no further pages.)

### `GET /api/v1/links/:id`
Returns a single link object (`200 OK` or `404 Not Found`).

### `PATCH /api/v1/links/:id`
Updates `destination_url`, `title`, `is_active`, `expires_in`/`expires_at`, or `utm`. Invalidates Redis cache synchronously after committing to PostgreSQL.

### `DELETE /api/v1/links/:id`
Deletes the link (cascading `click_events`), invalidates Redis cache synchronously, and returns `204 No Content`.

## 4. Analytics API (Milestone 1)

### `GET /api/v1/links/:id/analytics?days=14`
Query param `days` (`1..90`, default `14`).
- **Response `200 OK`**:
```json
{
  "link_id": "5b1f3b8c-1f2e-4c9d-9a4e-8e5c0a1b2c3d",
  "short_code": "launch27",
  "days": 14,
  "total_clicks": 1284,
  "unique_visitors": 912,
  "daily": [
    { "date": "2026-12-19", "clicks": 142, "unique_visitors": 103 }
  ],
  "top_referrers": [
    { "name": "t.co", "count": 540 }
  ],
  "top_countries": [
    { "name": "US", "count": 480 }
  ],
  "devices": [
    { "name": "mobile", "count": 720 }
  ]
}
```

## 5. Operational Endpoints (Milestone 1)

- `GET /health/live` — Liveness probe (`200 OK {"status":"ok"}`).
- `GET /health/ready` — Readiness probe verifying PostgreSQL connectivity (reports Redis status as `"ok"|"degraded"|"disabled"` without failing readiness if Redis is down, since PostgreSQL fallback keeps redirects healthy).
- `GET /metrics` — Prometheus text exposition metrics (`ltl_redirects_total`, `ltl_cache_hits_total`, `ltl_cache_misses_total`, `ltl_cache_errors_total`, `ltl_analytics_enqueued_total`, `ltl_analytics_flushed_total`, `ltl_analytics_dropped_total`, `ltl_http_requests_total`).

## 6. Auth & API Keys Contracts (Implemented — Milestone 2)

- `POST /api/v1/auth/register` — Email/password registration (Argon2id hash, min 10-char password), sets `HttpOnly; SameSite=Lax` `ltl_refresh_token` cookie, returns `201 Created` + 15-min HS256 JWT.
- `POST /api/v1/auth/login` — Verifies Argon2id hash, sets rotating `HttpOnly` refresh cookie, returns `200 OK` + JWT.
- `POST /api/v1/auth/refresh` — Rotates refresh token and issues new access JWT; replaying a previously rotated token revokes all active user sessions.
- `POST /api/v1/auth/logout` — Revokes refresh session and clears cookie (`204 No Content`).
- `GET /api/v1/auth/me` — Current authenticated user profile (`200 OK`).
- `POST /api/v1/api-keys` — JWT-only; creates scoped `ltl_live_...` API key (`links:read`, `links:write`, `analytics:read`; plaintext returned once; SHA-256 stored).
- `GET /api/v1/api-keys` — JWT-only; lists active/revoked keys (prefix + metadata only).
- `DELETE /api/v1/api-keys/:id` — JWT-only; revokes an API key (`204 No Content`).

> Anonymous `POST /api/v1/links` requests remain supported under a stricter IP rate limit (`RATE_LIMIT_ANON_WRITE_RPM`), require `bot_token` when `TURNSTILE_SECRET_KEY` is configured, and are capped to a maximum 7-day expiration (`ANON_LINK_MAX_TTL_DAYS`). All link management (`GET`/`PATCH`/`DELETE /api/v1/links*`) and analytics endpoints require authentication and enforce tenant ownership (returning `404` on cross-tenant access).
>
> **Internal Workspace Mode (`INTERNAL_AUTH_ENABLED=true`, opt-in, default `false`):** For trusted internal-only deployments, enabling `INTERNAL_AUTH_ENABLED=true` idempotently provisions a default internal user (`INTERNAL_USER_EMAIL`, default `internal@relay.local`) and shared internal workspace (`enterprise` operational entitlements) at startup, and authenticates API requests that omit an `Authorization` header as that internal principal. Explicit `Authorization: Bearer ...` headers (JWTs or scoped `ltl_live_` API keys) are still strictly validated and scope-enforced.
