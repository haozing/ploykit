# ploykit-factory

Standalone operator module for the site factory's Google Search Console data
loop: pull Search Analytics rows, snapshot a site's public content, compute SEO
opportunity lists, and expose the same operations as MCP tools.

**Boundary:** this directory is its own Go module
(`github.com/haozing/ploykit-factory`) and is deliberately outside the ploykit
framework. It must never import any ploykit package (no framework, platform or
business-domain imports, no `replace` to the root module). The framework does
not depend on the factory either. `scripts`/CI keep the module type-checked on
its own (`go build ./... && go vet ./... && go test ./...` from `factory/`).

## Setup

1. Copy `factory.example.yaml` to `factory.yaml` and list each site (key,
   domain, Search Console property, timezone, optional dimensions).
2. Provide credentials via environment variables (never in the config file):
   - `FACTORY_DATABASE_URL` — PostgreSQL DSN (overrides `database_url` in YAML).
     The factory owns only its own tables; it does not run framework migrations.
   - `GSC_SERVICE_ACCOUNT_JSON` — path to a Google service account JSON key
     file. The service account email must be added as a user of the Search
     Console property.
3. Optionally `FACTORY_CONFIG` sets the default `--config` path (default
   `factory.yaml`).

The schema is created automatically (`CREATE TABLE IF NOT EXISTS`) before any
command touches the database. It is idempotent, so there is no separate migrate
step.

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

# Opportunity report (JSON default; --md for Markdown)
./factory seo opportunities --site beadsize --json --top 50
./factory seo opportunities --site beadsize --md

# MCP server over stdio (tools: gsc_sync, seo_opportunities, seo_page_metrics)
./factory mcp
```

`--site` accepts the site key, the domain, or the exact Search Console property
(e.g. `sc-domain:beadsize.com`, `https://beadsize.com/`).

## Tables

### `gsc_daily`

One row per (site, date, query, page, optional-dimension combination).

Primary key: `(site, date, query, page, dimension_key)`.

- Fixed dimensions: `query`, `page`, `date`.
- Optional dimensions: `country`, `device` (enabled globally via
  `defaults.dimensions` or per site via `sites[].dimensions`).
- `dimension_key` is the canonical concatenation of the **enabled** optional
  dimensions, always in `country` then `device` order, values uppercased and
  trimmed: `country=USA|device=DESKTOP`. With no optional dimensions enabled it
  is the empty string `""`; an enabled dimension with an empty value still
  contributes (`country=`), so two different dimension configurations never
  collide. Disabled dimensions are omitted and stored as empty columns.
- Sync is an idempotent `ON CONFLICT ... DO UPDATE` upsert per date chunk, so
  re-running the same window is safe and incremental.
- `AggregateByQueryPage` collapses dimension splits when computing
  opportunities (sums clicks/impressions, impression-weights position).

### `site_content_page`

Public page snapshot used for content-gap matching.
Primary key `(site, path)`. Columns: `title`, `slug`, `tags` (text[] from path
segments plus `<meta name="keywords">`), `text_snippet` (plain text, ~300
runes), `description`, `h1`, `fetched_at`. `content snapshot` atomically
replaces the snapshot for one site (`DELETE` + `INSERT` in one transaction)
**only when the crawl is complete**.

Snapshot safety and completeness:

- **Same-origin policy:** the root sitemap URL (`sitemap_url`), every child
  sitemap in a `<sitemapindex>`, every page URL, and every HTTP redirect hop
  must use `http`/`https` and the same host (including port) as the site's
  `base_url`. Off-host child sitemaps are a policy rejection: logged with a
  warning and skipped (they are not fetched and do not make the crawl
  incomplete). Off-host page URLs are ignored. Redirects to another host or
  scheme are rejected and capped at 10 hops; the final response URL is checked
  again before reading the body.
- **Private IP guard:** by default the crawler resolves the target host and
  blocks dialing loopback, RFC1918 private, link-local/cloud metadata
  (`169.254.0.0/16`), CGNAT (`100.64.0.0/10`), unspecified, multicast, IPv4
  broadcast, and IPv6 unique-local/link-local addresses. Environment HTTP
  proxies are not used. Set `defaults.snapshot.allow_private: true` (or pass
  `--allow-private`) only when crawling trusted internal sites or local tests;
  it disables this guard.
- **No partial overwrite:** `content snapshot` fails with a non-zero CLI exit
  (and an error naming fetched pages, failed pages, failed child sitemaps, and
  truncation) if any page fails, any child sitemap fails to fetch/parse, or the
  page limit (`limit`) or sitemap limit truncates the crawl. In that case the
  previous `site_content_page` snapshot is left untouched. The JSON result
  carries `complete`, plus `failed_pages`, `failed_sitemaps`, and `truncated`
  when relevant.

## Opportunity rules

Thresholds live under `defaults.thresholds` and are normalized (zero means
default). `--top` (default 50) caps each category independently.

| Category | Rule (defaults) | Action |
|---|---|---|
| `striking_distance` | `8 <= position <= 20` and `impressions >= 50` | improve title/meta + internal links |
| `low_ctr` | `impressions >= 50` and CTR below the position-band expected CTR curve (`ctr_bands`) | rewrite title/meta description |
| `cannibalization` | same query ranked by `>= 2` pages with impressions, total `>= 1` | consolidate or differentiate pages |
| `content_gap` | query impressions `>= 10` with no matching snapshot page (full query or any significant token in title/path/slug/tags/snippet); skipped with `"skipped": "no content snapshot"` when the site snapshot is empty | create/expand a page |
| `decay` | last 7 days vs previous 7 days: clicks or impressions drop `> 30%` with previous impressions `>= 50` | refresh and update the page |

Each opportunity carries `category`, optional `query`/`page`, a ranking
`score`, a suggested `action`, and `evidence` (dates, clicks, impressions, CTR,
position, previous-window values, expected CTR, page breakdown, top queries).
JSON structs and their field names are pinned by schema tests.

## MCP tools

`factory mcp` speaks MCP over stdin/stdout (logs go to stderr) and exposes:

- `gsc_sync` — `{site, days?, start?, end?}` → sync summary.
- `seo_opportunities` — `{site, top?, window_days?, as_of?}` → report JSON.
- `seo_page_metrics` — `{site, days?, page?, limit?, as_of?}` → per-page and
  per-query metrics from stored `gsc_daily` rows.

## Tests

```sh
go build ./...
go vet ./...
go test ./...
```

Database tests (upsert idempotency, aggregations, snapshot storage, and the
service wiring test) are skipped unless `FACTORY_DATABASE_URL` or
`TEST_DATABASE_URL` is set. All other tests use `httptest` mocks and in-memory
MCP transports.

## Limitations

- Search Console data has a reporting lag; `--days N` windows end on yesterday
  in the site's timezone. Use `--as-of`/`--end` for backfills.
- Content snapshot only reads public sitemaps and HTML; it never writes to the
  site. Same-host redirects are followed up to 10 hops; off-host redirects,
  off-host child sitemaps, and private/loopback targets are rejected. A crawl
  with page/sitemap failures or limit truncation is treated as incomplete and
  preserves the previous snapshot instead of overwriting it.
- Decay compares yesterday's trailing 7 days against the prior 7 days; it is
  not a rolling baseline against an annual season.
- GSC credentials are read only from `GSC_SERVICE_ACCOUNT_JSON` (a file path);
  secrets are never stored in `factory.yaml`.
