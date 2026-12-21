# WORKFLOW.md — Engineering Workflow & Operations

## 1. Milestone Lifecycle (10-Step Gate)

Every milestone follows this sequence before it may be marked complete:

1. Inspect the existing codebase and Git status.
2. Review `ARCHITECTURE.md`, `DATABASE_SCHEMA.md`, `API_SPEC.md`, and `MILESTONE_PLAN.md`.
3. Prepare a concise implementation plan.
4. Identify dependencies, risks, and rollback strategy.
5. Implement the smallest complete vertical slice.
6. Run automated checks (`gofmt`, `go vet`, `go build`, unit + integration tests).
7. Fix all failures without skipping tests.
8. Review security (OWASP, SSRF, secrets, authz, rate limits) and hot-path performance.
9. Update documentation & ADRs if any design contract changed.
10. Report completed work, exact test output, and remaining issues.

## 2. Local Development

### Start Infrastructure (Docker Desktop)
```powershell
docker compose up -d postgres redis
docker compose ps
```

### Run Backend Locally
```powershell
Copy-Item backend\.env.example backend\.env
cd backend
go run ./cmd/api
```
*(For zero-dependency local previews without Postgres/Redis running, set `STORAGE_DRIVER=memory` and `REDIS_ADDR=` in `backend/.env`.)*

### Run Verification Suite
```powershell
cd backend
go vet ./...
go build -o ../bin/ltl-api.exe ./cmd/api
go test -v -count=1 -cover ./...
```

### Run Live PostgreSQL 17 + Redis 7 Integration Tests
```powershell
$env:TEST_DATABASE_URL = "postgres://ltl_user:ltl_dev_password_change_me@localhost:5432/ltl_db?sslmode=disable"
$env:TEST_REDIS_ADDR = "localhost:6379"
cd backend
go test -v -count=1 ./tests/integration/...
```

## 3. Environment Configuration Matrix

| Variable | `development` | `staging` | `production` |
| :--- | :--- | :--- | :--- |
| `APP_ENV` | `development` | `staging` | `production` |
| `STORAGE_DRIVER` | `postgres` (or `memory`) | `postgres` | `postgres` |
| `AUTO_MIGRATE` | `true` | `true` (or CI job) | `false` (explicit deploy step preferred) |
| `DATABASE_URL` | local docker Postgres | managed Postgres (`sslmode=require`) | managed Postgres (`sslmode=require`) |
| `REDIS_ADDR` | `localhost:6379` | managed Redis TLS | managed Redis TLS cluster/HA |
| `IP_HASH_SALT` | dev placeholder | 32+ byte secret manager value | 32+ byte secret manager value |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:5173` | Vercel preview/staging origin | production web origin only |
| `TRUSTED_PROXIES` | `127.0.0.1,::1` | Cloudflare/LB CIDR ranges | Cloudflare/LB CIDR ranges |

## 4. Security & Performance Checklist per PR

- [ ] No hardcoded credentials, salts, or tokens anywhere in diff.
- [ ] All SQL statements use positional parameters (`$1`, `$2`, ...).
- [ ] `GET /:code` performs zero synchronous analytics writes.
- [ ] Redis failures gracefully degrade to PostgreSQL.
- [ ] New/modified endpoints match `API_SPEC.md` and return structured errors.
- [ ] CI passes with `-race`, PostgreSQL 17, and Redis 7 service containers.
