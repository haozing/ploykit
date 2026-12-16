SHELL := /bin/sh

.PHONY: dev build prebuild render test verify clean

# Build the framework packages first when this template is developed inside
# the ploykit checkout (templates/site). Generated sites resolve @ploykit/*
# from npm (or from local file: links with --local), so this is a no-op there.
prebuild:
	@if [ -d ../../packages/ui ]; then npm run build --prefix ../../packages/ui; fi

# Full production build: Vite client bundle -> SSR prerender -> optional
# precompress sidecars -> embed into cmd/app/frontend -> Go binary.
build: prebuild
	cd web && npm run build
	go run ./cmd/render prerender
	@if [ -f ../../tools/precompress.mjs ]; then node ../../tools/precompress.mjs web/dist; fi
	@mkdir -p cmd/app/frontend
	@find cmd/app/frontend -mindepth 1 -maxdepth 1 ! -name '.placeholder' -exec rm -rf {} +
	@cp -r web/dist/. cmd/app/frontend/
	go build -o app ./cmd/app

# Re-run only the prerender step (requires a prior `cd web && npm run build`).
render:
	go run ./cmd/render prerender

# Vite dev server with /api /auth /config /uploads proxies to :8030.
# Run the backend in another terminal: go run ./cmd/app
dev:
	cd web && npm run dev

test:
	go test ./...
	cd web && npm run check

verify:
	go build ./...
	go vet ./...
	go test ./...
	cd web && npm run check

clean:
	rm -f app app.exe
	rm -rf web/dist renderx-cache uploads
	@mkdir -p cmd/app/frontend
	@find cmd/app/frontend -mindepth 1 -maxdepth 1 ! -name '.placeholder' -exec rm -rf {} +
