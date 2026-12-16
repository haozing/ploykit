SHELL := /bin/sh

COMPOSE := docker compose -f deploy/docker-compose.yml --env-file .env

.PHONY: dev build prebuild deps render test verify clean up image down logs admin

# Build the framework packages first when this template is developed inside
# the ploykit checkout (templates/site). Generated sites resolve @ploykit/*
# from npm (or from local file: links with --local), so this is a no-op there.
prebuild:
	@if [ -d ../../packages/ui ]; then npm run build --prefix ../../packages/ui; fi

# Resolve Go modules. Published generated sites pin github.com/haozing/ploykit
# without its go.sum checksum (the template keeps a local replace); `go mod
# tidy` records the released module checksum. Template-in-place and --local
# sites keep the replace and resolve from the checkout, so no tidy is needed.
deps:
	@if ! grep -q '^replace github\.com/haozing/ploykit' go.mod; then go mod tidy; fi

# Full production build: Vite client bundle -> SSR prerender -> precompress
# sidecars -> embed into cmd/app/frontend -> Go binary.
build: prebuild deps
	cd web && npm run build
	go run ./cmd/render prerender
	node tools/precompress.mjs web/dist
	@mkdir -p cmd/app/frontend
	@find cmd/app/frontend -mindepth 1 -maxdepth 1 ! -name '.placeholder' -exec rm -rf {} +
	@cp -r web/dist/. cmd/app/frontend/
	go build -o app ./cmd/app

# Re-run only the prerender step (requires a prior `cd web && npm run build`).
render: deps
	go run ./cmd/render prerender

# Vite dev server with /api /auth /config /uploads proxies to :8030.
# Run the backend in another terminal: go run ./cmd/app
dev:
	cd web && npm run dev

test: deps
	go test ./...
	cd web && npm run check

verify: deps
	go build ./...
	go vet ./...
	go test ./...
	cd web && npm run check

clean:
	rm -f app app.exe
	rm -rf web/dist renderx-cache uploads
	@mkdir -p cmd/app/frontend
	@find cmd/app/frontend -mindepth 1 -maxdepth 1 ! -name '.placeholder' -exec rm -rf {} +

# --- Docker deployment (deploy/docker-compose.yml: postgres + app + caddy) ---
# One-session bring-up: generates .env secrets if missing, builds the image,
# waits for health, creates the first admin. Optional: make up DOMAIN=site.tld EMAIL=me@site.tld
up:
	./scripts/site-up.sh $(if $(DOMAIN),--domain "$(DOMAIN)") $(if $(EMAIL),--email "$(EMAIL)")

# Build the images only (requires an existing .env for compose interpolation).
image:
	$(COMPOSE) build

# Stop the stack; named volumes (database + Caddy certificates) are kept.
down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f --tail=100

# Headless admin creation in the running app container (password on stdin).
# Usage: printf '%s\n' 'strong-password' | make admin EMAIL=you@example.com
admin:
	@test -n "$(EMAIL)" || { echo "usage: printf '%s\\n' 'password' | make admin EMAIL=you@example.com" >&2; exit 2; }
	$(COMPOSE) exec -T app app admin create --email "$(EMAIL)" --password-stdin --admin
