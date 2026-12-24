# AGENTS.md — generated site (ploykit `templates/site`)

This is a thin content/tool site built on ploykit's `app.Site` profile + the
`content` domain + `@ploykit/ui`. The site declaration is `site.yaml`; the Go
entry stays thin and the frontend shell is a small React app.

## Layout

| Path | Purpose |
|---|---|
| `site.yaml` | Site factory contract (name/description/domain/lang/collections/integrations/pages). Edit here and run `ploykit site render`. |
| `.ploykit-template.json` | Managed by `ploykit`: template version, answers, per-file sha256 + owner (`template` / `site` / `answers`). Do not edit by hand. |
| `internal/site/site.go` | Generated from `site.yaml`: `site.Config() app.SiteConfig`. Do not edit by hand. |
| `cmd/app/main.go` | env -> `app.Config` -> `app.New(ctx, cfg, app.Site(...))` -> `Run`. |
| `cmd/app/admin.go` | Headless admin CLI wrapper (`app admin create ...` / `app admin ensure ...`). |
| `cmd/app/frontend.go` | Embeds `cmd/app/frontend` (Vite dist + prerender + SSR bundle). |
| `cmd/render/main.go` | Build-time prerender: registers content routes and calls `app.Prerender`. |
| `web/src/lib/site-config.ts` | Generated from `site.yaml`: `SITE_NAME`, `SITE_LANG`, `OG_LOCALE`, `SITE_COLLECTIONS`. Do not edit by hand. |
| `web/src/routes-table.tsx` | Route table factory. The collection block is generated from `site.yaml`; do not edit the BEGIN/END block by hand. |
| `web/src/routes.tsx` / `routes.server.tsx` | Client/server entry route tables (admin login is lazy on client, sync static on server). |
| `web/src/providers.tsx`, `web/src/shell.tsx` | Root providers (GA4) + public site chrome + admin console gate. |
| `web/src/pages/` | Site-owned pages: `Home`, `Tool`, `StaticPages`, `NotFound`, `AdminLogin`, content wrappers. |
| `web/src/templates/index.tsx` | Site-owned content entry templates registered with `registerContentTemplate` (`comparison`, `alternative`, `item`; `article` is the built-in fallback). Imported for its side effect by `routes-table.tsx` so client + SSR bundles both register before rendering. |
| `content-starters/` | Ready-to-ingest Markdown starter content for comparison and alternative pages (`Entry.Data` conventions in front matter; not published automatically). |
| `web/public/llms.txt` | Generated from `site.yaml` when `integrations.llms_txt: true` (site name/description + page and collection links; static only). |
| `web/src/theme.css` | Site-owned theme (Tailwind + design tokens). Edit freely. |
| `web/src/analytics.ts` | GA4 bootstrap reading `ga4_measurement_id` from public `/config`. |
| `deploy/` | `Dockerfile` (multi-stage: node web -> prerender -> precompress -> embed -> Go), `Caddyfile` (production auto HTTPS/HTTP2), `Caddyfile.ci` (`tls internal`), `docker-compose.yml` (postgres + app + caddy). |
| `scripts/site-up.sh` | One-session deploy: generate `.env` secrets, compose up, poll `/readyz`, ensure admin (`app admin ensure`, idempotent). |
| `tools/precompress.mjs` | Emits `.br` sidecars for the Vite/prerender output (vendored copy used by `make build` and the Docker build). |

## Commands

| Command | What it does |
|---|---|
| `go build ./...` | Build Go packages in place. |
| `make deps` | `go mod tidy` for published generated sites (records the released `github.com/haozing/ploykit` checksum in `go.sum`); no-op for template-in-place / `--local` sites. |
| `make build` | web build -> `go run ./cmd/render prerender` -> copy dist into `cmd/app/frontend` -> `go build -o app ./cmd/app` (runs `make deps` first). |
| `make dev` | Vite dev server on :5173 (proxies `/api`, `/auth`, `/config`, `/uploads`, `/robots.txt`, `/sitemap.xml` to :8030). Run `go run ./cmd/app` separately. |
| `go run ./cmd/render prerender [--warm=/guides/:slug] [--strict-seo]` | Prerender static pages. Content loader routes are runtime-rendered unless listed in `--warm`; `--strict-seo` audits routes against `DATABASE_URL`. |
| `./app admin ensure --email <e> --password-stdin` | Run migrations, idempotently ensure the platform admin. Exit codes: 0 created+promoted, 10 already admin, 20 ordinary user exists, 21 another admin exists. Password is read from stdin, never argv. |
| `./app admin create --email <e> --password-stdin [--admin]` | Run migrations, create the account, promote the first admin atomically. Password is read from stdin, never argv. |
| `make verify` | `go build ./...`, `go vet ./...`, `go test ./...`, `cd web && npm run check`. |
| `ploykit site render [--check]` | Re-render the answers-owned generated files from the current `site.yaml` (same template version); `--check` writes nothing and exits 3 when regeneration is pending. |
| `ploykit site upgrade [--check]` | Upgrade the site to the current template version (and re-render same-version `site.yaml` edits); conflicts leave `<file>.ploykit-new` and keep the site pending until merged and the sidecar removed. |
| `./scripts/site-up.sh` | One-session deploy flow: generate `.env` secrets, `docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait`, poll `/readyz`, ensure admin. `SITE_UP_CI=1` selects the internal-TLS CI profile. |
| `make up` / `make down` / `make logs` / `make image` / `make admin` | Compose wrappers over `scripts/site-up.sh` and `docker compose -f deploy/docker-compose.yml --env-file .env`. |

## No-touch / do-not-edit zones

- **Generated files**: `internal/site/site.go`, `web/src/lib/site-config.ts`,
  `web/index.html`, `web/public/llms.txt` and the
  `BEGIN/END generated from site.yaml (collections)` block in
  `web/src/routes-table.tsx`. Change `site.yaml` and run `ploykit site render`
  (or `ploykit site upgrade`); never edit these by hand. Local edits to
  generated files are detected by the hash check and backed up to
  `<file>.ploykit-local` before being overwritten. Site-owned customization
  points are `web/src/theme.css`, `web/src/pages/**` and
  `web/src/templates/**`; `ploykit site upgrade` never touches them.
- **Template management file**: `.ploykit-template.json` records the template
  version and per-file ownership/hashes. It is owned by `ploykit` and
  rewritten by `ploykit new-site` / `ploykit site render` /
  `ploykit site upgrade`; never hand-edit it. Regenerating after `site.yaml`
  edits is `ploykit site render [--check]`; upgrading a generated site is
  `ploykit site upgrade [--check]` (the `--check` modes write nothing and are
  safe for CI). Locally modified template files changed upstream are kept with
  the new template copy written to `<file>.ploykit-new`; the manifest records
  `pending_merges` so `site upgrade --check`, `fleet status` and
  `fleet upgrade --check` keep reporting the conflict until you merge the file
  and delete the sidecar, then re-run `ploykit site upgrade`. `site.yaml`
  answers are merged with new template defaults.
- **Build outputs**: `web/dist/`, `cmd/app/frontend/` (only `.placeholder` is
  tracked), `web/node_modules/`, `renderx-cache/`, `uploads/`, the `app`
  binary, `.env`. These are regenerated; never hand-edit them.
- **Admin console**: the admin UI uses `@ploykit/ui` pages and the
  `adminhttp.MountCore` API surface. Do not add workspace/billing/SSO/webhook
  routes here — `app.Site` deliberately omits those domains.

## Content collections

Collections are declared in `site.yaml` under `collections` (key, base path,
pageSize, tags, templates) and compiled into `internal/site/site.go` plus the
generated route block. Each collection registers 8 public patterns
(`<base>`, `/page/:n`, `/:slug`, `/tag/:tag` and the `/lang/:lang/...` family)
because `SiteConfig.MultiLang` is true in this template; Go
`content.RegisterRoutes` and the frontend route table must match
pattern-for-pattern.

- Admin list/editor: `/admin/content/<collection>` (e.g. `/admin/content/guides`),
  `/admin/content/<collection>/new`, `/admin/content/<collection>/edit/:id`.
- Public routes: `/guides`, `/guides/<slug>`, `/guides/tag/<tag>`, paged and
  `/guides/lang/<lang>/...`.
- `collections[].templates` (e.g. `[article, comparison, alternative]`) is carried into
  `site.go` as `CollectionTemplates`; content entries store `template`/`data`
  and the UI pages accept template overrides via presentation props. The
  site-owned templates (`comparison`, `alternative`, `item`) are registered in
  `web/src/templates/index.tsx` and active because `routes-table.tsx` imports
  that module; the admin sidebar passes an explicit core `navItems` list to
  `AdminShell` so it only links pages the Site profile actually mounts.
  `Entry.Data` supports `faqs` (`[{question, answer}]`), `key_facts`
  (`[{label, value}]` or strings) and `last_verified` (date/ISO): the built-in
  article template and all site templates render them visibly, and
  `ContentEntry` emits the FAQPage JSON-LD automatically (no invented ratings
  or counts). `content-starters/*.md` shows complete front-matter examples.
- Migrations: framework migrations (001–999, including content 056) are built
  into ploykit. Product migrations start at 1001; this template ships none.
  If you add them under `cmd/app/migrations/`, embed them and pass the FS in
  `Config.Migrations`.

## How to add / change a collection

1. Edit `site.yaml` (add collection entry, adjust name/lang/collections).
2. Regenerate `internal/site/site.go`, `web/src/lib/site-config.ts`,
   `web/index.html`, `web/public/llms.txt` (when enabled) and the collection
   block in `web/src/routes-table.tsx` from the same answers with
   `ploykit site render` (or `ploykit site upgrade` when also moving to a new
   template version; during template development update them by hand from the
   same answers and re-run the template snapshot tool).
3. Rebuild (`make build`) and verify the route table reconciles during
   `go run ./cmd/render prerender`.

## Admin bootstrap

```sh
printf '%s\n' "$ADMIN_PASSWORD" | ./app admin ensure --email admin@example.com --password-stdin
```

`admin ensure` is idempotent: it creates and promotes the account only when
zero platform admins exist (exit 0); an existing platform admin exits 10, an
existing ordinary user exits 20, and a different existing platform admin exits
21 without creating anything. Sign in at `/admin/login`; the admin console
links core pages (`Overview`, `Users`, `Audit`, `Settings`) and each content
collection.
