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
| `make build` | Build web bundle -> prerender static pages -> embed into `cmd/app/frontend` -> build `./app`. |
| `make dev` | Vite dev server (:5173) with backend proxies. |
| `make test` / `make verify` | Go tests + `tsc --noEmit` / build + vet + test + typecheck. |
| `make render` | Re-run prerender against an existing `web/dist`. |
| `make clean` | Remove build outputs (`web/dist`, embedded frontend except placeholder, caches). |
| `./app admin create ...` | Headless admin creation (reads password from stdin). |

## Environment

Ten required variables are documented in `.env.example`: `DATABASE_URL`,
`PUBLIC_BASE_URL`, `APP_URL`, `AUTH_SECRET`, `IP_HASH_SECRET`,
`PLOYKIT_SEAL_KEY`, `PRODUCTION`, `SECURE_COOKIE`, `TRUSTED_PROXIES`, `ADDR`.
With `PRODUCTION=true`, `app.New` validates the production posture (secret
strength, secure cookies, public base URL, seal key, trusted proxies, metrics
token when enabled) and fails fast with per-key fix hints. Optional settings
(GA4, verification meta, SMTP, IndexNow, MCP, metrics token) are listed in
comments there and can be managed in the admin Settings page.

## One-AI-session deploy flow

The deployment scaffold lives under `deploy/` (`Dockerfile`, `Caddyfile`,
`docker-compose.yml`) and `scripts/site-up.sh`. One AI session can bring the
site up from a clean checkout:

1. `./scripts/site-up.sh` generates random secrets into `.env` if it does not
   exist (never overwriting an existing one).
2. `docker compose up -d --wait` starts the app, PostgreSQL, and Caddy
   (automatic HTTPS / HTTP/2 reverse proxy; Caddy is part of the compose stack).
3. The script polls `/readyz` through the proxy until the app is ready.
4. The script creates the first admin with `app admin create --admin` using a
   generated password, printed once for you to record.

Humans only provide the domain/DNS and the site brief; no manual env editing
or command-by-command setup is required.

## Customizing

- **Theme**: edit `web/src/theme.css` (Tailwind v4 + design tokens).
- **Pages**: edit `web/src/pages/Home.tsx`, `Tool.tsx` (interactive island),
  `StaticPages.tsx` (`Pricing`, `About`, `Docs`), `NotFound.tsx`, and
  `AdminLogin.tsx`. Keep `useSEO(...)` on static pages so prerender's SEO
  audit keeps passing.
- **Content templates**: `web/src/pages/ContentPages.tsx` wraps the
  `@ploykit/ui/pages/content/*` pages; replace/extend them with
  `collections[].templates` for custom layouts.
- **Site declaration**: edit `site.yaml` and regenerate; do not hand-edit
  `internal/site/site.go`, `web/src/lib/site-config.ts`, or the collection
  block in `routes-table.tsx` (see `AGENTS.md`).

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
