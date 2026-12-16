# MySite — ploykit site template

A minimal content/tool site built on ploykit: `app.Site` profile + `content`
domain + `@ploykit/ui` React pages, with `site.yaml` as the single site
declaration. The Go backend is thin (env -> `app.Config` -> `app.Site`), the
frontend is a small SSR + hydration shell, and the admin console is mounted at
`/admin` with password-only identity (`app.Site` has no self-service
registration).

## Quick start (local)

Prerequisites: Go 1.26+, Node 22+, and a reachable PostgreSQL database.

```sh
# 1. Configure env (export it into your shell; the binary does not load .env)
cp .env.example .env
set -a; . ./.env; set +a
# For local dev set PRODUCTION=false / SECURE_COOKIE=false and point
# DATABASE_URL at your local Postgres.

# 2. Install web deps and build everything (web -> prerender -> embed -> Go)
cd web && npm install && cd ..
make build
# `make build` produces ./app with the frontend embedded in cmd/app/frontend.

# 3. Create the first platform admin (runs migrations first)
printf '%s\n' 'a-strong-password' | ./app admin create --email admin@example.com --password-stdin --admin

# 4. Run the server (default :8030)
./app
```

Open `https://<PUBLIC_BASE_URL>` (or `http://localhost:8030`) for the public
site, and `/admin/login` for the admin console. The first `admin create --admin`
bootstraps the 0 -> 1 platform admin in one transaction; later accounts are
created as ordinary users (use `POST /api/admin/users` or the admin Users page
to add more).

### Dev loop

Run the backend and Vite dev server in two terminals:

```sh
go run ./cmd/app          # terminal 1 (reads exported env)
make dev                  # terminal 2: Vite on :5173, proxies /api /auth /config /uploads to :8030
```

Open `http://localhost:5173`. Static pages are client-rendered in dev; run
`make build` for the prerendered production pipeline.

## Publishing content

1. Sign in at `/admin/login`.
2. Open `/admin/content/guides` (one console entry per collection in
   `site.yaml`).
3. Create a draft, save, preview, publish. Published guides appear at
   `/guides`, `/guides/<slug>`, paged and `/guides/lang/<lang>/...` routes,
   with RSS/JSON feeds and sitemap inclusion handled by the `content` domain.
4. Non-admin automation can ingest content through
   `POST /api/content/guides/ingest` (platform admin by default; PAT with
   `content:write` or user ids in `CONTENT_INGEST_USER_IDS`).

## site.yaml contract

`site.yaml` is the contract between you and the generator. The runtime never
parses yaml: the generator renders it into compiled/generated files.

| Field | Maps to |
|---|---|
| `name`, `domain` | `internal/site/site.go` `SiteConfig.Name/Domain`; `web/src/lib/site-config.ts` constants; `PUBLIC_BASE_URL`/`APP_URL` env still drives absolute URLs. |
| `lang`, `default_lang` | `SiteConfig.Lang/DefaultLang` (`SITE_LANG` / `CONTENT_DEFAULT_LANG` defaults); `SITE_LANG` / `SITE_DEFAULT_LANG` / `OG_LOCALE`. |
| `collections[]` | `SiteConfig.Collections` (`content.Collection` key/base/pageSize/tags) + the generated route block in `web/src/routes-table.tsx` + `SITE_COLLECTIONS`. `templates` are carried into `CollectionTemplates`. |
| `integrations.ga4` | Default for the `ga4_measurement_id` setting (still overridable in admin settings / `GA4_MEASUREMENT_ID`). |
| `integrations.indexnow` | Generator contract flag; runtime push is driven by `INDEXNOW_KEY` env. |
| `integrations.gsc_verification` | Generator contract value; runtime verification meta is the `site_verification_meta` setting (`SITE_VERIFICATION_META` env / admin settings). |
| `pages` | Sample page set shipped by the template (`home`, `tool`, `pricing`, `about`, `docs`). |
| `theme` | `web/src/theme.css` starter. |

The template defaults to `MultiLang: true`, so every collection registers both
the default-language routes and the `/lang/:lang/...` family (8 static route
patterns per collection: list, page, detail, tag — default and language
variants). The Go `content.RegisterRoutes` and the frontend route table must
stay pattern-for-pattern; `cmd/render prerender` reconciles them and fails the
build on drift.

## Commands

| Command | Description |
|---|---|
| `make build` | Build web bundle -> prerender static pages -> brotli sidecars -> embed into `cmd/app/frontend` -> build `./app`. |
| `make dev` | Vite dev server (:5173) with backend proxies. |
| `make test` / `make verify` | Go tests + `tsc --noEmit` / build + vet + test + typecheck. |
| `make render` | Re-run prerender against an existing `web/dist`. |
| `make clean` | Remove build outputs (`web/dist`, embedded frontend except placeholder, caches). |
| `make up` | `./scripts/site-up.sh`: generate `.env`, build the image, start postgres + app + Caddy, create the first admin. |
| `make image` | `docker compose build` only (needs an existing `.env`). |
| `make down` / `make logs` | Stop the stack (named volumes are kept) / follow container logs. |
| `make admin EMAIL=...` | Create an admin in the running container (password from stdin). |
| `./app admin create ...` | Headless admin creation against the configured database (reads password from stdin). |

## Environment

Ten required variables are documented in `.env.example`: `DATABASE_URL`,
`PUBLIC_BASE_URL`, `APP_URL`, `AUTH_SECRET`, `IP_HASH_SECRET`,
`PLOYKIT_SEAL_KEY`, `PRODUCTION`, `SECURE_COOKIE`, `TRUSTED_PROXIES`, `ADDR`.
`FRONTEND_ORIGIN` (CORS + CSRF trusted origin) defaults to `APP_URL`, falling
back to `PUBLIC_BASE_URL` and then `http://localhost:8030`; `scripts/site-up.sh`
writes it explicitly as the public origin, and split-origin setups (for
example the Vite dev server on `http://localhost:5173`) override it.
With `PRODUCTION=true`, `app.New` validates the production posture (secret
strength, secure cookies, public base URL, seal key, trusted proxies, metrics
token when enabled) and fails fast with per-key fix hints. Optional settings
(GA4, verification meta, SMTP, IndexNow, MCP, metrics token) are listed in
comments there and can be managed in the admin Settings page.

Compose-only variables (generated by `scripts/site-up.sh` into `.env`):
`POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `SITE_DOMAIN`, `APP_PORT`,
`SITE_SUBNET`, `CADDYFILE`, `COMPOSE_PROJECT_NAME`. The generated `.env` also
sets `PLOYKIT_METRICS_ENABLED=false` so the production gate passes without a
metrics token, and `TRUSTED_PROXIES=172.30.0.0/24` to match the pinned compose
network.

## One-AI-session deploy flow

The deployment scaffold lives under `deploy/` (`Dockerfile`, `Caddyfile`,
`Caddyfile.ci`, `docker-compose.yml`) and `scripts/site-up.sh`. One AI session
can bring the site up from a clean checkout:

```sh
./scripts/site-up.sh --domain example.com --email admin@example.com
```

1. If `.env` is missing, `scripts/site-up.sh` writes it with freshly generated
   secrets (`AUTH_SECRET`, `IP_HASH_SECRET`, base64 32-byte
   `PLOYKIT_SEAL_KEY`, a random PostgreSQL password) and the compose settings
   (`SITE_DOMAIN`, `TRUSTED_PROXIES=172.30.0.0/24`, `APP_PORT=8030`,
   `CADDYFILE=./Caddyfile`, `COMPOSE_PROJECT_NAME`). An existing `.env` is
   never overwritten. The domain comes from `--domain`, `SITE_DOMAIN`, the
   existing `.env`, or the `domain:` line in `site.yaml`.
2. `docker compose -f deploy/docker-compose.yml --env-file .env up -d --build
   --wait` builds the multi-stage image (Vite -> prerender -> brotli sidecars
   -> embedded Go binary) and starts PostgreSQL, the app, and Caddy. Caddy
   terminates automatic HTTPS and HTTP/2 on 80/443 and proxies to `app:8030`.
   The app is also bound to `127.0.0.1:${APP_PORT:-8030}` for local debugging
   and the readiness probe.
3. The script polls `http://127.0.0.1:${APP_PORT:-8030}/readyz` until the app
   is ready.
4. The script creates the first platform admin with
   `app admin create --email <email> --password-stdin --admin` using a
   generated policy-compliant password, printed once for you to record. A
   re-run detects the existing account (the CLI prints a generic conflict) and
   continues without printing a password.

Humans only provide the domain/DNS and the site brief; no manual env editing
or command-by-command setup is required. Data persists in the named volumes
`pgdata`, `caddy_data`, and `caddy_config`; `make down` keeps them.

### CI / local profile

Set `SITE_UP_CI=1` for a local or CI smoke test without a real domain or ACME:

```sh
SITE_UP_CI=1 ./scripts/site-up.sh
curl -kI --http2 https://localhost/
```

In CI mode the script defaults `SITE_DOMAIN=localhost`, writes
`PRODUCTION=false` and `SECURE_COOKIE=false`, and selects
`CADDYFILE=./Caddyfile.ci` (`tls internal`), so Caddy serves HTTPS with its
internal CA and `curl -k` still negotiates HTTP/2. No SMTP/metrics setup is
required for the smoke path.

## Customizing

- **Theme**: edit `web/src/theme.css` (Tailwind v4 + design tokens).
- **Pages**: edit `web/src/pages/Home.tsx`, `Tool.tsx` (interactive island),
  `StaticPages.tsx` (`Pricing`, `About`, `Docs`), `NotFound.tsx`, and
  `AdminLogin.tsx`. Keep `useSEO(...)` on static pages so prerender's SEO
  audit keeps passing.
- **Content templates**: `web/src/pages/ContentPages.tsx` wraps the
  `@ploykit/ui/pages/content/*` pages; `web/src/templates/index.tsx` registers
  the site-owned `comparison` and `item` entry templates (via
  `registerContentTemplate`) on top of the default `article` template.
  Collections declare available templates in `site.yaml`
  (`collections[].templates`); entries carry `template` and `data`.
- **Site declaration**: edit `site.yaml` and regenerate; do not hand-edit
  `internal/site/site.go`, `web/src/lib/site-config.ts`, or the collection
  block in `routes-table.tsx` (see `AGENTS.md`).

## Updating a generated site (`ploykit site upgrade`)

A site created with `ploykit new-site` carries `.ploykit-template.json`, the
management manifest that records the template version, the site answers, and
the sha256 + owner of every generated file. `ploykit` owns this file: do not
edit it by hand. `internal/site/site.go`, `web/src/lib/site-config.ts`,
`web/src/routes-table.tsx` and `site.yaml` are recorded as answers-owned and
are re-rendered from the merged `site.yaml`; local edits to generated files
are detected by hash, backed up to `<file>.ploykit-local`, and overwritten.

```sh
ploykit site upgrade --check --dir .   # report only; exit 0 up to date, 3 pending
ploykit site upgrade --dir .           # apply the upgrade
```

Ownership rules during upgrade:

| Owner | Paths | Upgrade behavior |
|---|---|---|
| `answers` | `site.yaml`, `internal/site/site.go`, `web/src/lib/site-config.ts`, `web/src/routes-table.tsx` | `site.yaml` is merged with new template defaults (user values kept, new fields added, removed fields reported/dropped); generated files are re-rendered. |
| `site` | `web/src/theme.css`, `web/src/pages/**`, `web/src/templates/**` | Never touched by upgrade. Customize here. |
| `template` | everything else | Updated when locally unmodified; if locally modified and changed in the new template, the local file is kept and the new copy is written to `<file>.ploykit-new`; files removed by the template are deleted only when unmodified. |

Re-running `ploykit site upgrade` after a successful upgrade reports the site as
up to date. `ploykit site upgrade --check` writes nothing and is safe for CI.

## How it fits together

- `cmd/app/main.go` loads env into `app.Config` and calls
  `app.New(ctx, cfg, app.Site(app.SiteOptions{Site: site.Config()}))`.
- `app.Site` mounts PasswordOnly identity, `adminhttp.MountCore` admin API,
  generic admin settings, audit retention, the `content` domain (render hooks,
  ingest/admin HTTP, feeds, `/uploads`, MCP tools), and the render pipeline via
  the shared shell. No workspaces, billing, SSO, webhooks or schedule.
- `cmd/render` registers `content.RegisterRoutes` with
  `app.SiteContentRouteOptions(site.Config(), baseURL)` and calls
  `app.Prerender`; `app.SiteLangFor(site.Config())` keeps `<html lang>` in
  sync with the runtime render hook.
- `internal/site/site.go` exports `Config() app.SiteConfig` rendered from
  `site.yaml`; `web/src/lib/site-config.ts` exports the matching presentation
  constants.
