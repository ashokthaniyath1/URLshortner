# Bitly Parity Reconstruction Blueprint — Make The Link Little

> Mirror of the approved architectural blueprint artifact (`bitly_parity_blueprint.md`), stored in-repo alongside `ARCHITECTURE.md`, `DATABASE_SCHEMA.md`, `API_SPEC.md`, and `MILESTONE_PLAN.md`.
> See the full interactive artifact or `docs/BITLY_PARITY_BLUEPRINT.md` for Deliverables A–I.

## Quick Reference — Verified REA Evidence (`app.bitly.com/Bqcl5cDTWY1/home`)
- **Workspace Hierarchy**: Organization (`Oqcl5W5KG7m`) → Group/Workspace (`Bqcl5cDTWY1`) → Assets (`links`, `qrcodes`, `launchpads`, `analytics`, `campaigns`, `custom-domains`).
- **BFF Architecture**: Same-origin `/proxy/v4/*` proxy with `x-xsrftoken` + `x-bitly-client` + `/proxy/v4/private/decide` entitlement checks.
- **Target Evolution (Preserving Go + Gin + PostgreSQL 17 + Redis 7 + Vercel + Cloudflare)**:
  - **M4**: Multi-tenancy (`organizations`, `workspaces`, RBAC), Quotas, BYO Custom Domains (Cloudflare for SaaS), and `cmd/redirect` binary separation.
  - **M5**: Dynamic QR Codes (2-step wizard, SVG/PNG renderer) + Async Bulk CSV Upload (`PG SKIP LOCKED` workers).
  - **M6**: Link-in-Bio Landing Pages (`bio_pages`) + Ordered Dynamic Routing Rules (geo/device/OS/schedule).
  - **M7**: Multi-channel Campaigns, Deep Analytics (`link_daily_stats` rollups, CSV export), and Signed Outbound Webhooks.
  - **M8**: Stripe Billing & Entitlements, 2FA/Audit Logs/SAR Export, OAuth2 Apps & MCP Server.
  - **M9**: Enterprise SSO (SAML/OIDC), Mobile Deep Links, AI Assist.
