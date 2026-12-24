#
# Multi-stage build for a generated site. The build context is the site root
# (deploy/docker-compose.yml uses `context: ..` with `dockerfile: deploy/Dockerfile`).
#
# This expects the standalone generated-site layout: @ploykit/* resolves from
# npm and github.com/haozing/ploykit resolves from the Go module proxy.
# Template-in-place development (repo-local replace / file: links) uses
# `make build` on the host instead.
#
# Build chain: Vite client bundle (node) -> cmd/render prerender (Go, writes
# ssr-bundle.js + prerender/) -> brotli sidecars (node) -> embed into
# cmd/app/frontend -> untagged Go binary (the Site profile has no capx render
# pipeline; example keeps -tags capx).

# Optional mirror overrides for restricted networks. Defaults keep upstream
# registries; pass --build-arg (or set the matching env vars consumed by
# deploy/docker-compose.yml) when those hosts are unreachable:
#   APK_MIRROR   e.g. https://mirrors.aliyun.com/alpine (replaces dl-cdn.alpinelinux.org/alpine)
#   NPM_REGISTRY e.g. https://registry.npmmirror.com
#   GOPROXY      e.g. https://goproxy.cn,direct
# --- Stage 1: frontend (Vite client bundle) ---------------------------------
FROM node:22-alpine AS web
ARG NPM_REGISTRY=
WORKDIR /src/web

# Copy the whole site context, not just web/: --local generated sites resolve
# @ploykit/* from local/framework/packages (the checkout vendored by
# tools/prepare-local-site.sh), so those packages must be present before
# npm install. Published sites ignore local/ because it is absent.
COPY . /src
RUN if [ -n "$NPM_REGISTRY" ]; then npm config set registry "$NPM_REGISTRY"; fi \
    && if [ -f package-lock.json ]; then npm ci; else npm install; fi
RUN npm run build

# --- Stage 2: prerender + precompress + Go binary ---------------------------
FROM golang:1.27-alpine AS build
ARG APK_MIRROR=
ARG GOPROXY=
ARG PUBLIC_BASE_URL=
# nodejs only runs tools/precompress.mjs (zlib brotli sidecars) after prerender
# has written the SSR bundle and prerender tree.
RUN if [ -n "$APK_MIRROR" ]; then \
      sed -i "s#https://dl-cdn.alpinelinux.org/alpine#$APK_MIRROR#g" /etc/apk/repositories; \
    fi \
    && apk add --no-cache nodejs
WORKDIR /src

# Copy the full context before Go module resolution: --local generated sites
# carry a relative replace (./local/framework) and need the vendored checkout
# in place for module resolution. Published sites pin github.com/haozing/ploykit
# from the Go module proxy and need `go mod tidy` to record its go.sum entry
# (the template's local replace means the published checksum is absent).
COPY . .
RUN if [ -n "$GOPROXY" ]; then go env -w GOPROXY="$GOPROXY"; fi \
    && if grep -q '^replace github\.com/haozing/ploykit' go.mod; then \
         go mod download; \
       else \
         go mod tidy; \
       fi

# web/node_modules supplies both esbuild's SSR bundle resolution (react,
# tanstack, ...) and the @ploykit/* source aliases (PackagesDir points at
# web/node_modules/@ploykit for standalone sites). web/dist is the Vite build
# the prerender step reconciles its route table against.
COPY --from=web /src/web/node_modules ./web/node_modules
COPY --from=web /src/web/dist ./web/dist

# Build the SSR bundle + static prerender tree, then brotli sidecars for the
# final asset set (including ssr-bundle.js written by prerender). PUBLIC_BASE_URL
# is a build-time input for canonical/og absolute URLs (falls back to the
# site.yaml domain in cmd/render when empty).
RUN PUBLIC_BASE_URL="$PUBLIC_BASE_URL" go run ./cmd/render prerender
RUN node tools/precompress.mjs web/dist

# Embed the complete dist tree (manifest, prerender/, ssr bundle, .br sidecars).
RUN rm -rf cmd/app/frontend \
    && mkdir -p cmd/app/frontend \
    && cp -r web/dist/. cmd/app/frontend/
RUN CGO_ENABLED=0 go build -o /out/app ./cmd/app

# --- Stage 3: runtime --------------------------------------------------------
FROM alpine:3.22
ARG APK_MIRROR=
# ca-certificates/tzdata for outbound HTTPS + local time; non-root by default.
RUN if [ -n "$APK_MIRROR" ]; then \
      sed -i "s#https://dl-cdn.alpinelinux.org/alpine#$APK_MIRROR#g" /etc/apk/repositories; \
    fi \
    && apk add --no-cache ca-certificates tzdata \
    && addgroup -S app && adduser -S -G app app \
    && mkdir -p /app/uploads && chown -R app:app /app
COPY --from=build /out/app /usr/local/bin/app
WORKDIR /app
USER app
ENV ADDR=:8030
EXPOSE 8030
ENTRYPOINT ["app"]
