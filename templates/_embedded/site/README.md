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

# 3. Ensure the first platform admin (runs migrations first; idempotent)
printf '%s\n' 'a-strong-password' | ./app admin ensure --email admin@example.com --password-stdin

# 4. Run the server (default :8030)
./app
```

Open `https://<PUBLIC_BASE_URL>` (or `http://localhost:8030`) for the public
site, and `/admin/login` for the admin console. For a generated site without
`--local`, `make build` runs `go mod tidy` first so the released
`github.com/haozing/ploykit` checksum is recorded in `go.sum`; run
`make deps` before `go run ./cmd/app` in the dev loop. `admin ensure` bootstraps the
0 -> 1 platform admin in one transaction and exits 0 when it creates+promotes
the account, 10 when the email is already a platform admin, 20 when the email
is an ordinary user, and 21 when a different platform admin already exists
(nothing is created). Later accounts are created as ordinary users (use
`POST /api/admin/users` or the admin Users page to add more).

### Dev loop

Run the backend and Vite dev server in two terminals:

```sh
make deps                 # generated sites: record the published framework checksum (no-op with --local)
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
5. `content-starters/` ships ready-to-edit Markdown examples for a comparison
   page and an alternative-to page (`template: comparison` /`alternative`).
   Ingest one with:
   `curl -X POST -H 'Content-Type: text/markdown' --data-binary @content-starters/alternative-example.md https://example.com/api/content/guides/ingest`
   (with your site origin and ingest credentials; or paste the front matter into
   the admin editor). They are examples only and are not published automatically.

### Entry.Data conventions

Content entries store presentation data in the entry's JSON `data` object (no
schema changes). All fields are optional:

| Field | Shape | Rendering |
|---|---|---|
| `faqs` | `[{ question, answer }]` | Rendered visibly under "Frequently asked questions"; `ContentEntry` emits one `FAQPage` JSON-LD node automatically (override with a `data.schema` `FAQPage` node). |
| `key_facts` | `[{ label, value }]` or plain strings | Rendered visibly in a "Key facts" block. |
| `last_verified` | `"2026-12-01"` or ISO timestamp | Rendered next to the entry date as "Last verified: YYYY-MM-DD". |

Both the built-in `article` template and the site-owned `comparison`,
`alternative` and `item` templates render these sections through
`@ploykit/ui/pages/content/content-extras`. Do not invent ratings, review
counts or user numbers in facts/FAQs/structured data.

## site.yaml contract

`site.yaml` is the contract between you and the generator. The runtime never
parses yaml: the generator renders it into compiled/generated files.

| Field | Maps to |
|---|---|
| `name` | `SiteConfig.Name`; `SITE_NAME`; `web/index.html` title. |
| `description` | Optional one-line site summary used by `/llms.txt` (falls back to a generated sentence when empty). |
| `domain` | `SiteConfig.Domain`; `web/src/lib/site-config.ts` constants; `domain` is the build-time fallback for prerendered canonical/og absolute URLs (`PUBLIC_BASE_URL`/`APP_URL` env stays authoritative at runtime) and the origin for `/llms.txt` links. |
| `lang`, `default_lang` | `SiteConfig.Lang/DefaultLang` (`SITE_LANG` / `CONTENT_DEFAULT_LANG` defaults); `SITE_LANG` / `SITE_DEFAULT_LANG` / `OG_LOCALE`. |
| `collections[]` | `SiteConfig.Collections` (`content.Collection` key/base/pageSize/tags) + the generated route block in `web/src/routes-table.tsx` + `SITE_COLLECTIONS`. `templates` are carried into `CollectionTemplates`. |
| `integrations.ga4` | Default for the `ga4_measurement_id` setting (still overridable in admin settings / `GA4_MEASUREMENT_ID`). |
| `integrations.indexnow` | Generator contract flag; runtime push is driven by `INDEXNOW_KEY` env. |
| `integrations.gsc_verification` | Default verification token for runtime `site_verification_meta`; overridden by `SITE_VERIFICATION_META` env / admin settings. |
| `integrations.llms_txt` | When `true`, the generator renders `web/public/llms.txt` (served at `/llms.txt`) from `name`, `description`, `domain`, `pages` and `collections` — static index content only, no dynamic/private data. Set `false` to omit it. |
| `pages` | Sample page set shipped by the template (`home`, `tool`, `pricing`, `about`, `docs`); also listed in `llms.txt`. |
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
| `./app admin ensure ...` | Idempotent first-admin bootstrap; exit codes 0 created, 10 already admin, 20 ordinary user exists, 21 other admin exists. |
| `./app admin create ...` | Headless admin creation against the configured database (reads password from stdin). |

## Environment

Ten required variables are documented in `.env.example`: `DATABASE_URL`,
`PUBLIC_BASE_URL`, `APP_URL`, `AUTH_SECRET`, `IP_HASH_SECRET`,
`PLOYKIT_SEAL_KEY`, `PRODUCTION`, `SECURE_COOKIE`, `TRUSTED_PROXIES`, `ADDR`.
`PUBLIC_BASE_URL` also passes into the Docker prerender build as a build arg
(compose forwards it from `.env`), with the `site.yaml` domain as fallback.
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
network. `deploy/docker-compose.yml` additionally fixes the app service's
`UPLOADS_DIR=/app/uploads` and backs it with the `uploads` named volume.

Build-network overrides (optional, for networks that cannot reach the upstream
registries): `APK_MIRROR` (e.g. `https://mirrors.aliyun.com/alpine`),
`NPM_REGISTRY` (e.g. `https://registry.npmmirror.com`), and `GOPROXY` (e.g.
`https://goproxy.cn,direct`). Set them in the shell or `.env` before
`site-up.sh`; empty values keep the upstream defaults.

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
4. The script ensures the first platform admin with
   `app admin ensure --email <email> --password-stdin` using a generated
   policy-compliant password. Exit code 0 means the account was created and
   promoted (the password is printed once for you to record); exit code 10
   means the email is already a platform admin (the script continues without
   printing a password); exit code 20 means the email belongs to an ordinary
   user; exit code 21 means a different platform admin already exists and no
   account was created. Codes 20 and 21 abort the script (exit 1) before it
   prints "Site is up" — sign in with the existing admin account instead and
   manage accounts from the admin console.

Humans only provide the domain/DNS and the site brief; no manual env editing
or command-by-command setup is required. Data persists in the named volumes
`pgdata`, `caddy_data`, `caddy_config`, and `uploads`; `make down` keeps them.
The app service sets `UPLOADS_DIR=/app/uploads` and mounts the `uploads` named
volume at the same path, so uploaded assets (`/uploads/...` and their metadata
sidecars) survive container recreates, image rebuilds, and `ploykit site
upgrade` deploys.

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
  the site-owned `comparison`, `alternative` and `item` entry templates (via
  `registerContentTemplate`) on top of the default `article` template.
  Collections declare available templates in `site.yaml`
  (`collections[].templates`); entries carry `template` and `data`. The
  `data` shapes are documented at the top of `web/src/templates/index.tsx`:
  `comparison` uses `columns` + `rows`; `alternative` adds `alternative_to`,
  `summary`, `best_for` and `considerations` (with optional `columns`/`rows`);
  all templates render the shared `faqs`/`key_facts`/`last_verified` fields.
- **Site declaration**: edit `site.yaml` and run `ploykit site render` (or
  `ploykit site upgrade` when also moving to a new template version); do not
  hand-edit `internal/site/site.go`, `web/src/lib/site-config.ts`,
  `web/index.html`, `web/public/llms.txt`, or the collection block in
  `routes-table.tsx` (see `AGENTS.md`).

## Regenerating after `site.yaml` edits (`ploykit site render`)

`site.yaml` is the input for the answers-owned generated files
(`internal/site/site.go`, `web/src/lib/site-config.ts`, `web/index.html`,
`web/public/llms.txt` when enabled, and the collection block in
`web/src/routes-table.tsx`). After editing it at the same template version,
regenerate them with:

```sh
ploykit site render --check --dir .   # report only; exit 0 up to date, 3 pending
ploykit site render --dir .           # re-render from site.yaml
```

`site render` re-renders from the parsed `site.yaml`, backs up drifted generated
files to `<file>.ploykit-local` before overwriting them, updates the manifest
answers and file hashes, adds/removes `web/public/llms.txt` when
`integrations.llms_txt` toggles, and never changes the template version. It
refuses to run when the recorded template version or answers schema version is
not current — run `ploykit site upgrade` first for those. `ploykit site
upgrade` at the same version also detects `site.yaml` changes and re-renders
them, so either command regenerates; use `site upgrade` for a template version
change.

## Updating a generated site (`ploykit site upgrade`)

A site created with `ploykit new-site` carries `.ploykit-template.json`, the
management manifest that records the template version, the site answers, and
the sha256 + owner of every generated file. `ploykit` owns this file: do not
edit it by hand. `internal/site/site.go`, `web/src/lib/site-config.ts`,
`web/src/routes-table.tsx`, `web/index.html`, `web/public/llms.txt` and
`site.yaml` are recorded as answers-owned and are re-rendered from the merged
`site.yaml`; local edits to generated files are detected by hash, backed up to
`<file>.ploykit-local`, and overwritten.

```sh
ploykit site upgrade --check --dir .   # report only; exit 0 up to date, 3 pending
ploykit site upgrade --dir .           # apply the upgrade
```

Ownership rules during upgrade:

| Owner | Paths | Upgrade behavior |
|---|---|---|
| `answers` | `site.yaml`, `internal/site/site.go`, `web/src/lib/site-config.ts`, `web/src/routes-table.tsx`, `web/index.html`, `web/public/llms.txt` | `site.yaml` is merged with new template defaults (user values kept, new fields added, removed fields reported/dropped); generated files are re-rendered (including `llms.txt` when `integrations.llms_txt` is true). |
| `site` | `web/src/theme.css`, `web/src/pages/**`, `web/src/templates/**` | Never touched by upgrade. Customize here. |
| `template` | everything else | Updated when locally unmodified; if locally modified and changed in the new template, the local file is kept and the new copy is written to `<file>.ploykit-new`; files removed by the template are deleted only when unmodified. |

An upgrade is staged in memory and committed atomically: nothing is written
when planning, merging or rendering fails, files are replaced via
same-directory temp files, and `.ploykit-template.json` is replaced last as
the commit point. Conflicting template files are recorded in the manifest's
`pending_merges` map; until you merge each `<file>.ploykit-new` into the local
file and delete the sidecar, `ploykit site upgrade` exits 3, `ploykit site
upgrade --check` reports pending conflicts (exit 3), and `fleet status` /
`fleet upgrade --check` report the site as pending/conflicting (unhealthy).
Re-running `ploykit site upgrade` after resolving the sidecar clears the
pending merge and reports the site as up to date. `ploykit site upgrade
--check` writes nothing and is safe for CI.

## Managing several sites (fleet)

When you run several generated sites (the trigger in `docs/ROADMAP.md` is
≥5 sites), `ploykit` can operate on all of them from one `fleet.yaml`
configuration. A documented example lives at
`cmd/ploykit/fleet.example.yaml`. Copy it to `fleet.yaml`:

```yaml
sites:
  - name: beadsize
    dir: /srv/sites/beadsize        # site checkout/generated directory
    url: https://beadsize.com       # public origin for /healthz + /readyz probes
    # deploy_cmd: optional override for the upgrade deploy step
  - name: example
    dir: ../sites/example           # relative dirs resolve against fleet.yaml's directory
    url: https://example.com
```

Rules:

- `name` must be unique; unknown fields are rejected; each site needs at least
  one of `dir` or `url`.
- `dir` is the generated site directory containing `.ploykit-template.json`.
  It is optional for status-only sites (with `url` only) but required by
  `fleet upgrade`.
- `url` is the public origin; probes GET `<url>/healthz` and `<url>/readyz`
  with a 5s timeout (2xx is ok). No `url` means the probes are skipped and
  shown as `n/a`.
- `deploy_cmd` overrides the default deploy step:
  `docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait`
  (custom values run through `sh -c` in the site directory).

### Status

```sh
ploykit fleet status --config fleet.yaml
ploykit fleet status --config fleet.yaml --json
```

For each site `status` probes `/healthz` and `/readyz`, reads the recorded
template version from `.ploykit-template.json`, compares it with the target
version from ploykit's versions manifest, and runs the upgrade engine in
read-only check mode to report pending updates and conflicts (no files are
written). The table columns are `NAME`, `HEALTH`, `READYZ`, `TEMPLATE`,
`TARGET`, `PENDING`, `CONFLICTS`, `HEALTHY`.

A site is `healthy` when every configured probe returns 2xx **and** (when
`dir` is set) its manifest is readable and the read-only upgrade check
succeeds. Pending updates or conflicts do not make a site unhealthy. `--json`
prints:

```json
{
  "sites": [
    {
      "name": "beadsize",
      "dir": "/srv/sites/beadsize",
      "url": "https://beadsize.com",
      "health": {"ok": true, "status": 200, "url": "https://beadsize.com/healthz"},
      "readyz": {"ok": true, "status": 200, "url": "https://beadsize.com/readyz"},
      "template_version": "0.1.0",
      "target_version": "0.1.0",
      "outdated": false,
      "pending": false,
      "conflicts": 0,
      "healthy": true
    }
  ]
}
```

Exit codes: `0` all sites healthy, `1` any unhealthy site/config/error.
Conflicts and unresolved `pending_merges` are reported in the `CONFLICTS` /
`PENDING` columns and make the site unhealthy; plain pending upgrades without
conflicts stay healthy and are reported in `PENDING`. `2` usage error.

### Upgrading

```sh
ploykit fleet upgrade --config fleet.yaml --check --diff   # plan only, exit 3 if pending
ploykit fleet upgrade --config fleet.yaml --site beadsize  # upgrade + deploy one site
ploykit fleet upgrade --config fleet.yaml --no-deploy      # upgrade all, skip deploy
ploykit fleet upgrade --config fleet.yaml                 # upgrade + deploy all
```

Sites run in config order (`--site <name>` is repeatable and filters the
selection; unknown names exit 2). Each site first goes through the read-only
upgrade check:

1. If the site is up to date, it is reported as up to date and its deploy is
   skipped.
2. If updates are pending, the plan is printed followed by a unified diff of
   the planned file changes (`--- a/<path>` / `+++ b/<path>`, 3 lines of
   context; added/deleted files use `/dev/null`; binary or large files are
   summarized as `binary changed`). `--check` stops here with no writes and no
   deploy; `--diff` enables the diff body in check mode (applying an upgrade
   always prints the diff it is about to apply).
3. Without `--check`, the upgrade is applied with the same engine as
   `ploykit site upgrade` (staged atomic manifest update, `.ploykit-new` /
   `.ploykit-local` sidecars, conflict report). If the site has conflicts
   (including unresolved `pending_merges` from an earlier upgrade), the deploy
   is skipped for that site (a human must merge) while remaining sites
   continue.
4. Otherwise, unless `--no-deploy`, the deploy command runs in the site
   directory; stdout/stderr are inherited. A non-zero deploy exit fails that
   site, continues with the other sites, and makes the summary exit non-zero.
   If an upgrade succeeded but its deploy failed, the site is already
   up-to-date so a later `fleet upgrade` skips it; run the deploy command in
   the site directory (or fix the failure) manually.

Exit codes: `0` all selected sites succeeded/up to date; `1` any site error,
conflict, or deploy failure (or config error); `2` usage error (bad flags,
unknown `--site`); `3` `--check` found pending updates or conflicts (same
convention as `ploykit site upgrade --check`).

Retrospective metric (manually recorded in the ops log; no code): monthly
per-site operations time, used to check the acceptance target that marginal
ops time per site approaches zero. The deferred fleet evaluation items —
renderx site dimension, per-language cache keys, shared redis cache, and CDN
purge — are trigger-gated and are not built now.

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
