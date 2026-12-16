#!/usr/bin/env bash
# Local one-shot reproduction of the fresh-site CI gate (`site-template` job).
#
# Turns an empty temp directory into a running site, exercises the real Docker
# image + PostgreSQL + Caddy stack, runs tools/site-smoke.sh over HTTPS/HTTP2,
# and tears everything down:
#
#   1. ploykit new-site <tmp> --local --brief tools/fixtures/site.yaml
#   2. root `npm ci` when node_modules is absent, then `npm run build`
#      (packages/*/dist is required by both the host build and the image)
#   3. tools/prepare-local-site.sh <tmp> (vendors the checkout into
#      <tmp>/local/framework and rewrites the --local file:/replace paths so
#      Docker can resolve them)
#   4. generated site: web `npm install && npm run build`, `go build ./...`
#   5. SITE_UP_CI=1 ./scripts/site-up.sh --email admin@example.com
#      (internal TLS Caddyfile, generated .env secrets, first admin printed once)
#   6. tools/site-smoke.sh against https://localhost, including an app
#      container recreate + upload persistence recheck (named uploads volume)
#   7. docker compose down -v (also on failure)
#
# Prerequisites: Docker Engine with Compose v2, Go, Node 22 / npm, curl, and
# ports 80/443 (Caddy) + 8030 (loopback app) free. The temp directory and
# volumes are removed on exit; set KEEP_TMP=1 to keep the site directory for
# inspection after a failure.
#
# Environment:
#   ADMIN_EMAIL   first admin email (default: admin@example.com)
#   BASE_URL      smoke target (default: https://localhost)
#   CURL_EXTRA    extra curl flags passed to tools/site-smoke.sh
#   KEEP_TMP=1    keep the generated site directory instead of deleting it
#   SMOKE_ALLOW_NO_HTTP2=1  pass-through for hosts whose curl lacks HTTP/2
#                   (the smoke test also tries a Node http2 client fallback)
#   APK_MIRROR / NPM_REGISTRY / GOPROXY
#                 optional build-mirror overrides inherited by docker compose
#                 (see templates/site/deploy/Dockerfile)
set -euo pipefail

usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
  usage
  exit 0
fi
if [ $# -gt 0 ]; then
  echo "fresh-site: unexpected argument: $1 (try --help)" >&2
  exit 2
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEEP_TMP="${KEEP_TMP:-0}"
ADMIN_EMAIL="${ADMIN_EMAIL:-admin@example.com}"
BASE_URL="${BASE_URL:-https://localhost}"

for cmd in docker go npm node curl; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "fresh-site: '$cmd' is required on PATH" >&2
    exit 1
  fi
done
if ! docker compose version >/dev/null 2>&1; then
  echo "fresh-site: 'docker compose' (Compose v2) is required (is the Docker engine running?)" >&2
  exit 1
fi

SITE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ploykit-fresh-site.XXXXXX")"

cleanup() {
  local status=$?
  trap - EXIT
  if [ -f "$SITE_DIR/deploy/docker-compose.yml" ] && [ -f "$SITE_DIR/.env" ]; then
    echo "==> Tearing down the stack (docker compose down -v)"
    (cd "$SITE_DIR" && docker compose -f deploy/docker-compose.yml --env-file .env down -v) >/dev/null 2>&1 || true
  fi
  if [ "$KEEP_TMP" = "1" ]; then
    echo "fresh-site: kept $SITE_DIR (KEEP_TMP=1)" >&2
  else
    rm -rf "$SITE_DIR"
  fi
  exit "$status"
}
trap cleanup EXIT

echo "==> 1/6 Generating local site in $SITE_DIR"
(cd "$ROOT" && go run ./cmd/ploykit new-site "$SITE_DIR" --local --brief tools/fixtures/site.yaml)

echo "==> 2/6 Building framework packages at $ROOT"
if [ ! -d "$ROOT/node_modules" ]; then
  (cd "$ROOT" && npm ci)
fi
(cd "$ROOT" && npm run build)

echo "==> 3/6 Vendoring the local framework checkout into the site"
bash "$ROOT/tools/prepare-local-site.sh" "$SITE_DIR"

echo "==> 4/6 Building the generated site on the host (web + Go)"
(cd "$SITE_DIR/web" && npm install && npm run build)
(cd "$SITE_DIR" && go build ./...)

echo "==> 5/6 Building images and starting postgres + app + Caddy (SITE_UP_CI=1)"
SITE_UP_LOG="$SITE_DIR/site-up.log"
(cd "$SITE_DIR" && SITE_UP_CI=1 ./scripts/site-up.sh --email "$ADMIN_EMAIL" 2>&1 | tee "$SITE_UP_LOG")

ADMIN_PASSWORD="$(awk '/^[[:space:]]*Password:/ { print $2 }' "$SITE_UP_LOG" | tail -n 1 | tr -d '\r')"
if [ -z "$ADMIN_PASSWORD" ]; then
  echo "fresh-site: site-up did not print an admin password (see $SITE_UP_LOG)" >&2
  exit 1
fi

echo "==> 6/6 Running smoke test against $BASE_URL (includes app recreate + upload persistence)"
BASE_URL="$BASE_URL" ADMIN_EMAIL="$ADMIN_EMAIL" ADMIN_PASSWORD="$ADMIN_PASSWORD" \
  SMOKE_RECREATE_CMD="cd '$SITE_DIR' && docker compose -f deploy/docker-compose.yml --env-file .env up -d --force-recreate --no-deps --wait app" \
  bash "$ROOT/tools/site-smoke.sh"

echo "fresh-site: ok (admin account: $ADMIN_EMAIL)"
