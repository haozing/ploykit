#!/usr/bin/env bash
# Prepare a --local generated site for a Docker build (used by the fresh-site
# CI job and `make fresh-site`).
#
# `ploykit new-site <dir> --local` writes host-absolute development links:
#   web/package.json  "@ploykit/ui": "file:/abs/repo/packages/ui"
#   go.mod            "replace github.com/haozing/ploykit => /abs/repo"
# Those paths do not exist inside a Docker build context. This script vendors
# the framework checkout into <site>/local/framework (Go source + built
# @ploykit/* package dist/src) and rewrites both files to relative paths:
#   web/package.json  "file:../local/framework/packages/ui"
#   go.mod            "replace github.com/haozing/ploykit => ./local/framework"
# The site directory then builds identically on the host and in the Dockerfile
# (docker-compose.yml uses the site root as build context, and local/ is not
# excluded by .dockerignore).
#
# Published (non-local) sites need none of this: their deps resolve from the
# Go module proxy and npm registry. Running this script against one is a no-op.
#
# Usage: tools/prepare-local-site.sh <site-dir>
#
# Prerequisites: the framework packages must be built first
# (`npm ci && npm run build` at the repository root) so packages/*/dist ships
# inside local/framework; the script fails early when a dist is missing.
set -euo pipefail

usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
  usage
  exit 0
fi

if [ $# -ne 1 ]; then
  echo "prepare-local-site: usage: $0 <site-dir>" >&2
  exit 2
fi

SITE_DIR="$1"
if [ ! -d "$SITE_DIR" ]; then
  echo "prepare-local-site: site directory not found: $SITE_DIR" >&2
  exit 1
fi
SITE_DIR="$(cd "$SITE_DIR" && pwd)"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

for required in .ploykit-template.json go.mod web/package.json; do
  if [ ! -f "$SITE_DIR/$required" ]; then
    echo "prepare-local-site: $SITE_DIR is not a generated site (missing $required)" >&2
    exit 1
  fi
done

if ! command -v node >/dev/null 2>&1; then
  echo "prepare-local-site: node is required (needed to rewrite web/package.json and go.mod)" >&2
  exit 1
fi

# A local site has a replace to an absolute checkout and file: @ploykit deps.
if ! grep -qE '^replace github\.com/haozing/ploykit => ' "$SITE_DIR/go.mod"; then
  echo "prepare-local-site: $SITE_DIR is not a --local site (no framework replace in go.mod); nothing to do."
  exit 0
fi

for pkg in client runtime hooks ui vite; do
  if [ ! -f "$REPO_ROOT/packages/$pkg/dist/index.js" ]; then
    echo "prepare-local-site: missing packages/$pkg/dist/index.js — run 'npm ci && npm run build' at $REPO_ROOT first." >&2
    exit 1
  fi
done

VENDOR_DIR="$SITE_DIR/local/framework"
echo "prepare-local-site: vendoring framework checkout into $VENDOR_DIR ..."
rm -rf "$SITE_DIR/local"
mkdir -p "$VENDOR_DIR"

# Copy the framework module (sources + built packages dist), excluding VCS,
# dependencies, docs, and unrelated sibling modules. GNU tar is available on
# Linux and in Git Bash; exclude patterns are a mix of exact paths and
# basename matches so nested node_modules never leak in.
tar -C "$REPO_ROOT" \
  --exclude='./.git' \
  --exclude='./.github' \
  --exclude='./node_modules' \
  --exclude='./example' \
  --exclude='./factory' \
  --exclude='./tovideo' \
  --exclude='./docs' \
  --exclude='./_pgscratch' \
  --exclude='./.audit-parts' \
  --exclude='./.zcode' \
  --exclude='./.idea' \
  --exclude='./.vscode' \
  --exclude='.DS_Store' \
  --exclude='.env' \
  --exclude='.env.*' \
  --exclude='node_modules' \
  --exclude='*.exe' \
  --exclude='*.exe~' \
  --exclude='*.log' \
  -cf - . | tar -C "$VENDOR_DIR" -xf -

# Rewrite host-absolute dev links to the vendored relative paths. Both files
# are rewritten in place from node so this works identically on Linux and
# Windows Git Bash.
node - "$SITE_DIR" <<'NODE'
const fs = require('node:fs');
const path = require('node:path');

const siteDir = process.argv[2];
const pkgPath = path.join(siteDir, 'web', 'package.json');
let pkgText = fs.readFileSync(pkgPath, 'utf8');
let rewritten = pkgText.replace(
  /"file:[^"]*\/packages\/(client|runtime|hooks|ui|vite)"/g,
  '"file:../local/framework/packages/$1"'
);
if (rewritten === pkgText) {
  // Accept an already-prepared tree (idempotent re-run), but fail when the
  // site somehow has no local @ploykit file: dependency at all.
  if (!/file:\.\.\/local\/framework\/packages\//.test(pkgText)) {
    console.error('prepare-local-site: web/package.json has no local @ploykit file: dependencies');
    process.exit(1);
  }
}
if (!/"@ploykit\/ui":\s*"file:\.\.\/local\/framework\/packages\/ui"/.test(rewritten)) {
  console.error('prepare-local-site: failed to rewrite @ploykit/* dependencies in web/package.json');
  process.exit(1);
}
fs.writeFileSync(pkgPath, rewritten, 'utf8');

const goModPath = path.join(siteDir, 'go.mod');
const goModText = fs.readFileSync(goModPath, 'utf8');
const goModTarget = 'replace github.com/haozing/ploykit => ./local/framework';
const goModRe = /^replace github\.com\/haozing\/ploykit => .*$/m;
if (!goModRe.test(goModText)) {
  console.error('prepare-local-site: go.mod has no replace directive for github.com/haozing/ploykit');
  process.exit(1);
}
fs.writeFileSync(goModPath, goModText.replace(goModRe, goModTarget), 'utf8');
NODE

echo "prepare-local-site: done."
echo "  web/package.json -> file:../local/framework/packages/<pkg>"
echo "  go.mod           -> replace github.com/haozing/ploykit => ./local/framework"
