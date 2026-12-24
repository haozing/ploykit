# ploykit example product

A product template built on the ploykit framework: Go backend + React SSR
frontend, delivered as a single binary. Framework-side rules live in the ploykit
repository AGENTS.md.

## Workspace

- `web/src/`: frontend — SSR dual entries `entry-client.tsx` / `entry-server.tsx`, routes `routes.tsx`, pages `pages/`
- `internal/`: product business logic (reference: `internal/task/`)
- `cmd/app/main.go`: composition root, **read it before adding a domain or changing wiring**; `cmd/render/`: SSR builder

## Off-limits

- Framework migrations are embedded in ploykit (`migrations.FS`) and cannot be changed; product migrations live in `cmd/app/migrations/` and are numbered from **1001** (currently 1001–1019; the directory's highest number is authoritative)
- Content domain (`content`) tables are created by framework migration **056** (`content_entry` / `content_redirect`); example wires collection `blog` (base `/blog`); `1004`/`1016` remain only as historical old-blog migrations
- Do not hand-edit `web/dist/`, `cmd/app/frontend/` (build outputs), `renderx-cache/`, or `node_modules/`
- Missing framework capability → change the framework in the ploykit repository, do not bypass it in the product

## Commands

- `make db-up` (Postgres) / `make db-down`
- `make backend` (Go :8080); `make frontend` (Vite :5173 hot reload)
- `make build`: three-step chain vite build → `cmd/render` prerender → go:embed → go build (docs/rendering.md §4.5)

## Reference

`cmd/app/main.go` is the only complete example of assembling every domain; page
integration follows `web/src/routes.tsx` as the current source of truth (the
overrides slot mechanism is not landed; do not reference it).
