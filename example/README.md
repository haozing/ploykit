# ploykit example product

Sample product built on the ploykit framework: Go backend + React SSR frontend,
delivered as a single binary. It demonstrates end-to-end wiring of every
framework business domain (identity / workspace / billing / quota / admin /
notify / audit / analytics / webhooks / schedule / settings), the cross-cutting
layer (authz) and platform packages; it is both the starting template for new
products and the vehicle for framework regression tests.

Prerequisites: Go, Node.js (frontend build), Docker (Postgres 16).

## Development mode (frontend hot reload)

```bash
# Terminal 1: start the database (first run only)
make db-up

# Terminal 2: start the Go backend (:8080)
make backend

# Terminal 3: start the frontend hot-reload server (:5173, proxies API to :8080)
make frontend
```

Open http://localhost:5173 to develop. Frontend edits apply instantly (hot
reload); restart terminal 2 after backend edits.

## Production mode (single binary)

```bash
make build    # vite build → prerender → embed → go build → app.exe
./app.exe     # open http://localhost:8080
```

## Tests

```bash
# Repository root (full framework + example verification; DB integration tests
# auto-skip when no database is configured)
make verify

# Full tests with Postgres
make -C example db-up
make test-db

# Frontend component tests
make verify-ui

# API contract check (docs/openapi.yaml ↔ route registration)
python tools/check_api.py
```

## Sensitive operations and step-up (two paths, ADR 0011/0013)

example demonstrates both step-up paths, **mounting only one per operation**
(double mounting = a double challenge the user can never clear):

- **Computed (strong profile)**: `workspace.delete` /
  `workspace.transfer_ownership` / `token.create` (PAT creation, AAL2: requires
  both password and MFA freshness) go through the operation catalog evaluator in
  `internal/authorization` — closed-set catalog + route resolver + in-transaction
  facts. A challenge is projected to 403 `E_REAUTH_REQUIRED`; the client completes
  verification according to `details.factor` (`password` → `POST
  /auth/confirm-password`; `mfa` → `POST /auth/verify-mfa`) and retries the
  original request.
- **Static route-level (simple profile)**: role/permission
  settings/reset routes still use `webx.RequireRecentAuth(15m)` (the window is
  product policy, passed explicitly at each mount site).
- MFA (TOTP + one-time backup codes) endpoints: `POST /auth/mfa/enroll|enable|disable|
  regenerate-backup-codes`, `GET /auth/mfa/status`, `POST /auth/verify-mfa`.
  The secret is sealed via sealx — registration is rejected when
  `PLOYKIT_SEAL_KEY` is unset (capability absent rather than degraded); MFA
  settings changes (disable / regenerate) are guarded by password step-up.

## Environment variables

| Variable | Default | Description |
|---|---|---|
| DATABASE_URL | postgres://pk:pk@localhost:5432/pk | PostgreSQL |
| AUTH_SECRET | dev-pepper | Verification-code HMAC |
| DEV_CODE | 000000 | Dev universal code (leave empty in production) |
| RESEND_API_KEY / RESEND_FROM | empty | Resend HTTP email channel (takes precedence over SMTP): enabled only when both are present; can also be configured in the admin "System" page (`settings.RegisterKeys` registers keys; API key sealed to DB; restart required after change) |
| WEBHOOK_ALLOW_PRIVATE_TARGET | off | Dev only: allow private/loopback webhook targets (needed for local receiver E2E; keep off in production to prevent SSRF) |
| DEV_DEBUG_POOL | off | Dev only: unauthenticated /debug/pool (default requires platform admin; never enable in production) |
| AUDIT_RETENTION_MONTHS | 12 | audit_event partition retention months (ADR 0009: compliance customary floor of 12; industries with longer obligations raise it, never lower) |
| ANALYTICS_RETENTION_MONTHS | 12 | analytics_event partition retention months (analytics has no retention obligation; may be lowered to 6 or shorter) |
| PUBLIC_BASE_URL | empty | Absolute origin of the public site (e.g. https://example.com). When unset, /sitemap.xml is not mounted (robots.txt still served without a Sitemap line) — a placeholder domain is worse than no domain |
| SITEMAP_SHARD_SIZE | 0 | When >0, /sitemap.xml emits a `<sitemapindex>` once the URL count exceeds this value; shards mount at `/sitemaps/sitemap-<n>.xml` (default prefix `/sitemaps`); 0 keeps the single-file `<urlset>` (zero-value behavior byte-for-byte unchanged) |
| SITEMAP_CACHE_TTL | 0 | With a positive Go duration (e.g. `30s`/`5m`), caches the shared sitemap base snapshot and per-shard materialized results (`/sitemap.xml` and shards share the same service/cache); 0 (default) generates per request. Invalid/negative values warn and fall back to 0 |
| PLOYKIT_METRICS_ENABLED | true | Master switch for /metrics (`false` disables entirely). Public-surface traffic counters (bot×tier×status) are exported via /metrics; no separate switch |
| PLOYKIT_METRICS_PATH / PLOYKIT_METRICS_TOKEN | /metrics / empty | Metrics endpoint path and optional bearer gate (wrong token answers 404) |
| AUTH_MAX_FAILURES_PER_IP | empty (off) | Cross-account per-IP login failure ceiling (failures within a 15-minute window): catches "one password sprayed across many accounts", which single-account limiting cannot see. **Enable only after `TRUSTED_PROXIES` is configured** — with untrusted proxies every visitor shares one fingerprint and enabling it locks out logins site-wide. Explicitly setting 0 is equivalent to off (envInt rejects 0, warns and falls back to default) |

## AI content (content domain, sample collection: blog)

Content capability is provided by the optional framework domain `content` (ADR
0019): example declares a single collection `blog` (`Key: blog`, `BasePath:
/blog`, `PageSize: 12`, `Tags: true`, `MultiLang` enabled); public pages/routes/
301s/multi-language/tags and AI ingest are handled by the framework domain. AI
ingests Markdown drafts over REST; a platform admin reviews them in
`/admin/blog` (render preview + light edits) and publishes; public pages are
SSR at request time via renderx. There is no rich-text editor/media library: AI
submits Markdown directly, images go through the asset upload endpoint.

- **Tables and migrations**: new tables are created by framework migration `056`
  (`content_entry` / `content_redirect`); example's `1004`/`1016` remain only as
  historical old-blog migrations — new code no longer reads/writes `blog_post`,
  and new databases rely on 056.
- **Ingest**: `POST /api/content/blog/ingest` (`{collection}` comes from the
  path; example's collection is fixed to `blog`), **platform admin** only (PATs
  inherit their owner's admin flag); a PAT's `content:write` scope is only a
  second narrowing layer, not authorization. Non-admin service accounts are
  allowed only via explicit `CONTENT_INGEST_USER_IDS=<userID,...>` (legacy name
  `BLOG_INGEST_USER_IDS` still accepted). For `Content-Type: text/markdown` the
  body is YAML front matter + Markdown; for `application/json` it is
  `{"front": {...}, "content": "..."}`.
- **Images**: `POST /api/content/blog/assets` (same authorization; multipart
  `file`; ≤3MB; jpeg/png/webp/gif); the returned `url` can be written directly
  into Markdown/cover.
- **Review/publish**: `/admin/blog` (platform admin; admin API is
  `/api/content/blog/admin/{config,entries,entries/{id},preview,assets}`, entries
  edited by UUID, frontend route `/admin/blog/edit/:id`). Publish/unpublish/
  delete fires `OnChanged` to invalidate renderx cache (and optionally push
  IndexNow); published entries **cannot be overwritten by ingest** (409
  `E_ALREADY_PUBLISHED`) — unpublish in the admin console first, or edit there.
- **Multi-language**: `lang` is normalized to the `zh-CN` form (`zh-cn` never
  creates a second language); the default language comes from
  `CONTENT_DEFAULT_LANG` (legacy `BLOG_DEFAULT_LANG`, falling back to site
  language `SITE_LANG`, then `zh-CN`); **do not change the default language after
  first deploy** (changing it requires a data migration). Default-language paths
  are `/blog`, `/blog/:slug`, `/blog/tag/:tag`; other languages use
  `/blog/lang/:lang/...`. `translation_key` groups translations and generates
  hreflang.
- **Feeds**: `GET /blog/feed.xml` (RSS 2.0), `GET /blog/feed.json` (JSON Feed
  1.1), plus `/blog/lang/{lang}/feed.xml` and `/blog/lang/{lang}/feed.json` for
  other languages; published entries only (newest first, capped at
  `content.DefaultFeedLimit`), with `Cache-Control: max-age=60`.
- **Sitemap**: `/sitemap.xml` emits `hreflang` translation alternates for detail
  pages (including `x-default` for the default-language URL); when
  `SITEMAP_SHARD_SIZE>0`, shards mount at `/sitemaps/sitemap-<n>.xml`, each shard
  materializes only its own range, lastmod/translations use batch queries
  (grouped by collection/lang), and `SITEMAP_CACHE_TTL>0` shares the base
  snapshot and shard cache.
- **Tags**: ASCII slugs (`guides`, `bead-sizing`), ≤8; tag archive page
  `/blog/tag/:tag`; pages with fewer than 2 posts emit `robots: noindex, follow`.
- **301s**: after publishing, the slug can be changed in the admin console; the
  old slug gets an automatic 301. Front matter `redirect_from` (≤16) is synced
  into the redirect table at publish. Unpublishing removes redirects pointing to
  that entry; republishing restores them. If `redirect_from` is already declared
  by **another** article, publish returns 409 `E_REDIRECT_CONFLICT`; when an old
  slug is occupied by an article in any state, no redirect is generated (to avoid
  301 → 404). Deleting a draft that temporarily held the old slug automatically
  restores the 301 declared by another article as the slug is freed.
- **Limits**: body ≤64KB; rendered HTML over 448KB returns 413
  `E_CONTENT_TOO_LARGE`; cover accepts only `/uploads/...` or `https://` (CSP has
  no `http:`).
- **Cache semantics**: publish clears only the **local instance** cache; other
  instances/CDN converge within 60 seconds via
  `Cache-Control: max-age=60, stale-while-revalidate=300`.
- **MCP**: with `PLOYKIT_MCP_ENABLED=1`, example registers `content_ingest` /
  `content_list` / `content_preview` / `content_publish` / `content_unpublish` /
  `content_delete` plus `site_indexnow_push` / `site_doctor` (PAT-only; platform
  admin or allowlist is the boundary, scope only narrows).

Example:

```bash
curl -X POST http://localhost:8080/api/content/blog/ingest \
  -H "Authorization: Bearer $PAT" \
  -H "Content-Type: text/markdown" \
  --data-binary @article.md
```

```markdown
---
title: "How to Choose Bead Sizes"
slug: "how-to-choose-bead-sizes"
excerpt: "A practical sizing guide."
tags: [guides, sizing]
seo_title: "Bead Sizing Guide"
keywords: "bead size, wrist size"
description: "How to measure a wrist and choose beads."
cover: "/uploads/content/blog/assets/cover.jpg"
lang: "en"
translation_key: "bead-sizing"
external_id: "ai-topic-42-en"
redirect_from: ["old-bead-sizing"]
---

## Heading

Markdown body…
```

Re-ingesting the same `source`+`external_id`+`lang`: identical content hash
returns `unchanged`; drafts are updated; published entries return 409. `source`
is derived from the credential (`pat:<PATID>` / `admin:<userID>`), never from
front matter — two agents using the same external_id cannot overwrite each
other. `slug` may change during the draft stage; after publish, change it in the
admin console and the old slug gets an automatic 301.
