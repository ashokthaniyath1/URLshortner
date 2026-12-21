# MILESTONE_PLAN.md — Roadmap, Assumptions & Decisions

## Milestones

| Milestone | Scope | Status | Acceptance Gate |
| :--- | :--- | :---: | :--- |
| **M0 — Foundation & Architecture** | Repo structure, `AGENTS.md`, `ARCHITECTURE.md`, `DATABASE_SCHEMA.md`, `API_SPEC.md`, `WORKFLOW.md`, `docker-compose.yml`, GitHub Actions CI | **Done** | All docs & CI config committed |
| **M1 — Core Go Service & Redirect Engine** | Embedded SQL migrations, URL/SSRF/loop/abuse/slug validator, Base62 generator, Postgres + Memory repos, Redis look-aside + neg cache, non-blocking analytics batch worker, Gin REST APIs, `GET /:code`, probes, `/metrics`, rate limiting | **Done** *(live Docker PG test pending daemon start)* | `gofmt`, `go vet`, `go build`, unit/HTTP tests pass |
| **M2 — Auth, Sessions & Scoped API Keys** | Argon2id user registration/login, JWT + rotating `HttpOnly` refresh cookies (with replay detection), SHA-256 `ltl_live_...` API keys with scopes, per-tenant ownership enforcement, bot-checked rate-limited 7-day anonymous links | **Done** | Auth, RBAC, replay-detection, tenant-isolation, and anonymous-link tests pass |
| **M3 — React + TS + Vite Frontend (Vercel)** | Full dashboard SPA matching `API_SPEC.md` (anonymous 7-day quick shortener, email/password auth with `HttpOnly` refresh rotation, UTM campaign builder, link inventory, click analytics charts, scoped API keys, `vercel.json`) | **Done** | `tsc --noEmit`, Vitest (7/7), and `vite build` pass; CI job added |
| **M4 — Tenancy, Quotas, Custom Domains & Redirect Split** | `000002` migration (`organizations`, `workspaces`, `memberships`, `subscriptions`, `usage_counters`, `custom_domains`, `tags`, link archiving), monthly quota enforcement (`402 QUOTA_EXCEEDED`), DNS TXT/CNAME domain verification, standalone `cmd/redirect` binary with `Host+slug` Redis caching, React Workspace/Quota/Domains/Tags/Archive UI | **Implemented** *(pending local `go test` / `npm test` run)* | Multi-tenant isolation, quota `402`, custom-domain Host routing, and `cmd/redirect` tests pass |
| **M5 — Dynamic QR Codes & Bulk CSV Upload** | Server-side SVG/PNG QR endpoint (`ETag` cached) + 2-step QR wizard UI, `PG SKIP LOCKED` bulk CSV upload jobs for links & QR codes, multi-email profile settings | Pending | QR scan attribution (`?r=qr`), SVG/PNG tests, and 1,000-row CSV job tests pass |
| **M6 — Link-in-Bio Pages & Dynamic Routing** | `bio_pages` + `bio_page_blocks` builder & public `/p/:slug`, ordered `link_routing_rules` (geo/device/OS/schedule) evaluated in `cmd/redirect` | Pending | Rule priority tests and `/p/:slug` cached render pass |
| **M7 — Campaigns, Deep Analytics & Webhooks** | Multi-channel campaigns, `link_daily_stats` rollup worker, CSV export, signed outbound webhooks with retry & SSRF defense | Pending | Rollup accuracy and signed webhook delivery tests pass |
| **M8 — Billing, Security Hardening & Launch** | Stripe plan sync, TOTP 2FA, Audit Logs, SAR export, MCP server, multi-stage Dockerfiles, `k6` load test (`≥ 2,000 req/s` warm redirects) | Pending | Clean staging soak test & rollback drill verified |

## Technical Assumptions

1. **Short Domain Separation**: In production, redirects live on a dedicated short domain (e.g., `ltl.sh`), the Go API on `api.ltl.sh`, and the React SPA on Vercel (`app.ltl.sh`). Locally, a single Go process serves both `/api/v1/*` and `/:code` on `http://localhost:8080`.
2. **Traffic Shape**: MVP targets up to 10M redirects/month (~4 req/s average, spikes to 1,000+ req/s). A single Go modular monolith with Redis 7 look-aside cache handles this comfortably without microservices or Kafka.
3. **Click Analytics Durability**: Losing up to ~1 second of in-memory buffered click events on an unclean `SIGKILL` is acceptable; graceful `SIGTERM` drains the entire buffer before exit.
4. **Local Test Runtime**: On Windows without GCC, local `go test` runs with `CGO_ENABLED=0` (without `-race`), while `.github/workflows/ci.yml` executes `go test -race` on `ubuntu-latest` against real PostgreSQL 17 and Redis 7 containers.

## Resolved Decisions

- **Repository Location**: `C:\Users\ashok\make-the-link-little` (approved because `c:\make the link little` is OS-restricted to `NT AUTHORITY\SYSTEM`).
- **Redirect Status Code**: `302 Found` with `Cache-Control: private, max-age=0, no-cache` so analytics remain accurate and destination edits/pauses propagate instantly.
- **Bitly REA Lessons Adopted**: Recursive short-domain loop rejection (`ALREADY_SHORT_LINK`), synchronous abuse check on creation only, strict `[A-Za-z0-9_-]{3,32}` back-half validation, reserved route prefix protection, and first-class UTM campaign parameters.

- **Anonymous Link Creation Policy (Resolved in M2)**: Allowed with a stricter IP rate limit (`RATE_LIMIT_ANON_WRITE_RPM=10`), pluggable Cloudflare Turnstile bot check (`TURNSTILE_SECRET_KEY`), and an automatic **7-day maximum expiration** (`ANON_LINK_MAX_TTL_DAYS=7`) unless signed in.
- **Auth Providers (Resolved in M2)**: Email + password (Argon2id) shipped in Milestone 2; Google OAuth deferred to a future milestone.

## Open Decisions for Review (Before M3 / M4)

1. **QR Code Format & Storage (M4)**: Generate dynamic SVG/PNG on-the-fly with HTTP edge caching (`ETag`), or store custom-styled assets in object storage (R2/S3)?
2. **Production Hosting Target for Go API (M5)**: Container platform (Fly.io, Render, Railway, Cloud Run, or Kubernetes/AKS) paired with managed PostgreSQL & Redis.
