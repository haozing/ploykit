#!/usr/bin/env bash
# End-to-end smoke test for a running generated ploykit site (behind Caddy).
#
# Verifies the deploy chain rather than just liveness:
#   1. /healthz, /readyz (with a short retry window)
#   2. / (200 + <title>), /robots.txt, /sitemap.xml (root + /guides locs)
#   3. HTTP/2 negotiation through Caddy (`curl -I --http2`)
#   4. Session flow with CSRF rotation: GET /config -> POST /auth/login ->
#      GET /config (rotated token)
#   5. Asset upload: multipart POST /api/content/guides/assets -> 200 with a
#      URL; GET that URL returns 200 with identical bytes
#   6. Content flow: ingest a draft guide, verify it is not public yet, publish
#      it, fetch /guides/<slug> (200 with the title)
#   7. Verification meta + ETag: capture /'s ETag, PUT
#      site_verification_meta, wait past the snapshot TTL, then request / with
#      the stale If-None-Match -> must be 200 (not 304) with the meta injected.
#   8. Upload persistence (when SMOKE_RECREATE_CMD is set): run that command
#      (e.g. recreate the app container), wait for /readyz again, re-fetch the
#      uploaded URL and require 200 with identical bytes; fails clearly if the
#      uploads volume is missing.
#
# Required environment:
#   BASE_URL        public site origin (e.g. https://localhost)
#   ADMIN_EMAIL     platform-admin email created by scripts/site-up.sh
#   ADMIN_PASSWORD  that account's password
# Optional:
#   CURL_EXTRA      extra curl flags (e.g. "-k" for self-signed TLS; -k is
#                   always passed because CI uses Caddy's internal CA)
#   SMOKE_ALLOW_NO_HTTP2=1  skip the HTTP/2 assertion when the local curl was
#                   built without HTTP/2 and the Node http2 fallback also fails
#                   (CI leaves this unset: must fail)
#   SMOKE_RECREATE_CMD  shell command run via bash -c after the upload test to
#                   recreate the app container (e.g. `cd site && docker compose
#                   ... up -d --force-recreate --no-deps --wait app`); the
#                   uploaded asset must still be served afterwards
#   SMOKE_UPLOAD_URL_FILE  optional path; the absolute URL of the uploaded
#                   asset is written there for out-of-band rechecks
set -euo pipefail

usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
  usage
  exit 0
fi

BASE_URL="${BASE_URL:-}"
ADMIN_EMAIL="${ADMIN_EMAIL:-}"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-}"
CURL_EXTRA="${CURL_EXTRA:-}"

if [ -z "$BASE_URL" ] || [ -z "$ADMIN_EMAIL" ] || [ -z "$ADMIN_PASSWORD" ]; then
  echo "site-smoke: BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD are required." >&2
  usage >&2
  exit 2
fi

BASE_URL="${BASE_URL%/}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/site-smoke.XXXXXX")"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

COOKIE_JAR="$TMP_DIR/cookies.txt"
: > "$COOKIE_JAR"

curl_extra=()
if [ -n "$CURL_EXTRA" ]; then
  # Deliberate word splitting: CURL_EXTRA is a flag string like "-k".
  # shellcheck disable=SC2206
  curl_extra=($CURL_EXTRA)
fi

pass() { printf 'SMOKE PASS: %s\n' "$*"; }

fail() {
  printf 'SMOKE FAIL: %s\n' "$*" >&2
  exit 1
}

fail_with_body() {
  local msg="$1" body_file="${2:-}"
  printf 'SMOKE FAIL: %s\n' "$msg" >&2
  if [ -n "$body_file" ] && [ -s "$body_file" ]; then
    printf -- '--- response body (first 800 bytes) ---\n' >&2
    head -c 800 "$body_file" >&2 || true
    printf '\n---\n' >&2
  fi
  exit 1
}

# request METHOD URL OUT [extra curl args...] -> prints the HTTP status code.
# Uses the shared cookie jar so CSRF/session cookies persist across calls.
request() {
  local method="$1" url="$2" out="$3"
  shift 3
  local code
  if ! code=$(curl -skS --max-time 30 "${curl_extra[@]}" \
      -b "$COOKIE_JAR" -c "$COOKIE_JAR" \
      -X "$method" -o "$out" -w '%{http_code}' "$@" "$url"); then
    fail "$method $url: curl request failed"
  fi
  printf '%s' "$code"
}

expect_code() {
  local label="$1" got="$2" body_file="$3"
  shift 3
  local want
  for want in "$@"; do
    if [ "$got" = "$want" ]; then
      pass "$label (HTTP $got)"
      return 0
    fi
  done
  fail_with_body "$label: HTTP $got, want $*" "$body_file"
}

assert_contains() {
  local label="$1" file="$2" needle="$3"
  if ! grep -qF -- "$needle" "$file"; then
    fail_with_body "$label: response does not contain '$needle'" "$file"
  fi
  pass "$label contains $needle"
}

# json_get KEY FILE: read a top-level string field. Prefers node (always present
# for the site toolchain and reliable on Windows/Git Bash where python3 may be a
# Microsoft Store placeholder), then python3/python, then a sed match (Go emits
# compact single-line JSON).
json_get() {
  local key="$1" file="$2"
  if command -v node >/dev/null 2>&1; then
    node -e '
const fs = require("node:fs");
try {
  const data = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
  const value = data && data[process.argv[1]];
  if (typeof value === "string") process.stdout.write(value);
} catch {}
' "$key" "$file"
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "$key" "$file" <<'PY'
import json, sys
try:
    with open(sys.argv[2], encoding="utf-8") as fh:
        data = json.load(fh)
except Exception:
    sys.exit(0)
value = data.get(sys.argv[1]) if isinstance(data, dict) else None
if isinstance(value, str):
    sys.stdout.write(value)
PY
  elif command -v python >/dev/null 2>&1; then
    python - "$key" "$file" <<'PY'
import json, sys
try:
    with open(sys.argv[2], encoding="utf-8") as fh:
        data = json.load(fh)
except Exception:
    sys.exit(0)
value = data.get(sys.argv[1]) if isinstance(data, dict) else None
if isinstance(value, str):
    sys.stdout.write(value)
PY
  else
    sed -nE 's/.*"'"$key"'"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' "$file" | head -n 1 || true
  fi
}

json_escape() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

wait_for_200() {
  local label="$1" url="$2" out="$3" attempts="${4:-60}" delay="${5:-1}"
  local attempt=1 code="000"
  while [ "$attempt" -le "$attempts" ]; do
    if code=$(curl -skS --max-time 5 "${curl_extra[@]}" \
        -b "$COOKIE_JAR" -c "$COOKIE_JAR" \
        -o "$out" -w '%{http_code}' "$url" 2>/dev/null) && [ "$code" = "200" ]; then
      pass "$label (HTTP 200 after $attempt attempt(s))"
      return 0
    fi
    sleep "$delay"
    attempt=$((attempt + 1))
  done
  fail_with_body "$label: did not return HTTP 200 within ${attempts}s (last status: $code)" "$out"
}

echo "==> Site smoke starting (BASE_URL=$BASE_URL)"

# --- 1. health endpoints (retry in case site-up returned just before Caddy) ---
wait_for_200 "GET /healthz" "$BASE_URL/healthz" "$TMP_DIR/healthz.out" 30 1
wait_for_200 "GET /readyz" "$BASE_URL/readyz" "$TMP_DIR/readyz.out" 60 1

# --- 2. public static surfaces -------------------------------------------------
home_out="$TMP_DIR/home.html"
home_headers="$TMP_DIR/home.headers"
code=$(request GET "$BASE_URL/" "$home_out" -D "$home_headers")
expect_code "GET /" "$code" "$home_out" 200
if ! grep -qE '<title>[^<]+</title>' "$home_out"; then
  fail_with_body "GET /: missing non-empty <title>" "$home_out"
fi
pass "GET / has non-empty <title>"

OLD_ETAG=$(tr -d '\r' < "$home_headers" | awk 'tolower($1) == "etag:" { print $2; exit }')
if [ -z "$OLD_ETAG" ]; then
  fail "GET / did not return an ETag header (needed for the verification-meta conditional check)"
fi
pass "captured / ETag $OLD_ETAG"

robots_out="$TMP_DIR/robots.txt"
code=$(request GET "$BASE_URL/robots.txt" "$robots_out")
expect_code "GET /robots.txt" "$code" "$robots_out" 200

sitemap_out="$TMP_DIR/sitemap.xml"
code=$(request GET "$BASE_URL/sitemap.xml" "$sitemap_out")
expect_code "GET /sitemap.xml" "$code" "$sitemap_out" 200
assert_contains "GET /sitemap.xml" "$sitemap_out" "<loc>${BASE_URL}/</loc>"
assert_contains "GET /sitemap.xml" "$sitemap_out" "<loc>${BASE_URL}/guides</loc>"

# --- 3. HTTP/2 through Caddy ---------------------------------------------------
if ! curl -V | grep -qi 'HTTP2'; then
  # Many Windows/mingw curl builds lack HTTP/2. Fall back to Node's http2
  # client (always available for the site toolchain) so the Caddy HTTP/2
  # assertion still runs instead of being skipped.
  h2_node_out="$TMP_DIR/home-h2.node.out"
  h2_node_err="$TMP_DIR/h2-node.err"
  if command -v node >/dev/null 2>&1 && node - "$BASE_URL" >"$h2_node_out" 2>"$h2_node_err" <<'NODE'
const http2 = require('node:http2');
const origin = new URL(process.argv[2]).origin;
const client = http2.connect(origin, { rejectUnauthorized: false });
let settled = false;
const finish = (code, msg) => {
  if (settled) return;
  settled = true;
  if (msg) console.log(msg);
  client.close();
  process.exit(code);
};
client.on('error', (err) => finish(1, 'http2 client error: ' + err.message));
const req = client.request({ ':method': 'HEAD', ':path': '/' });
let status = 0;
req.on('response', (headers) => { status = Number(headers[':status']); });
req.on('error', (err) => finish(1, 'http2 request error: ' + err.message));
req.on('end', () => {
  const alpn = client.alpnProtocol;
  if (status === 200 && alpn === 'h2') finish(0, `HTTP/2 200 alpn=${alpn}`);
  else finish(1, `unexpected status=${status} alpn=${alpn || 'none'}`);
});
req.setTimeout(15000, () => finish(1, 'http2 request timed out'));
req.end();
NODE
  then
    pass "Caddy serves HTTP/2 (via node http2 client: $(tr -d '\r\n' < "$h2_node_out"))"
  elif [ "${SMOKE_ALLOW_NO_HTTP2:-0}" = "1" ]; then
    echo "SMOKE WARN: local curl lacks HTTP/2 support and node client check failed; skipping HTTP/2 assertion (SMOKE_ALLOW_NO_HTTP2=1)"
  else
    fail "local curl lacks HTTP/2 support and node HTTP/2 check failed: $(tr '\n' ' ' < "$h2_node_err")"
  fi
else
  h2_headers="$TMP_DIR/home-h2.headers"
  if ! curl -skI --http2 --max-time 30 "${curl_extra[@]}" "$BASE_URL/" >"$h2_headers" 2>"$TMP_DIR/h2.err"; then
    fail "HTTP/2 HEAD $BASE_URL/ failed: $(tr '\n' ' ' < "$TMP_DIR/h2.err")"
  fi
  h2_status=$(tr -d '\r' < "$h2_headers" | head -n 1)
  if ! printf '%s\n' "$h2_status" | grep -qE '^HTTP/2(\.0)? 200'; then
    fail "Caddy did not answer HTTP/2 200 (status line: ${h2_status:-<empty>})"
  fi
  pass "Caddy serves HTTP/2 (status line: $h2_status)"
fi

# --- 4. session login with CSRF rotation --------------------------------------
cfg0="$TMP_DIR/config0.json"
code=$(request GET "$BASE_URL/config" "$cfg0")
expect_code "GET /config (anonymous)" "$code" "$cfg0" 200
T0="$(json_get csrf_token "$cfg0" || true)"
if [ -z "$T0" ]; then
  fail_with_body "GET /config (anonymous): missing csrf_token" "$cfg0"
fi
pass "captured anonymous CSRF token"

login_req="$TMP_DIR/login-request.json"
printf '{"email":"%s","password":"%s"}\n' \
  "$(json_escape "$ADMIN_EMAIL")" "$(json_escape "$ADMIN_PASSWORD")" > "$login_req"
login_out="$TMP_DIR/login.json"
code=$(request POST "$BASE_URL/auth/login" "$login_out" \
  -H "Content-Type: application/json" \
  -H "X-CSRF-Token: $T0" \
  -H "Origin: $BASE_URL" \
  --data-binary "@$login_req")
expect_code "POST /auth/login" "$code" "$login_out" 200
pass "logged in as $ADMIN_EMAIL"

# Login rotates the CSRF token; re-fetch /config with the updated cookie jar.
cfg1="$TMP_DIR/config1.json"
code=$(request GET "$BASE_URL/config" "$cfg1")
expect_code "GET /config (session)" "$code" "$cfg1" 200
T1="$(json_get csrf_token "$cfg1" || true)"
if [ -z "$T1" ]; then
  fail_with_body "GET /config (session): missing rotated csrf_token" "$cfg1"
fi
if [ "$T1" = "$T0" ]; then
  fail "login did not rotate CSRF token (session CSRF token equals anonymous token)"
fi
pass "captured rotated CSRF token"

# --- 5. asset upload -> URL -> fetch ------------------------------------------
# 1x1 transparent PNG placeholder (68 bytes); content/http.go validates the
# bytes with http.DetectContentType and serves the returned /uploads/... URL.
upload_png="$TMP_DIR/smoke-upload.png"
upload_png_b64='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='
if ! printf '%s' "$upload_png_b64" | base64 -d > "$upload_png" 2>/dev/null; then
  printf '%s' "$upload_png_b64" | base64 -D > "$upload_png"
fi
if [ ! -s "$upload_png" ]; then
  fail "could not decode the placeholder PNG (base64 required)"
fi

upload_out="$TMP_DIR/upload.json"
# Feed the PNG through stdin (`@-`) so the multipart file part works on
# native Windows curl/Git Bash too (no MSYS path translation inside -F).
code=$(request POST "$BASE_URL/api/content/guides/assets" "$upload_out" \
  -H "X-CSRF-Token: $T1" \
  -H "Origin: $BASE_URL" \
  -F "file=@-;type=image/png;filename=smoke.png" < "$upload_png")
expect_code "POST /api/content/guides/assets" "$code" "$upload_out" 200 201
UPLOAD_KEY="$(json_get key "$upload_out" || true)"
UPLOAD_URL="$(json_get url "$upload_out" || true)"
if [ -z "$UPLOAD_KEY" ] || [ -z "$UPLOAD_URL" ]; then
  fail_with_body "POST /api/content/guides/assets: response missing key/url" "$upload_out"
fi
case "$UPLOAD_URL" in
  http://*|https://*) UPLOAD_TARGET="$UPLOAD_URL" ;;
  /*) UPLOAD_TARGET="$BASE_URL$UPLOAD_URL" ;;
  *) UPLOAD_TARGET="$BASE_URL/$UPLOAD_URL" ;;
esac
if [ -n "${SMOKE_UPLOAD_URL_FILE:-}" ]; then
  printf '%s\n' "$UPLOAD_TARGET" > "$SMOKE_UPLOAD_URL_FILE"
  pass "wrote uploaded asset URL to $SMOKE_UPLOAD_URL_FILE"
fi
upload_get="$TMP_DIR/upload-get.png"
code=$(request GET "$UPLOAD_TARGET" "$upload_get")
expect_code "GET $UPLOAD_URL" "$code" "$upload_get" 200
if ! cmp -s "$upload_png" "$upload_get"; then
  fail "GET $UPLOAD_URL returned different bytes than uploaded"
fi
pass "uploaded asset round-trips (key $UPLOAD_KEY, $(wc -c < "$upload_png" | tr -d ' ') bytes)"

# --- 6. content ingest -> publish -> public render ----------------------------
STAMP="$(date -u +%Y%m%d%H%M%S)-$$"
SLUG="smoke-guide-${STAMP}"
TITLE="Smoke Guide ${STAMP}"
guide_md="$TMP_DIR/guide.md"
cat > "$guide_md" <<EOF
---
title: ${TITLE}
slug: ${SLUG}
excerpt: End-to-end smoke entry created by tools/site-smoke.sh.
description: End-to-end smoke entry created by tools/site-smoke.sh.
tags: [smoke, e2e]
lang: en
---

# ${TITLE}

This entry proves ingest, publish and SSR rendering work through the Caddy
reverse proxy on the deployed stack.
EOF

ingest_out="$TMP_DIR/ingest.json"
code=$(request POST "$BASE_URL/api/content/guides/ingest" "$ingest_out" \
  -H "Content-Type: text/markdown" \
  -H "X-CSRF-Token: $T1" \
  -H "Origin: $BASE_URL" \
  --data-binary "@$guide_md")
expect_code "POST /api/content/guides/ingest" "$code" "$ingest_out" 200 201
ENTRY_ID="$(json_get id "$ingest_out" || true)"
ENTRY_SLUG="$(json_get slug "$ingest_out" || true)"
if [ -z "$ENTRY_ID" ]; then
  fail_with_body "ingest response: missing entry id" "$ingest_out"
fi
if [ -z "$ENTRY_SLUG" ]; then
  ENTRY_SLUG="$SLUG"
fi
pass "ingested draft $ENTRY_SLUG (id $ENTRY_ID)"

draft_out="$TMP_DIR/draft.html"
code=$(request GET "$BASE_URL/guides/$ENTRY_SLUG" "$draft_out")
expect_code "GET /guides/$ENTRY_SLUG before publish" "$code" "$draft_out" 404

publish_out="$TMP_DIR/publish.json"
code=$(request POST "$BASE_URL/api/content/guides/admin/entries/$ENTRY_ID/publish" "$publish_out" \
  -H "Content-Type: application/json" \
  -H "X-CSRF-Token: $T1" \
  -H "Origin: $BASE_URL" \
  --data '{}')
expect_code "POST /api/content/guides/admin/entries/$ENTRY_ID/publish" "$code" "$publish_out" 200

article_out="$TMP_DIR/article.html"
code=$(request GET "$BASE_URL/guides/$ENTRY_SLUG" "$article_out")
expect_code "GET /guides/$ENTRY_SLUG" "$code" "$article_out" 200
assert_contains "GET /guides/$ENTRY_SLUG" "$article_out" "$TITLE"

# --- 7. site_verification_meta + stale ETag -> 200 with injected meta ---------
settings_out="$TMP_DIR/settings.json"
code=$(request PUT "$BASE_URL/api/admin/settings/site_verification_meta" "$settings_out" \
  -H "Content-Type: application/json" \
  -H "X-CSRF-Token: $T1" \
  -H "Origin: $BASE_URL" \
  --data '{"value":"google-site-verification|smoke-test-token-123"}')
expect_code "PUT /api/admin/settings/site_verification_meta" "$code" "$settings_out" 200

# DefaultVerifyMetaTTL is 1s; wait past it so the snapshot refreshes.
sleep 2

home_after_out="$TMP_DIR/home-after.html"
home_after_headers="$TMP_DIR/home-after.headers"
code=$(request GET "$BASE_URL/" "$home_after_out" \
  -D "$home_after_headers" \
  -H "If-None-Match: $OLD_ETAG")
expect_code "GET / with stale If-None-Match after verification meta change" "$code" "$home_after_out" 200
assert_contains "GET / after verification meta" "$home_after_out" "google-site-verification"
assert_contains "GET / after verification meta" "$home_after_out" "smoke-test-token-123"

NEW_ETAG=$(tr -d '\r' < "$home_after_headers" | awk 'tolower($1) == "etag:" { print $2; exit }')
if [ -z "$NEW_ETAG" ]; then
  fail "GET / after verification meta did not return an ETag header"
fi
if [ "$NEW_ETAG" = "$OLD_ETAG" ]; then
  fail "ETag did not change after verification meta injection (still $OLD_ETAG)"
fi
pass "ETag changed after verification meta injection"

# --- 8. upload persistence across app container recreate ---------------------
if [ -n "${SMOKE_RECREATE_CMD:-}" ]; then
  echo "==> Recreating the app container (SMOKE_RECREATE_CMD)"
  if ! bash -c "$SMOKE_RECREATE_CMD"; then
    fail "SMOKE_RECREATE_CMD failed: $SMOKE_RECREATE_CMD"
  fi
  wait_for_200 "GET /readyz after app recreate" "$BASE_URL/readyz" "$TMP_DIR/readyz-recreated.out" 90 1

  persist_out="$TMP_DIR/upload-after-recreate.png"
  code=$(request GET "$UPLOAD_TARGET" "$persist_out")
  if [ "$code" != "200" ]; then
    fail_with_body "GET $UPLOAD_URL after app recreate: HTTP $code — the uploaded asset did not survive container recreation (check the app service's persistent uploads volume mount at /app/uploads)" "$persist_out"
  fi
  if ! cmp -s "$upload_png" "$persist_out"; then
    fail "GET $UPLOAD_URL after app recreate: bytes differ from the uploaded file (uploaded $(wc -c < "$upload_png" | tr -d ' ') bytes, fetched $(wc -c < "$persist_out" | tr -d ' ') bytes)"
  fi
  pass "uploaded asset persisted across app container recreate (HTTP 200, identical bytes)"
else
  echo "SMOKE INFO: SMOKE_RECREATE_CMD not set; skipping container-recreate upload persistence check"
fi

echo "SMOKE OK"
