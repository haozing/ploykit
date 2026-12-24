
# Frontend stage: install the npm workspaces and build packages/* + example/web
# (Vite). The .dockerignore keeps node_modules/dist out of the build context —
# everything here is built from source.
FROM node:22-alpine AS web
WORKDIR /src
COPY . .
RUN npm ci
RUN npm run build

# Build with -tags capx so the real render pipeline (platform/capx + chromedp)
# is COMPILED and type-checked into this artifact. This is a build-time decision,
# not a runtime one: the untagged build swaps in render/stub.go and every render
# would be a permanent E_NOT_CONFIGURED even on a host with Chrome installed.
# At runtime the capability is still gated per request (capx.Available() ==
# false when Chrome/ffmpeg are absent, answering 503 E_NOT_CONFIGURED), so this
# image stays safe to ship without the binaries — mount them (or bake a
# chrome+ffmpeg stage into the runtime image) to enable rendering.
FROM golang:1.27.1 AS build
ENV CGO_ENABLED=0 GOPROXY=https://goproxy.cn,direct
# nodejs only runs tools/precompress.mjs after prerender (Debian's node 18+
# covers node:zlib brotli / node:fs/promises).
RUN apt-get update \
    && apt-get install -y --no-install-recommends nodejs \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY . .
# Frontend build outputs from the web stage: hoisted root node_modules,
# packages/* (built dist + source), example/web/node_modules (postinstall
# copied the react family) and the Vite bundle.
COPY --from=web /src/node_modules ./node_modules
COPY --from=web /src/packages ./packages
COPY --from=web /src/example/web/node_modules ./example/web/node_modules
COPY --from=web /src/example/web/dist ./example/web/dist
# SSR bundle + prerender tree -> brotli sidecars -> embed into cmd/app/frontend.
RUN cd example && go run ./cmd/render prerender
RUN node tools/precompress.mjs example/web/dist
RUN rm -rf example/cmd/app/frontend \
    && mkdir -p example/cmd/app/frontend \
    && cp -r example/web/dist/. example/cmd/app/frontend/
WORKDIR /src/example
RUN CGO_ENABLED=0 go build -tags capx -o /out/app ./cmd/app

# Runtime note (deliberate, documented boundary): this stage ships the Go
# binary only — no Chrome, no ffmpeg. To enable video rendering, either mount
# them and point CAPX_CHROME_PATH / CAPX_FFMPEG_PATH at the mounted binaries,
# or extend this stage (apt/apk install chromium + ffmpeg). Leaving them out
# keeps project CRUD / preview / editing fully functional (the capability is
# optional and degrades per request, never at boot).
FROM alpine:3.22
# The Go binary embeds time/tzdata (platform/cronx), so schedule timezones
# resolve without /usr/share/zoneinfo; install tzdata too so shell/system
# tooling inside the container sees the same zone names.
RUN apk add --no-cache tzdata
COPY --from=build /out/app /usr/local/bin/app
ENV ADDR=:8030
EXPOSE 8030
ENTRYPOINT ["app"]
