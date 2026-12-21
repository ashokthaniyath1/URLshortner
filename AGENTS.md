# AGENTS.md — Engineering Rules & Agent Operating Manual

Welcome to **Make The Link Little**, a production URL-shortening and link-management platform built to scale from MVP to tens of millions of redirects per month.

## Mandatory Reading Order

Before implementing or modifying any feature, read these documents in order:

1. `ARCHITECTURE.md` — system topology, hot-path invariants, security posture, and ADRs.
2. `DATABASE_SCHEMA.md` — PostgreSQL source-of-truth schema, indexes, and migration rules.
3. `API_SPEC.md` — contract-first REST endpoints, redirect behavior, and structured error envelope.
4. `WORKFLOW.md` — milestone lifecycle, local commands, test gates, and environment matrix.
5. `MILESTONE_PLAN.md` — milestone order, acceptance criteria, assumptions, and open decisions.

## Non-Negotiable Engineering Invariants

1. **Never block redirects on analytics processing.** `GET /:code` must return `302 Found` immediately after resolving the destination URL and enqueue click telemetry via a non-blocking buffered channel (`select { case ch <- evt: default: metrics.IncAnalyticsDropped() }`).
2. **Redis is a cache, never the source of truth.** All link mutations commit to PostgreSQL first. Redis reads carry a tight timeout (default 50 ms) and degrade gracefully to PostgreSQL on any error or outage.
3. **Never hardcode credentials or secrets.** All connection strings, salts, signing keys, and allowlists come exclusively from environment variables. Only sanitized `.env.example` files may be committed.
4. **Contract-first APIs.** Update `API_SPEC.md` before changing request/response shapes or adding endpoints consumed by the frontend.
5. **Parameterized SQL & versioned migrations only.** Never interpolate untrusted values into SQL strings. Every schema change requires paired `.up.sql` and `.down.sql` migrations under `backend/migrations/`.
6. **Structured error handling.** Return the canonical JSON error envelope (`{"error":{"code","message","field","request_id","timestamp"}}`) and never leak stack traces, SQL errors, or internal host details to clients.
7. **Validate all external inputs.** Reject invalid URL schemes, oversized URLs (`> 2048` chars), recursive short-domain loops (`SHORT_DOMAINS`), private/loopback/metadata SSRF hosts, blocked abuse hosts, malformed back-halves, and reserved system slugs.
8. **Avoid unnecessary microservices.** Keep the backend as a clean, modular Go monolith (`cmd/api` + `internal/*`). Do not introduce separate services, Kafka, or Rust without an explicit approved ADR backed by measured bottlenecks.
9. **Observability on critical operations.** Attach `X-Request-ID`, emit structured JSON logs (`log/slog`), expose `/health/live`, `/health/ready`, and Prometheus `/metrics`.
10. **Tested means complete.** Never mark a milestone or feature complete merely because code was generated. Run `go vet`, `go build`, and automated unit/integration tests and fix all failures before reporting completion.

## Repository Layout

```text
.
├── .github/workflows/ci.yml      # CI with Go -race + Postgres 17 + Redis 7 services
├── backend/
│   ├── cmd/api/                  # Server entrypoint & graceful shutdown wiring
│   ├── internal/
│   │   ├── apperror/             # Typed application errors & HTTP status mapping
│   │   ├── config/               # Environment-driven configuration & validation
│   │   ├── domain/               # Core entities and DTOs
│   │   ├── validator/            # URL, SSRF, loop, abuse, UTM & slug validation
│   │   ├── shortcode/            # Cryptographic Base62 code generator
│   │   ├── repository/           # Storage interfaces + postgres/ and memory/ impls
│   │   ├── cache/                # Cache interface + redis/ look-aside impl
│   │   ├── analytics/            # Non-blocking channel tracker & batch flush worker
│   │   ├── service/              # Link & analytics business orchestration
│   │   ├── handler/              # Gin HTTP handlers & router wiring
│   │   ├── middleware/           # RequestID, Logging, Recovery, Security, CORS, RateLimit
│   │   └── observability/        # Prometheus-format metrics registry
│   ├── migrations/               # Embedded paired SQL migrations
│   └── tests/integration/        # Live PostgreSQL + Redis integration tests
├── frontend/                     # React + TypeScript + Vite + Tailwind (Milestone 3)
├── infra/                        # Docker & Cloudflare configs
└── docs/adr/                     # Architecture Decision Records
```
