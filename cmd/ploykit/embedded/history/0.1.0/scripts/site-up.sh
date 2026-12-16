#!/usr/bin/env bash
# One-session bring-up for a ploykit site: generate secrets, start the Docker
# Compose stack (PostgreSQL + app + Caddy), wait for readiness, and create the
# first platform admin.
#
# Usage:
#   ./scripts/site-up.sh [--email admin@domain] [--domain example.com]
#
# Environment:
#   ADMIN_EMAIL        first platform-admin email (default: admin@<domain>)
#   SITE_DOMAIN        public hostname (default: site.yaml `domain:` line)
#   SITE_UP_CI=1       CI/local profile: PRODUCTION=false, SECURE_COOKIE=false,
#                      Caddyfile.ci (tls internal), SITE_DOMAIN defaults to
#                      localhost
#   APP_PORT           host loopback port for the app (default 8030)
#   CADDYFILE          Caddyfile path relative to deploy/ (default ./Caddyfile;
#                      CI profile defaults to ./Caddyfile.ci)
#   SITE_SUBNET        compose bridge subnet (default 172.30.0.0/24)
#
# Steps:
#   1. If .env is missing, write it with freshly generated secrets (an existing
#      .env is never overwritten).
#   2. docker compose -f deploy/docker-compose.yml --env-file .env up -d
#      --build --wait
#   3. Poll http://127.0.0.1:${APP_PORT}/readyz until ready.
#   4. Create the first admin (`app admin create --admin`); the generated
#      password is printed once on success. Re-runs continue only when the
#      email is already registered; any other failure aborts (exit 1).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

CI_MODE="${SITE_UP_CI:-0}"
case "$CI_MODE" in
  1|true|TRUE|yes|YES) CI_MODE=1 ;;
  *) CI_MODE=0 ;;
esac

ADMIN_EMAIL_ARG=""
DOMAIN_ARG=""
while [ $# -gt 0 ]; do
  case "$1" in
    --email)
      [ $# -ge 2 ] || { echo "site-up: --email requires a value" >&2; exit 2; }
      ADMIN_EMAIL_ARG="$2"; shift 2 ;;
    --email=*)
      ADMIN_EMAIL_ARG="${1#*=}"; shift ;;
    --domain)
      [ $# -ge 2 ] || { echo "site-up: --domain requires a value" >&2; exit 2; }
      DOMAIN_ARG="$2"; shift 2 ;;
    --domain=*)
      DOMAIN_ARG="${1#*=}"; shift ;;
    -h|--help)
      sed -n '2,28p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *)
      echo "site-up: unknown argument: $1 (try --help)" >&2; exit 2 ;;
  esac
done

if ! command -v docker >/dev/null 2>&1; then
  echo "site-up: docker is required (with the Compose v2 plugin)" >&2
  exit 1
fi
if ! docker compose version >/dev/null 2>&1; then
  echo "site-up: 'docker compose' (Compose v2) is required" >&2
  exit 1
fi

# --- random helpers ---------------------------------------------------------
rand_hex() {
  local bytes="${1:-32}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c "import secrets; print(secrets.token_hex($bytes))"
  elif command -v node >/dev/null 2>&1; then
    node -e "process.stdout.write(require('node:crypto').randomBytes($bytes).toString('hex'))"
  else
    head -c "$bytes" /dev/urandom | od -An -tx1 | tr -d ' \n'
  fi
}

rand_b64() {
  local bytes="${1:-32}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 "$bytes" | tr -d '\r\n'
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c "import base64,secrets; print(base64.b64encode(secrets.token_bytes($bytes)).decode())"
  elif command -v node >/dev/null 2>&1; then
    node -e "process.stdout.write(require('node:crypto').randomBytes($bytes).toString('base64'))"
  else
    head -c "$bytes" /dev/urandom | base64 | tr -d '\r\n'
  fi
}

# Read a single KEY=value from .env without sourcing the file.
env_get() {
  local key="$1"
  [ -f .env ] || return 0
  grep -E "^[[:space:]]*${key}=" .env 2>/dev/null | tail -n 1 \
    | sed -E "s/^[[:space:]]*${key}=//" \
    | tr -d '\r' \
    | sed -E 's/^"(.*)"$/\1/' || true
}

# site.yaml domain field (strip inline comments).
domain_from_site_yaml() {
  [ -f site.yaml ] || return 0
  awk '
    /^domain:[[:space:]]*/ {
      line = $0
      sub(/^domain:[[:space:]]*/, "", line)
      sub(/[[:space:]]*#.*/, "", line)
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", line)
      print line
      exit
    }
  ' site.yaml
}

normalize_domain() {
  local d="$1"
  d="${d#http://}"
  d="${d#https://}"
  d="${d%%/*}"
  d="${d%% }"
  printf '%s' "$d"
}

# --- resolve deployment inputs ----------------------------------------------
ENV_EXISTED=0
[ -f .env ] && ENV_EXISTED=1

SITE_DOMAIN="${DOMAIN_ARG:-${SITE_DOMAIN:-}}"
if [ -z "$SITE_DOMAIN" ] && [ -f .env ]; then
  SITE_DOMAIN="$(env_get SITE_DOMAIN)"
fi
if [ -z "$SITE_DOMAIN" ] && [ -f .env ]; then
  base="$(env_get PUBLIC_BASE_URL)"
  if [ -n "$base" ]; then
    SITE_DOMAIN="$(normalize_domain "$base")"
    fi
fi
if [ -z "$SITE_DOMAIN" ]; then
  if [ "$CI_MODE" = "1" ]; then
    SITE_DOMAIN="localhost"
  else
    SITE_DOMAIN="$(domain_from_site_yaml)"
  fi
fi
if [ -z "$SITE_DOMAIN" ]; then
  if [ "$CI_MODE" = "1" ]; then SITE_DOMAIN="localhost"; else SITE_DOMAIN="example.com"; fi
fi
SITE_DOMAIN="$(normalize_domain "$SITE_DOMAIN")"
if [ -z "$SITE_DOMAIN" ]; then
  echo "site-up: resolved an empty SITE_DOMAIN; pass --domain <host>" >&2
  exit 2
fi

ADMIN_EMAIL="${ADMIN_EMAIL_ARG:-${ADMIN_EMAIL:-}}"
if [ -z "$ADMIN_EMAIL" ]; then
  case "$SITE_DOMAIN" in
    *.*) ADMIN_EMAIL="admin@${SITE_DOMAIN}" ;;
    *) ADMIN_EMAIL="admin@example.com" ;;
  esac
fi

# --- generate .env when missing ---------------------------------------------
if [ "$ENV_EXISTED" = "0" ]; then
  postgres_user="site"
  postgres_db="site"
  postgres_password="$(rand_hex 16)"
  auth_secret="$(rand_hex 32)"
  ip_hash_secret="$(rand_hex 32)"
  seal_key="$(rand_b64 32)"
  app_port="${APP_PORT:-8030}"
  site_subnet="${SITE_SUBNET:-172.30.0.0/24}"

  project_base="$(basename "$ROOT" | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9_-')"
  [ -n "$project_base" ] || project_base="site"
  project_name="ploykit-${project_base}"

  if [ "$CI_MODE" = "1" ]; then
    production="false"
    secure_cookie="false"
    caddyfile="${CADDYFILE:-./Caddyfile.ci}"
  else
    production="true"
    secure_cookie="true"
    caddyfile="${CADDYFILE:-./Caddyfile}"
  fi

  public_base_url="https://${SITE_DOMAIN}"

  (
    umask 077
    cat > .env <<EOF
# Generated by scripts/site-up.sh on $(date -u +%Y-%m-%dT%H:%M:%SZ).
# Keep private — this file holds session, IP-hash, sealing and database secrets.
DATABASE_URL=postgres://${postgres_user}:${postgres_password}@postgres:5432/${postgres_db}?sslmode=disable
PUBLIC_BASE_URL=${public_base_url}
APP_URL=${public_base_url}
FRONTEND_ORIGIN=${public_base_url}
AUTH_SECRET=${auth_secret}
IP_HASH_SECRET=${ip_hash_secret}
PLOYKIT_SEAL_KEY=${seal_key}
PRODUCTION=${production}
SECURE_COOKIE=${secure_cookie}
TRUSTED_PROXIES=${site_subnet}
ADDR=:8030
PLOYKIT_METRICS_ENABLED=false

# Docker Compose settings (deploy/docker-compose.yml).
POSTGRES_USER=${postgres_user}
POSTGRES_PASSWORD=${postgres_password}
POSTGRES_DB=${postgres_db}
SITE_DOMAIN=${SITE_DOMAIN}
APP_PORT=${app_port}
SITE_SUBNET=${site_subnet}
CADDYFILE=${caddyfile}
COMPOSE_PROJECT_NAME=${project_name}
EOF
  )
  chmod 600 .env 2>/dev/null || true
  echo "site-up: wrote .env with generated secrets (API base https://${SITE_DOMAIN})."
else
  echo "site-up: using existing .env (not overwritten)."
  existing_domain="$(normalize_domain "$(env_get SITE_DOMAIN)")"
  if [ -z "$existing_domain" ]; then
    existing_domain="$(normalize_domain "$(env_get PUBLIC_BASE_URL)")"
  fi
  if [ -n "$existing_domain" ] && [ "$existing_domain" != "$SITE_DOMAIN" ]; then
    echo "site-up: note: .env targets ${existing_domain} but this run requested ${SITE_DOMAIN}; PUBLIC_BASE_URL/APP_URL in .env are not rewritten." >&2
  fi
fi

# --- resolve effective compose inputs (shell > .env > defaults) --------------
if [ -z "${APP_PORT:-}" ]; then APP_PORT="$(env_get APP_PORT)"; fi
APP_PORT="${APP_PORT:-8030}"

if [ -z "${SITE_SUBNET:-}" ]; then SITE_SUBNET="$(env_get SITE_SUBNET)"; fi
SITE_SUBNET="${SITE_SUBNET:-172.30.0.0/24}"

if [ -z "${CADDYFILE:-}" ]; then CADDYFILE="$(env_get CADDYFILE)"; fi
if [ -z "$CADDYFILE" ]; then
  if [ "$CI_MODE" = "1" ]; then CADDYFILE="./Caddyfile.ci"; else CADDYFILE="./Caddyfile"; fi
fi

export SITE_DOMAIN APP_PORT SITE_SUBNET CADDYFILE

compose() {
  docker compose -f deploy/docker-compose.yml --env-file .env "$@"
}

# --- start the stack ---------------------------------------------------------
echo "site-up: building and starting the stack (postgres + app + caddy)..."
compose up -d --build --wait

# --- wait for readiness ------------------------------------------------------
wait_ready() {
  local url="http://127.0.0.1:${APP_PORT}/readyz"
  local attempt=1
  while [ "$attempt" -le 60 ]; do
    if command -v curl >/dev/null 2>&1; then
      if curl -fsS -o /dev/null --max-time 3 "$url" 2>/dev/null; then
        return 0
      fi
    elif command -v wget >/dev/null 2>&1; then
      if wget -q -O /dev/null --timeout=3 "$url" 2>/dev/null; then
        return 0
      fi
    else
      if compose exec -T app wget -qO- http://127.0.0.1:8030/readyz >/dev/null 2>&1; then
        return 0
      fi
    fi
    sleep 2
    attempt=$((attempt + 1))
  done
  return 1
}

if ! wait_ready; then
  echo "site-up: the app did not become ready at http://127.0.0.1:${APP_PORT}/readyz" >&2
  compose logs --tail=80 app >&2 || true
  exit 1
fi
echo "site-up: app is ready."

# --- create the first admin --------------------------------------------------
# Policy-compliant password: identity requires >=10 chars and at least 3 of
# lower/upper/digit/symbol, so a pure hex string would be rejected.
admin_password="Aa1!$(rand_hex 10)"
admin_created=0
admin_status=0
admin_output="$(printf '%s\n' "$admin_password" | compose exec -T app app admin create --email "$ADMIN_EMAIL" --password-stdin --admin 2>&1)" || admin_status=$?
# Normalize CRLF (Windows shells) before matching the CLI's exact lines.
admin_output="$(printf '%s' "$admin_output" | tr -d '\r')"

if [ "$admin_status" -eq 0 ]; then
  if printf '%s\n' "$admin_output" | grep -Eq '^created user .+ \(id=[^ )]+ promoted=true\)$'; then
    admin_created=1
    printf '%s\n' "$admin_output"
  elif printf '%s\n' "$admin_output" | grep -Eq '^created user .+ \(id=[^ )]+ promoted=false\)$'; then
    printf '%s\n' "$admin_output" >&2
    echo "site-up: ERROR: a platform admin already exists, so ${ADMIN_EMAIL} was created as an ordinary user (promoted=false); it was NOT promoted to platform admin." >&2
    echo "site-up: The site is already bootstrapped — sign in with the existing platform admin account instead." >&2
    echo "site-up: Once signed in as that admin, promote or delete ${ADMIN_EMAIL} from the admin console." >&2
    exit 1
  else
    printf '%s\n' "$admin_output" >&2
    echo "site-up: ERROR: admin create exited 0 but did not report a 'created user ... promoted=true' line; refusing to report the site as up." >&2
    exit 1
  fi
else
  if printf '%s\n' "$admin_output" | grep -Fq 'could not create user (email may already be registered)'; then
    printf '%s\n' "$admin_output" >&2
    echo "site-up: admin account ${ADMIN_EMAIL} already exists; continuing without creating a new admin." >&2
  else
    printf '%s\n' "$admin_output" >&2
    echo "site-up: ERROR: admin create failed (exit ${admin_status}); aborting before reporting the site as up." >&2
    exit 1
  fi
fi

# --- summary -----------------------------------------------------------------
scheme="https"
echo
echo "Site is up:"
echo "  Public site:  ${scheme}://${SITE_DOMAIN}/"
echo "  Admin login:  ${scheme}://${SITE_DOMAIN}/admin/login"
if [ "$CI_MODE" = "1" ]; then
  echo "  CI profile:   self-signed internal TLS — use 'curl -k --http2 ${scheme}://${SITE_DOMAIN}/'."
fi
echo "  Health (local): http://127.0.0.1:${APP_PORT}/readyz"
if [ "$admin_created" = "1" ]; then
  echo
  echo "Admin account created (record the password now — it is not stored):"
  echo "  Email:    ${ADMIN_EMAIL}"
  echo "  Password: ${admin_password}"
else
  echo
  echo "Admin account was not created (if this is a re-run, ${ADMIN_EMAIL} likely already exists)."
  echo "Reset the password from the admin UI or create another account with:"
  echo "  docker compose -f deploy/docker-compose.yml --env-file .env exec -T app app admin create --email <email> --password-stdin --admin"
fi
