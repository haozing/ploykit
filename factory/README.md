# ploykit-factory

Standalone operator module for the site factory's Google Search Console data
loop: pull Search Analytics rows, snapshot a site's public content, compute SEO
opportunity lists, and expose the same operations as MCP tools.

**Boundary:** this directory is its own Go module
(`github.com/haozing/ploykit-factory`) and is deliberately outside the ploykit
framework. It must never import any ploykit package (no framework, platform or
business-domain imports, no `replace` to the root module). The framework does
not depend on the factory either. `internal/arch` enforces the "no ploykit
imports / no ploykit module dependency" rule in tests, and the CI `factory` job
keeps the module type-checked on its own (`go build ./... && go vet ./... &&
go test ./...` from `factory/`). The module path is historical: the code lives
in the monorepo `factory/` subdirectory and is built locally (there is no
`go get` release pipeline for the standalone path).

## Setup

1. Copy `factory.example.yaml` to `factory.yaml` and list each site (key,
   domain, Search Console property, timezone, optional dimensions).
   `factory.yaml` is git-ignored (see `factory/.gitignore`).
2. Provide credentials:
   - `FACTORY_DATABASE_URL` — PostgreSQL DSN (preferred; overrides
     `database_url` in YAML). The factory owns only its own tables; it does not
     run framework migrations. A `database_url` in `factory.yaml` is also
     supported, but it may contain a plaintext password — keep `factory.yaml`
     private and never commit or share it; share `factory.example.yaml`.
   - `GSC_SERVICE_ACCOUNT_JSON` — path to a Google service account JSON key
     file. The service account email must be added as a user of the Search
     Console property.
3. Optionally `FACTORY_CONFIG` sets the default `--config` path (default
   `factory.yaml`).

Schema management: the tables are created automatically (`CREATE TABLE IF NOT
EXISTS`, guarded by a transaction-scoped advisory lock) by write commands
(`gsc sync`, `content snapshot`) before their first write, and that result is
cached per process. Read-only paths (`seo opportunities`, MCP read tools
`seo_opportunities` / `seo_page_metrics`) never execute DDL or take the schema
lock, so a runtime role that only reads needs `SELECT` on the two tables. The
role that runs sync/snapshot needs `CREATE` on the schema the first time (or an
administrator can pre-create the tables), plus normal DML (`SELECT`, `INSERT`,
`UPDATE`, `DELETE`).

## Commands

```sh
cd factory
go build -o factory ./cmd/factory

# Pull 7 days ending yesterday (site timezone) for one site, or omit --site for all
./factory gsc sync --site beadsize --days 7
./factory gsc sync --start 2026-12-01 --end 2026-12-07

# Refresh the content snapshot (sitemap + HTML pages)
./factory content snapshot --site beadsize --limit 200 --concurrency 4
# --allow-private disables the private/loopback IP guard (internal sites/tests only)
./factory content snapshot --site beadsize --allow-private
# --max-sitemaps / --max-sitemap-bytes override the config limits for one run
./factory content snapshot --site beadsize --max-sitemaps 500 --max-sitemap-bytes 52428800

# Opportunity report (JSON default; --md for Markdown)
./factory seo opportunities --site beadsize --json --top 50
./factory seo opportunities --site beadsize --md

# MCP server over stdio
# (tools: gsc_sync, content_snapshot, seo_opportunities, seo_page_metrics)
./factory mcp
```

`--site` accepts the site key, the domain, or the exact Search Console property
(e.g. `sc-domain:beadsize.com`, `https://beadsize.com/`).

Omitting `--site` runs every configured site in declaration order. A failure on
one site is recorded in that entry's JSON `error` field and does not stop the
remaining sites; the JSON array is still written to stdout, and the command
exits non-zero with an error naming the failed site keys. For a single site, an
incomplete or failed snapshot/sync still writes its structured JSON result
(including `complete` / counts / `error`) to stdout before the non-zero exit;
errors that occur before a site is resolved produce no JSON body.

## Tables

### `gsc_daily`

One row per `(site, date, query, page, optional-dimension combination)`.

Primary key: `(site, date, query, page, dimension_key)`.

- Fixed dimensions: `query`, `page`, `date`.
- Optional dimensions: `country`, `device` (enabled globally via
  `defaults.dimensions` or per site via `sites[].dimensions`).
- `dimension_key` is the canonical concatenation of the **enabled** optional
  dimensions, always in `country` then `device` order, values uppercased and
  trimmed: `country=USA|device=DESKTOP`. With no optional dimensions enabled it
  is the empty string `""`; an enabled dimension with an empty value still
  contributes (`country=`), so two different dimension configurations never
  collide. Disabled dimensions are omitted.
- Sync replaces each date chunk atomically: before inserting a chunk's rows the
  store deletes all existing rows for that site over the chunk's inclusive date
  range in the same transaction. Re-running the same window is therefore
  idempotent, rows that disappeared from Search Console are removed, and
  **switching `dimensions` on overlapping dates replaces the old granularity
  instead of leaving both to be summed**. Dates outside the synced window keep
  their previous rows, so after changing dimensions re-sync the historical
  window you care about.
- `defaults.row_limit` is validated to 1–25000 (the Search Analytics API
  maximum). Pagination stops with an explicit error if `MaxResultPages` (100
  pages of `row_limit` rows) is reached, rather than silently truncating; an
  incomplete chunk is not applied.
- `AggregateByQueryPage` collapses dimension splits within a date when
  computing opportunities (sums clicks/impressions, impression-weights
  position).

### `site_content_page`

Public page snapshot used for content-gap matching.
Primary key `(site, path)`. Columns: `title`, `slug`, `tags` (text[] from path
segments plus `<meta name="keywords">`), `text_snippet` (plain text, ~300
runes), `description`, `h1`, `fetched_at`. `content snapshot` atomically
replaces the snapshot for one site (`DELETE` + `INSERT` in one transaction)
**only when the crawl is complete**. Duplicate `path` values (e.g. a redirect
and its target both listed in the sitemap) are deduplicated before storage,
preferring the page whose final URL path equals its canonical path.

Snapshot safety and completeness:

- **Same-origin policy:** the root sitemap URL (`sitemap_url`), every child
  sitemap in a `<sitemapindex>`, every page URL, and every HTTP redirect hop
  must use `http`/`https` and the same host (including port) as the site's
  `base_url`. Off-host child sitemaps are a policy rejection: logged with a
  warning and skipped (they are not fetched). When other sitemaps supply pages
  they do not make the crawl incomplete; if **every** child sitemap is off-host
  the crawl has no targets and is marked incomplete. Off-host page URLs and
  non-HTML extensions are ignored; if **all** candidate URLs are rejected that
  way the crawl is incomplete (counted as `skipped_pages`), while a genuinely
  empty `<urlset></urlset>` is a complete 0-page crawl. Redirects to another
  host or scheme are rejected and capped at 10 hops; the final response URL is
  checked again before reading the body, and its path is used for `path`,
  `slug` and `tags`.
- **Private IP guard:** by default the crawler resolves the target host and
  blocks dialing loopback, RFC1918 private, link-local/cloud metadata
  (`169.254.0.0/16`), CGNAT (`100.64.0.0/10`), unspecified, multicast, IPv4
  broadcast, and IPv6 unique-local/link-local addresses. Environment HTTP
  proxies are not used. Set `defaults.snapshot.allow_private: true` (or pass
  `--allow-private`) only when crawling trusted internal sites or local tests;
  it disables this guard. MCP tool arguments cannot enable it.
- **Configurable limits:** `defaults.snapshot.limit` (default 200 pages),
  `max_bytes` (default 2 MiB per HTML page), `max_sitemaps` (default 200
  sitemap files), `max_sitemap_bytes` (default 20 MiB per sitemap body, applied
  both to the wire body and the decompressed body), and `timeout_seconds`
  (default 15). CLI flags `--limit`, `--concurrency`, `--max-sitemaps`,
  `--max-sitemap-bytes`, `--timeout-seconds` override for one run. Nested
  sitemap indexes deeper than depth 2 are truncated (counted as `truncated`).
- **No partial overwrite:** `content snapshot` fails with a non-zero CLI exit
  (and an error naming fetched pages, failed pages, failed child sitemaps,
  skipped candidates, and truncation) if any page fails, any child sitemap
  fails to fetch/parse, candidates were all rejected, or the page limit
  (`limit`) / sitemap limit (`max_sitemaps`) truncated the crawl. In that case
  the previous `site_content_page` snapshot is left untouched. The JSON result
  carries `complete`, plus `failed_pages`, `failed_sitemaps`, `skipped_pages`,
  `skipped_sitemaps`, `truncated` and `error` when relevant.
- **Empty snapshot guard:** a complete 0-page crawl refuses to replace a
  non-empty snapshot unless `--allow-empty` is passed (or
  `defaults.snapshot.allow_empty: true`), protecting against an apex/www host
  mismatch wiping a good snapshot.

## Opportunity rules

Thresholds live under `defaults.thresholds` and are normalized (zero means
default) then validated: negative or out-of-range values fail config parsing
(`top > 0`, `cannibal_min_pages >= 2`, `decay_drop_pct` in `(0, 100]`,
`low_ctr_tolerance` in `[0, 1)`, CTR bands positive, strictly ascending and
`expected_ctr` in `(0, 1]`, position range ordered, impression thresholds
`>= 0`). Negative `--top`, `--days`, `--window-days`/`window_days`, `--limit`
or `--timeout-seconds` are rejected at the API boundary instead of silently
falling back to defaults. `--top` (default 50) caps each category independently.

| Category | Rule (defaults) | Action |
|---|---|---|
| `striking_distance` | `8 <= position <= 20` and `impressions >= 50` | improve title/meta + internal links |
| `low_ctr` | `impressions >= 50` and CTR below the position-band expected CTR curve (`ctr_bands`) | rewrite title/meta description |
| `cannibalization` | same query ranked by `>= 2` pages with impressions, total `>= 1` | consolidate or differentiate pages |
| `content_gap` | query impressions `>= 10` with no matching snapshot page; skipped with `"skipped": "no content snapshot"` when the site snapshot is empty | create/expand a page |
| `decay` | last 7 days vs previous 7 days: clicks or impressions drop `> 30%` with previous impressions `>= 50` | refresh and update the page |

Content-gap matching is token-based, not raw substring matching: a query
matches a snapshot page when its full token sequence appears contiguously in
one field or when any significant query token (length >= 3 runes, 2-rune CJK
tokens allowed, not an English stop word) equals a token from the page's
title, description, h1, path, slug, tags or text snippet. Token equality
prevents short tokens like `art` matching `heart` or `cat` matching `category`.

Each opportunity carries `category`, optional `query`/`page`, a ranking
`score`, a suggested `action`, and `evidence` (dates, clicks, impressions, CTR,
position, previous-window values, expected CTR, page breakdown, top queries).
JSON structs and their field names are pinned by schema tests.

## MCP tools

`factory mcp` speaks MCP over stdin/stdout (logs go to stderr) and exposes:

- `gsc_sync` — `{site?, days?, start?, end?}`. Omit `site` to sync all
  configured sites (returns an array of per-site results; failed entries carry
  `error` and the tool result is marked as an error). Re-running the same
  window is idempotent and replaces stale rows.
- `content_snapshot` — `{site?, limit?, concurrency?, timeout_seconds?,
  max_sitemaps?, max_sitemap_bytes?}`. Omit `site` to snapshot all configured
  sites. This is the refresh step that lets `seo_opportunities` stop reporting
  a published page as a `content_gap`. Incomplete crawls preserve the previous
  snapshot and return an error. `allow_private` and `allow_empty` are
  server-config only and cannot be enabled through tool arguments.
- `seo_opportunities` — `{site, top?, window_days?, as_of?}` → report JSON.
- `seo_page_metrics` — `{site, days?, page?, limit?, as_of?}` → per-page and
  per-query metrics from stored `gsc_daily` rows.

## Tests

```sh
go build ./...
go vet ./...
go test ./...
```

Database tests (window replacement, dimension switching, aggregations, snapshot
storage, and the service/CLI wiring tests) are skipped unless
`FACTORY_DATABASE_URL` is set; no generic `TEST_DATABASE_URL` fallback is used
so a shared framework development database is never modified by factory tests.
All other tests use `httptest` mocks and in-memory MCP transports. The
`internal/arch` tests also assert that no factory package imports or requires
the ploykit module.

## Limitations

- Search Console data has a reporting lag; `--days N` windows end on yesterday
  in the site's timezone. Use `--as-of`/`--end` for backfills.
- Changing `dimensions` affects rows from the synced date range only; old dates
  outside the new window retain their previous granularity until re-synced.
- Content snapshot only reads public sitemaps and HTML; it never writes to the
  site. Same-host redirects are followed up to 10 hops; off-host redirects,
  off-host child sitemaps, and private/loopback targets are rejected. A crawl
  with page/sitemap failures, all-rejected candidates, or limit truncation is
  treated as incomplete and preserves the previous snapshot instead of
  overwriting it.
- HTML metadata extraction uses stdlib regexes on a pre-cleaned document
  (comments and script/style/noscript/svg/template blocks removed) rather than
  a full DOM parser; it handles quoted `>` in attributes but not arbitrary
  HTML nesting edge cases.
- Decay compares yesterday's trailing 7 days against the prior 7 days; it is
  not a rolling baseline against an annual season.
- GSC credentials are read only from `GSC_SERVICE_ACCOUNT_JSON` (a file path);
  secrets are never stored in `factory.yaml`. Prefer `FACTORY_DATABASE_URL` over
  the optional `database_url` YAML field for the same reason.
