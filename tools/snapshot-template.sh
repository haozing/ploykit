#!/usr/bin/env bash
# Sync embedded template payloads from templates/site.
#
# Go's //go:embed refuses to embed a directory that contains a nested go.mod
# ("in different module"), and the root module's `go build ./...` skips nested
# modules. This script therefore maintains:
#
#   1. templates/_embedded/site/          — copy of templates/site with the
#      go.mod renamed to go.mod.tmpl (Go-safe embedded tree for
#      github.com/haozing/ploykit/templates); the _embedded directory is
#      ignored by `go list ./...`.
#   2. cmd/ploykit/embedded/history/<v>/  — exact byte copy of templates/site
#      (nested go.mod makes `go build ./...` skip it).
#   3. cmd/ploykit/embedded/history/<v>.tar.gz — deterministic archive of the
#      history snapshot; cmd/ploykit embeds it via //go:embed all:embedded/history
#      (Go skips the nested module subdirectory and embeds the archive).
#
# Run after any template edit. The drift tests fail if this is forgotten.
#
# Usage: tools/snapshot-template.sh [version]
#   version defaults to versions.json "template".
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

version="${1:-$(sed -n 's/.*"template"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$root/versions.json" | head -n 1)}"
if [ -z "$version" ]; then
  echo "snapshot-template: could not read template version from versions.json" >&2
  exit 1
fi
# The version becomes a path component under cmd/ploykit/embedded/history and
# is passed to `rm -rf` via copy_tree — reject anything that is not a plain
# semver (no slashes, no "..", no absolute paths).
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$ ]] || [[ "$version" == *..* ]]; then
  echo "snapshot-template: invalid version '$version' (expected semver like 0.1.6, no path separators)" >&2
  exit 2
fi

src="$root/templates/site"
history_root="$root/cmd/ploykit/embedded/history"
dest="$history_root/$version"
live="$root/templates/_embedded/site"
archive="$history_root/$version.tar.gz"
case "$dest" in
  "$history_root"/*) ;;
  *) echo "snapshot-template: refusing destination outside $history_root: $dest" >&2; exit 2 ;;
esac
case "$archive" in
  "$history_root"/*) ;;
  *) echo "snapshot-template: refusing archive outside $history_root: $archive" >&2; exit 2 ;;
esac
mkdir -p "$history_root"

if [ ! -d "$src" ]; then
  echo "snapshot-template: missing $src" >&2
  exit 1
fi

# is_excluded REL — build outputs, dependencies, secrets and VCS metadata that
# must never be copied into a generated site or an embedded snapshot.
is_excluded() {
  local rel="$1"
  case "$rel" in
    .git|.git/*|.DS_Store|*/.DS_Store)
      return 0
      ;;
    .env|.env.*|*/.env|*/.env.*)
      # Never snapshot local secrets; keep the example file as template docs.
      case "$rel" in
        .env.example|*/.env.example) return 1 ;;
        *) return 0 ;;
      esac
      ;;
    web/node_modules/*|node_modules/*|*/node_modules/*|web/dist/*|renderx-cache/*|uploads/*|data/*|app|app.exe)
      return 0
      ;;
    cmd/app/frontend/*)
      if [ "$rel" != "cmd/app/frontend/.placeholder" ]; then
        return 0
      fi
      ;;
  esac
  return 1
}

copy_tree() {
  local dst="$1" rename_gomod="$2"
  rm -rf "$dst"
  mkdir -p "$dst"
  local count=0
  local old_pwd list
  old_pwd="$PWD"
  list=$(mktemp "${TMPDIR:-/tmp}/snapshot-template.XXXXXX")
  cd "$src"
  if ! find . -type f -print0 > "$list"; then
    cd "$old_pwd"
    rm -f "$list"
    echo "snapshot-template: find failed under $src" >&2
    return 1
  fi
  while IFS= read -r -d '' f; do
    local rel="${f#./}"
    if is_excluded "$rel"; then
      continue
    fi
    local target="$rel"
    if [ "$rename_gomod" = "1" ] && [ "$rel" = "go.mod" ]; then
      target="go.mod.tmpl"
    fi
    mkdir -p "$dst/$(dirname "$target")"
    cp -p "$f" "$dst/$target"
    count=$((count + 1))
  done < "$list"
  rm -f "$list"
  cd "$old_pwd"
  echo "$count"
}

history_count=$(copy_tree "$dest" 0)
live_count=$(copy_tree "$live" 1)

tar -C "$dest" \
  --sort=name \
  --mtime='@0' \
  --owner=0 --group=0 --numeric-owner \
  -czf "$archive" .

echo "snapshot-template: history $version: $history_count files -> ${dest#"$root"/} (+ ${archive#"$root"/})"
echo "snapshot-template: embedded live: $live_count files -> ${live#"$root"/}"
