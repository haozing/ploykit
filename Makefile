.PHONY: verify verify-ui test-db check-api fresh-site

check-api:
	python tools/check_api.py

verify: check-api
	go build ./... && go vet ./... && go test ./...

test-db:
	TEST_DATABASE_URL=postgres://pk:pk@localhost:5437/pk?sslmode=disable go test -p 1 ./...

verify-ui:
	cd packages/ui && npx vitest run

# Local reproduction of the fresh-site CI gate: generate a site from templates/site
# with the local checkout, build the real Docker image, start Postgres + app +
# Caddy in the internal-TLS CI profile, run tools/site-smoke.sh, then tear down.
# Requires Docker Engine + Compose v2; see docs/dev-environment.md.
fresh-site:
	bash tools/fresh-site.sh
