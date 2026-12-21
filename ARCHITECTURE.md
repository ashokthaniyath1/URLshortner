# ARCHITECTURE.md — System Architecture & Decisions

## 1. Objective & Scale Envelope

**Make The Link Little** is an independent URL-shortening and link-management platform engineered to start simple and scale smoothly from MVP to **10M+ redirects/month** (~4 req/s average, **1,000+ req/s bursts**).

| Metric | Target |
| :--- | :--- |
| Warm Redirect Latency (`GET /:code`) | `< 5 ms` p99 at origin (Redis HIT) |
| Cold Redirect Latency (`GET /:code`) | `< 20 ms` p99 at origin (PostgreSQL fallback) |
| Availability During Redis Outage | 100% graceful fallback to PostgreSQL |
| Analytics Impact on Redirect Path | `0 ms` synchronous blocking (`select/default` enqueue) |
| Short-Code Keyspace | 7-char Base62 ($62^7 \approx 3.52 \times 10^{12}$ codes) |

## 2. High-Level Component Topology

```mermaid
flowchart TD
    Client["Browser / Mobile / API Client"] --> CF["Cloudflare Edge (DNS, TLS, WAF, DDoS)"]
    CF -->|"App UI (SPA)"| Vercel["Vercel (React + TypeScript + Vite + Tailwind)"]
    CF -->|"API & Redirects"| API["Go + Gin Modular Monolith (cmd/api)"]

    Vercel -->|"HTTPS /api/v1/*"| API

    subgraph Backend["Go Service Internals"]
        API --> MW["Middleware (RequestID, Logs, Security, CORS, RateLimit)"]
        MW --> Handler["HTTP Handlers (Links, Redirect, Analytics, Probes)"]
        Handler --> Service["Link & Analytics Service"]
        Service --> Validator["URL / SSRF / Loop / Abuse / Slug Validator"]
        Service --> Cache["Redis Look-Aside Cache (50ms timeout)"]
        Service --> Repo["PostgreSQL Repository (pgxpool)"]
        Handler -.->|"Non-blocking chan (cap 4096)"| Worker["Analytics Batch Worker"]
        Worker -->|"Batch INSERT + Rollup"| Repo
    end

    Cache --> Redis[("Redis 7 (allkeys-lru cache-only)")]
    Repo --> PG[("PostgreSQL 17 (Source of Truth)")]
```

## 3. Redirect Hot Path (`GET /:code`)

Lessons incorporated from our REA reverse-engineering study of Bitly (`bitly.com`) ensure fast, abuse-resistant creation and ultra-lightweight redirects:

```mermaid
sequenceDiagram
    participant C as Client
    participant H as Gin Handler
    participant S as LinkService
    participant R as Redis 7 (50ms cap)
    participant P as PostgreSQL 17
    participant W as Analytics Worker

    C->>H: GET /:code
    H->>S: ResolveSlug(ctx, code)
    S->>R: GET link:slug:{code} / link:neg:{code}
    alt Redis HIT (active)
        R-->>S: CachedLink
    else Redis NEG_HIT
        R-->>S: NotFound sentinel
        S-->>H: ErrLinkNotFound (404)
    else Redis MISS or Redis Error
        S->>P: SELECT ... FROM links WHERE short_code = $1
        alt Found
            P-->>S: Link row
            S->>R: SET link:slug:{code} (TTL <= 24h, fire-and-ignore err)
        else Not Found
            P-->>S: pgx.ErrNoRows
            S->>R: SET link:neg:{code} (TTL 60s)
            S-->>H: ErrLinkNotFound (404)
        end
    end
    H->>H: Check IsActive && !IsExpired (else 410 Gone)
    H--)W: Enqueue ClickEvent (non-blocking select/default)
    H-->>C: 302 Found (Location, Cache-Control: private, max-age=0, no-cache)
    Note over W,P: Flushes every 100 events or 1000ms in a single tx
```

## 4. Security & Privacy Architecture

1. **Creation-Time SSRF & Loop Defense**:
   - Only `http://` and `https://` schemes permitted; max length `2048` characters.
   - Blocks recursive shortening of configured `SHORT_DOMAINS` (mirrors Bitly's `ALREADY_A_BITLY_LINK` guard).
   - Blocks `localhost`, `*.local`, `*.internal`, RFC 1918 private networks (`10/8`, `172.16/12`, `192.168/16`), loopback (`127/8`, `::1`), link-local / cloud metadata (`169.254/16`, `fe80::/10`), CGNAT (`100.64/10`), and `0/8`.
   - Checks configurable `ABUSE_BLOCKED_HOSTS` denylist synchronously on link creation (never on redirect).
2. **Custom Back-Half & Namespace Protection**:
   - Regex enforced: `^[A-Za-z0-9_-]{3,32}$`.
   - Reserved system prefixes (`api`, `health`, `metrics`, `admin`, `login`, `register`, `dashboard`, `a`, `data`, `sso`, `static`, `assets`, `favicon.ico`, `robots.txt`) cannot be claimed.
3. **Privacy-Preserving Analytics**:
   - Raw client IPs are **never** stored in PostgreSQL.
   - Uniqueness uses `HMAC-SHA256(ip + "|" + userAgent + "|" + YYYY-MM-DD, IP_HASH_SALT)` so daily unique visitor counts work accurately without persisting PII.
4. **Authentication & API Keys (Milestone 2)**:
   - Passwords hashed with Argon2id.
   - Short-lived JWT access tokens + rotating refresh tokens in `HttpOnly; Secure; SameSite=Lax` cookies.
   - API keys (`ltl_live_...`) stored solely as SHA-256 hashes with explicit scopes.
5. **HTTP Hardening**:
   - Strict CORS allowlist, per-IP token-bucket rate limits (separate write vs read budgets), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin`.

## 5. Key Architecture Decision Records (ADRs)

| ADR | Decision | Rationale | Trade-off |
| :--- | :--- | :--- | :--- |
| **ADR-001** | **Modular Monolith in Go/Gin** | Keeps deployment, testing, and refactoring simple while handling 10M+ redirects/month on modest hardware. | Must enforce clean package boundaries (`handler -> service -> repository/cache`) to keep extraction easy later. |
| **ADR-002** | **`302 Found` + `Cache-Control: private, max-age=0, no-cache`** | Prevents browsers from permanently caching redirects (unlike `301`), keeping click analytics accurate and allowing destination edits / link pausing to take effect immediately. | Slightly higher origin traffic vs `301`, offset by Redis caching and fast Go execution. |
| **ADR-003** | **Redis 7 Look-Aside Cache Only (`allkeys-lru`)** | Eliminates SPOF risk; losing Redis only increases latency to PostgreSQL read speed without losing data. | Mutations must explicitly call `Invalidate(ctx, shortCode)` after committing to PostgreSQL. |
| **ADR-004** | **Go Buffered Channel + Batch Worker** | Zero external broker ops burden (no Kafka/RabbitMQ) for MVP-to-10M scale; bounded memory with graceful shutdown drain. | Under extreme crash (SIGKILL), un-flushed in-memory events (≤ 1 s) can be lost; acceptable for click telemetry. |
| **ADR-005** | **Embedded SQL Migrations** | Migrations travel inside the compiled Go binary (`//go:embed`) ensuring dev, staging, prod, and CI apply identical SQL. | Complex zero-downtime multi-step migrations require careful backward-compatible SQL discipline. |
| **ADR-006** | **Separate `backend/` Go Service & `frontend/` Vercel SPA** | Independent deploy pipelines, clean CORS contract, edge static delivery on Vercel, horizontal container scaling for Go. | Requires explicit `API_SPEC.md` contract alignment and CORS configuration across environments. |
