# ADR 0019 · `content` domain: optional framework content surface (not a CMS)

**Status:** Accepted (2026-12-16), implemented.

**Scope:** the top-level `content/` domain (`Collection`, `RouteOptions`, `Service`, `Hooks`, `RegisterRoutes`, `MountIngest`, `MountAdmin`), migration `056_content`, the `content/adapters/mcp` tool family, and the example switch from the product `example/internal/blog` domain to the framework domain. Design source: docs/superpowers/plans/2026-12-16-site-factory-implementation.md §4.2 and Tasks 3.1–3.3.

## Context

The AI-content capability — Markdown ingest, review/publish, translations with hreflang, tags, 301 slugs, sanitized Markdown/HTML, public renderx loaders — lived entirely in the product domain `example/internal/blog` (16 Go files, 4,704 lines) with its own tables (`1004`/`1016`), HTTP handlers and product frontend pages. That made it unusable by generated sites (the site template needs the same public pages, ingest endpoint and admin review surface) and duplicated a framework-shaped capability in product code.

Every generated site, however, serves some collection-shaped content: a blog, guides, docs pages or release notes. The framework already owns renderx (routes, loaders, sitemap, invalidation, IndexNow), the auth principal/scope seam, audit's narrow port pattern and tenant-scoped storage. Content is the publishing surface those pieces naturally compose with.

At the same time, "content" must not become a full CMS: the product thesis is agent-authored Markdown, a small human review surface, and static/SSR delivery — no rich-text block editor, no comments, no media library, no plugin system. A CMS-shaped mandate would freeze a large product UI into the framework and contradict the one-way dependency rules.

## Decisions

1. **Content is an optional framework domain, collection-scoped.** Products declare one or more `content.Collection` values (`Key`, `BasePath`, `PageSize`, `Tags`) from generated site config. Entries are stored in generic framework tables (`content_entry`, `content_redirect`, migration `056_content`) keyed by `collection`; `x_`-prefixed product extension columns keep the AGENTS.md extension-column contract. The domain owns:
   - public route registration via `content.RegisterRoutes(reg, pool, RouteOptions)` and `RouteCount(collections, multiLang)`: 4 patterns per collection in the default language (`<base>`, `<base>/page/:n`, `<base>/:slug`, `<base>/tag/:tag`), 4 more under `<base>/lang/:lang/...` when `MultiLang=true`; `Tags=false` keeps the tag pattern registered (so Go and TS route tables reconcile) while its Loader returns 404 and its Paths function returns an empty list;
   - public loaders/paths returning the same card/detail props shape as the old blog (`basePath`, `entries` / `entry`, `lang`, `defaultLang`, `siteLang`, `siteURL`, `languages`, `alternates`, top-level `template`/`data`);
   - a write service with drafts, publish/unpublish/delete, publish-time 301 map, translation groups, tag indexing, admin-entry validation, `template`/`data` fields, Markdown/HTML rendering with the allowlist sanitizer and the 448KB rendered-HTML budget;
   - the AI ingest contract (`POST /api/content/{collection}/ingest`, `POST /api/content/{collection}/assets`) and the human admin contract (`/api/content/{collection}/admin/config`, `.../entries`, `.../entries/{id}`, `publish`, `unpublish`, `preview`, `assets`), addressing entries by UUID;
   - 301 redirect middleware (`content.RedirectMiddleware`), including canonicalization of `<base>/page/1` to the index.

2. **Authorization is platform-admin first, PAT scope second.** Every ingest/admin request requires a platform admin (browser session for the admin surface; platform-admin principal or optional `CONTENT_INGEST_USER_IDS` allowlist for ingest, with `BLOG_INGEST_USER_IDS` accepted as a legacy fallback in example). PAT scopes `content:read` / `content:write` only narrow — they never grant access to a non-admin. The domain never imports `identity` or `audit`: it relies on `webx.Principal` plus an injectable admin guard (browser session, no impersonation, no PAT by default) and declares a narrow `AuditRecorder` port filled by the composition root (A2/A3 compliance).

3. **Two hooks carry all product side effects; the domain emits one unified change event.**
   - `OnChanged` (Observational, post-commit): every committed write (admin create/update/publish/unpublish/delete and ingest writes) emits one `content.Change` with old and new snapshots (`Kind`, `Collection`, `Lang`, `Slug`/`OldSlug`/`NewSlug`, `Status`, `Tags`/`OldTags`, `TranslationKey`/`OldTranslationKey`). The product wiring invalidates renderx through the dependency graph (list/tag pages depend on the detail pattern registered by `RegisterRoutes`), clears the abandoned slug, old/new translation groups and old/new tags, and optionally pushes IndexNow URLs using `content.DetailPath`/`IndexPath`/`TagPath`.
   - `AfterIngestTx` (Transactional): runs inside the ingest transaction after the entry write and before commit; an error rolls the whole ingest back. It fires only for actual created/updated writes, not unchanged idempotent re-deliveries. The example wiring leaves it unset (no product-side in-transaction state); the transactional seam exists for products that integrate an external index or ledger atomically with ingest.

4. **MCP is a first-class agent face, registered by the composition root.** `content/adapters/mcp.RegisterTools` installs `content_ingest`, `content_list`, `content_preview`, `content_publish`, `content_unpublish`, `content_delete`, `site_indexnow_push` and `site_doctor` on the product's MCP server (when MCP is enabled). Tools are PAT-only, platform-admin/allowlist gated and scope-narrowed (`content:write` for mutations, `content:read` for reads, `dev:observe` for `site_doctor`), and use the same `content.Service` code path as HTTP. `site_doctor` stays disabled when the composition root does not inject a `Doctor` callback (example leaves it nil; devx's `run_doctor` remains the dev-surface doctor). The example composition root registers the tool family and adds `content:read` / `content:write` to its authz catalog — the reverse-clause witness.

5. **The example product switches to the framework domain; old product schema stays as history.** `example/internal/blog` is deleted; example wires `content.Collection{Key: "blog", BasePath: "/blog", PageSize: 12, Tags: true}`, `MultiLang: true`, seeds the two demo entries through `content.Service`, registers content render hooks (routes, `LangFor`, `SitemapLastmod`, redirect middleware), mounts ingest/admin with the invalidation/IndexNow hook, and serves the public pages through thin wrappers over `@ploykit/ui/pages/content/*`. The 12 old `/api/blog/*` + `/api/admin/blog/*` endpoints become `/api/content/{collection}/*` (the explicit breaking-change window of Task 3.2; total route count remains 190). Framework migration `056_content` creates the new tables; example's `1004`/`1016` product migrations remain for database history but are no longer used by the new code path (new databases rely on 056). The example admin editor routes address entries by UUID (`/admin/blog/edit/:id`), matching the generic admin page.

## Consequences

Positive:

- Generated sites get public content routes, AI ingest, admin review, 301s, i18n/hreflang, tags, sitemap lastmod and MCP tools from the framework without copying product code; example stays the wiring witness.
- Content's dependency surface is narrow and enforced: A3 (`content` may depend on `platform/*` and `authz`, never on another business domain or identity) and A7 (never imports `app`) are covered by `internal/arch` with `content` in `domainNames`.
- The old blog's proven behavior (sanitizer, 301 lifecycle, idempotent ingest, tag noindex, rendered-HTML budget, hreflang) is preserved under an explicit, testable API and schema contract aligned with `docs/openapi.yaml`.

Negative / boundaries:

- The framework now owns a non-trivial HTTP surface (12 endpoints) and two tables; schema evolution of `content_entry`/`content_redirect` becomes a framework compatibility commitment (products extend only via `x_` columns).
- The generic admin page and public pages keep a fixed presentation contract (theme via CSS variables/props slots); product-specific page shells still belong in the product, not the framework.
- Example migrates to new tables; content authored in legacy `blog_post` rows is not migrated automatically. The example is a demo/template product, so preserving old demo data has no product mandate; a real product rolling its own blog into `content` owns a one-time backfill.

## Non-goals

- No full CMS: no block editor, revisions/version history, comments, media library, workflow approvals or role-based authoring beyond the platform-admin/allowlist boundary.
- No multi-site-per-deployment tenancy: a deployment serves one site; collections are declared by that site.
- No comments/engagement, no e-commerce/product catalog semantics, no arbitrary query DSL; collection-specific views consume fixed card/detail props and `template`/`data` fields.
- No automatic content migration from the example's legacy `blog_post` schema.

## References

- docs/superpowers/plans/2026-12-16-site-factory-implementation.md — §4.2 (`content` domain contract), Tasks 3.1–3.3
- `content/hooks.go`, `content/routes.go`, `content/http.go`, `content/adapters/mcp/tools.go`
- `migrations/056_content.up.sql`, `migrations/056_content.down.sql`
- `example/cmd/app/content_wiring.go`, `example/internal/contentcfg/contentcfg.go`
- docs/adr/0018-app-composition-library.md — composition-layer and A7 boundary
- docs/api-index.md — content hooks/endpoints section
