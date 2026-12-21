# `relay.` — Complete Feature-by-Feature Master Plan

> **Product**: `relay.` (`relay.link`) — Enterprise URL Management & Link Analytics Platform  
> **Architecture**: React + TypeScript + Vite + Tailwind (Vercel) · Go + Gin split `cmd/api` & `cmd/redirect` · PostgreSQL 17 (source of truth) · Redis 7 (cache-only) · Cloudflare DNS/CDN *(no Kafka, Kubernetes, or Rust)*  
> **Design System**: CRED-inspired monochrome editorial minimalism (`#FAFAFA` / `#FFFFFF` / `#111111` / `#858585`, sharp corners, 1px `#E5E5E5` hairlines)

---

## Feature Parity Overview (All 12 Modules)

| # | Module (Sidebar / Surface) | Status | Target Milestone |
|---|---|---|---|
| **01** | **App Shell, Collapsible Sidebar & Global Search** | Implementing | **M5** |
| **02** | **Home Workspace & Quick-Create Hub** | Implementing | **M5** |
| **03** | **Links: Destination Edit, Tags, Archive & Bulk CSV** | Implementing (Edit + CSV) | **M5** |
| **04** | **Dynamic QR Codes Studio & Scan Attribution** | Implementing (DB + `?r=qr`) | **M5** |
| **05** | **Link-in-Bio Pages (Block Editor & Public Host)** | Planned | **M6** |
| **06** | **UTM Campaigns & Attribution Grouping** | Planned | **M6** |
| **07** | **Custom Branded Domains (DNS TXT/CNAME + Edge)** | Implemented (M4) | **M4 / M7** |
| **08** | **Modular Analytics Dashboard (7-Widget Grid)** | Partial (per-link charts) | **M7** |
| **09** | **Integrations Marketplace & Signed Webhooks** | Planned | **M8** |
| **10** | **Settings: Profile, Orgs, Teams, RBAC & Billing** | Partial (Billing/Usage in M5) | **M8** |
| **11** | **Developer API Keys (Step-Up Auth) & OAuth Apps** | Partial (scoped keys live) | **M8** |
| **12** | **Relay Assist (AI Link & Analytics Drawer)** | Planned | **M9** |

---

## Milestone 5 — Active Scope
- **Migration `000003_qr_and_bulk_jobs`**: `qr_codes`, `bulk_upload_jobs`, and `click_events.channel` (`link_click` vs `qr_scan`).
- **Backend**: `QRRepository` (memory + postgres), `QRService` (QR CRUD, Free-tier quota enforcement, dynamic destination editing, Bulk CSV parser/processor), `QRHandler`, `?r=qr` scan attribution in `handler.Redirect`.
- **Frontend**: `AppSidebar` + top bar workspace shell, `HomePanel`, `EditLinkModal`, `BulkUploadModal`, persisted `QRCodePanel` studio, `SettingsPanel` (Profile, Billing & Usage progress bars, API Keys, Bulk Upload), and roadmap previews for `Pages`, `Campaigns`, and `Integrations`.

## Subsequent Milestones
- **M6**: Link-in-Bio Pages (`landing_pages`, `page_blocks`, `/p/:slug` Redis-cached renderer) & UTM Campaigns (`campaigns`, `campaign_links`).
- **M7**: Full 7-widget Modular Analytics Dashboard (KPIs, Device Donut, Over-time dual-series Line, Referrer Bar, sortable Country Table, Choropleth World Map, CSV/PDF export) & domain dropdown inside Shortener/QR.
- **M8**: Team Invites/RBAC, Audit Logs, HMAC-SHA256 outbound Webhooks with retries, Step-up password verification on API key generation, Monthly API Request metering (`1,000/mo` Free), and OAuth 2.0 App Registration.
- **M9**: Relay Assist AI workflow drawer, load testing (`cmd/redirect` p99 < 10 ms), Cloudflare/Vercel production deployment checklists.
