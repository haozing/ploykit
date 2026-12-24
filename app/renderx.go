package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// RenderHooks are the product-provided seams into the renderx shell. The
// profile configures them via App.SetRenderHooks before the shell mounts.
type RenderHooks struct {
	// Routes registers Paths/Loader/Dep entries before renderx.Reconcile
	// (content/blog route tables). baseURL is the validated absolute origin
	// ("" when PUBLIC_BASE_URL is unset or invalid). nil = no product routes.
	Routes func(ctx context.Context, pool *pgxpool.Pool, baseURL string) error
	// LangFor overrides the document <html lang> per request path.
	LangFor func(path string) string
	// SitemapFilter optionally excludes routes/locations from /sitemap.xml
	// (nil keeps every registered route). Products use it for noindex shells
	// or admin-only static pages that must not appear in the sitemap.
	SitemapFilter func(spec renderx.RouteSpec, location string, params renderx.Params) bool
	// SitemapLastmod supplies per-URL lastmod for /sitemap.xml.
	SitemapLastmod func(ctx context.Context, spec renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool)
	// SitemapLastmodBatch supplies batched lastmod for one materialized
	// sitemap range (keyed by root-relative location). When set, locations it
	// covers do not invoke SitemapLastmod; SitemapLastmod stays the fallback
	// for misses (and for other callers/tests).
	SitemapLastmodBatch func(ctx context.Context, queries []renderx.SitemapQuery) (map[string]time.Time, error)
	// SitemapShardSize enables sitemap sharding when > 0: once the URL count
	// exceeds this size, /sitemap.xml serves a <sitemapindex> and the shard
	// handler serves ${SitemapShardPrefix}/sitemap-<n>.xml. Zero (default)
	// keeps the single-file <urlset> behavior.
	SitemapShardSize int
	// SitemapShardPrefix is the URL path prefix the shard handler is mounted
	// under. Empty uses renderx.DefaultSitemapShardPathPrefix ("/sitemaps").
	SitemapShardPrefix string
	// SitemapAlternates returns hreflang alternates for one root-relative
	// sitemap location ("/blog/hello"); nil emits no xhtml:link elements.
	SitemapAlternates func(location string) []renderx.SitemapAlternate
	// SitemapAlternatesBatch supplies batched hreflang alternates for one
	// materialized sitemap range. When set, locations it covers do not invoke
	// SitemapAlternates; SitemapAlternates stays the fallback for misses.
	SitemapAlternatesBatch func(ctx context.Context, queries []renderx.SitemapQuery) (map[string][]renderx.SitemapAlternate, error)
	// SitemapCacheTTL caches the sitemap base snapshot and materialized shard
	// slices for this duration when positive; zero keeps per-request
	// generation. The primary and shard handlers share one service (and thus
	// one cache) via renderx.NewSitemapHandlers.
	SitemapCacheTTL time.Duration
	// WrapDocument wraps the renderx handler inside traffic/gzip (e.g. the
	// blog's redirect middleware).
	WrapDocument func(next http.Handler) http.Handler
}

// sitemapOptionsFromHooks maps RenderHooks' sitemap seams onto renderx's
// SitemapOptions. It is a pure function so the hooks→options mapping is
// unit-testable without assembling the render pipeline. The shard prefix is
// resolved to its default here so the same value drives both the handler
// option and the mux route pattern.
func sitemapOptionsFromHooks(h RenderHooks) renderx.SitemapOptions {
	opts := renderx.SitemapOptions{
		Filter:          h.SitemapFilter,
		Lastmod:         h.SitemapLastmod,
		LastmodBatch:    h.SitemapLastmodBatch,
		ShardSize:       h.SitemapShardSize,
		ShardPathPrefix: h.SitemapShardPrefix,
		Alternates:      h.SitemapAlternates,
		AlternatesBatch: h.SitemapAlternatesBatch,
		CacheTTL:        h.SitemapCacheTTL,
	}
	if opts.ShardPathPrefix == "" {
		opts.ShardPathPrefix = renderx.DefaultSitemapShardPathPrefix
	}
	return opts
}

type renderDeps struct {
	mux         *webx.Mux
	pool        *pgxpool.Pool
	frontend    fs.FS // rooted dist FS
	cacheDir    string
	wrap        func(http.Handler) http.Handler
	baseURL     string
	indexNowKey string
	lang        string
	hooks       RenderHooks
	// extraHead optionally returns response-time head entries injected into
	// every HTML response (site_verification_meta). nil = no injection.
	extraHead func(ctx context.Context, path string) []renderx.HeadEntry
	log       *slog.Logger
}

// ValidatedBaseURL normalizes PUBLIC_BASE_URL into a usable origin: trailing
// slashes trimmed; empty input passes through as "" (unset); malformed input
// returns "" plus a warning string for the caller to log.
func ValidatedBaseURL(raw string) (string, string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Sprintf("PUBLIC_BASE_URL %q 不是绝对 http(s) origin（如 https://example.com），按未设置处理", raw)
	}
	return raw, ""
}

// mountRenderx assembles the render pipeline and registers the SEO companion
// routes on mux. wrap (the traffic-counting middleware, nil = identity) is
// applied to the companions too so crawler fetches of them are counted.
//
// SEO companions across the three startup states:
//   - /robots.txt always serves (static config).
//   - /{key}.txt (IndexNow ownership verification) serves whenever INDEXNOW_KEY
//     is set — static content, valid in every startup state (mounted next to
//     robots, before the SSR bundle check).
//   - /sitemap.xml serves when PUBLIC_BASE_URL holds a valid absolute origin
//     AND the render pipeline is enabled (the route table comes from the SSR
//     bundle). Both missing pieces are loudly logged, and robots.txt never
//     carries a Sitemap: line pointing at a route that is not mounted.
func mountRenderx(ctx context.Context, d renderDeps) (h http.Handler, eng *renderx.EnginePool, ok bool, err error) {
	log := d.log
	if log == nil {
		log = slog.Default()
	}
	wrap := d.wrap
	if wrap == nil {
		wrap = func(h http.Handler) http.Handler { return h }
	}

	// PUBLIC_BASE_URL must be an absolute http(s) origin: anything else would
	// silently emit non-absolute <loc> values (a wrong origin in an SEO file
	// is worse than no file) — treat it as unset, with a warning.
	baseURL, baseWarn := ValidatedBaseURL(d.baseURL)
	if baseWarn != "" {
		log.Warn(baseWarn)
	}

	mountRobots := func(sitemapURL string) {
		// GET-only patterns: non-GET/HEAD requests fall through the mux's
		// method mismatch (or the catch-all's MethodsNotAllowed) to 405
		// instead of executing sitemap/robots generation and answering 200.
		d.mux.Handle("GET /robots.txt", wrap(renderx.RobotsHandler(renderx.RobotsOptions{
			SitemapURL: sitemapURL,
			// App shell pages (CSR routes) only carry an empty root and are
			// worthless to crawl; APIs and uploaded objects likewise.
			// /__renderx/ is the internal props-on-navigation endpoint.
			Disallow: []string{"/api/", "/uploads/", "/app", "/account", "/settings", "/admin", "/dev/", "/__renderx/"},
		})))
	}

	// IndexNow ownership verification: https://host/{key}.txt returns the key
	// verbatim. Mounted whenever INDEXNOW_KEY is set — static content, same
	// zone as robots.txt and registered before the SSR bundle check so the
	// degraded mode (no bundle) still serves it. The key is env-driven so
	// rotating it is a config change + restart, no rebuild; a malformed key
	// panics in IndexNowKeyHandler at construction time (config errors stop
	// boot). Registered as a literal "/" + key + ".txt" — Go 1.22 ServeMux
	// wildcards must span a whole path segment, and the literal route is
	// exactly the URL the protocol fetches.
	if key := d.indexNowKey; key != "" {
		d.mux.Handle("GET /"+key+".txt", wrap(renderx.IndexNowKeyHandler(key)))
	}

	fe := d.frontend
	bundle, err := fs.ReadFile(fe, "ssr-bundle.js")
	if err != nil {
		// Degraded mode (no SSR bundle): the route table does not exist, so no
		// sitemap route is mounted — robots.txt still serves, but without the
		// Sitemap line (never point crawlers at an unmounted route).
		mountRobots("")
		log.Warn("renderx 未启用：/sitemap.xml 未挂载（robots.txt 服务时不带 Sitemap 指针）")
		return nil, nil, false, nil
	}
	manifestData, err := fs.ReadFile(fe, filepath.ToSlash(filepath.Join(".vite", "manifest.json")))
	if err != nil {
		return nil, nil, false, fmt.Errorf("embed 缺 .vite/manifest.json（SSR 产物与客户端资产不配套）: %w", err)
	}
	assets, err := renderx.ParseViteManifest(manifestData, "")
	if err != nil {
		return nil, nil, false, err
	}
	buildID := renderx.ViteBuildID(manifestData)

	// Shell head inheritance + og absolutization (same capability as
	// cmd/render, active via ViteAssets): runtime SSR documents inherit the
	// shell's favicon/theme-color/modulepreload and html/body attributes;
	// PUBLIC_BASE_URL (validated above) absolutizes relative og:* values.
	assets.Shell = shellHeadFromFS(fe, log)
	assets.BaseURL = baseURL

	// TanStack SSR: the SSR bundle needs the prelude shims (URLSearchParams /
	// AbortController), supplied by renderx (Go copy of the TS PRELUDE_SHIMS
	// constant, pinned by platform/renderx tests).
	eng, err = renderx.NewEnginePool(bundle, renderx.PoolOptions{Prelude: renderx.TanstackPrelude()})
	if err != nil {
		return nil, eng, false, fmt.Errorf("SSR bundle 求值: %w", err)
	}
	routes, err := eng.Routes(ctx)
	if err != nil {
		return nil, eng, false, fmt.Errorf("路由表询问: %w", err)
	}

	if d.hooks.Routes != nil {
		if err := d.hooks.Routes(ctx, d.pool, baseURL); err != nil {
			return nil, eng, false, err
		}
	}

	if err := renderx.Reconcile(routes); err != nil {
		return nil, eng, false, fmt.Errorf("注册表对账: %w", err)
	}

	// Server half of props-on-navigation (@ploykit/runtime/router-tanstack
	// createPropsLoader): on SPA navigation the client fetches props; non-static
	// pages or pages without a Loader answer 204 and the client renders its
	// empty state. Same authorization surface as the page itself; must be
	// mounted before renderx.Handler's catch-all — Go 1.22 ServeMux routes by
	// pattern specificity, so the literal pattern naturally beats "/".
	d.mux.Handle("GET /__renderx/props", wrap(renderx.PropsHandler(renderx.PropsHandlerDeps{
		Routes: routes,
		Warn:   func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) },
	})))

	if baseURL != "" {
		sitemapURL := baseURL + "/sitemap.xml"
		mountRobots(sitemapURL)
		sitemapOpts := sitemapOptionsFromHooks(d.hooks)
		// One shared sitemapService for the primary index/urlset and every
		// shard: the base URL snapshot (and, with CacheTTL > 0, the cache) is
		// shared instead of each handler enumerating Paths independently.
		sitemapPrimary, sitemapShard := renderx.NewSitemapHandlers(routes, baseURL, sitemapOpts)
		d.mux.Handle("GET /sitemap.xml", wrap(sitemapPrimary))
		if sitemapOpts.ShardSize > 0 {
			// Subtree pattern: the shard handler owns last-segment validation
			// (^sitemap-([1-9][0-9]*)\.xml$) and answers 404 for everything
			// else under the prefix, so one mount covers every shard URL
			// ${baseURL}${ShardPathPrefix}/sitemap-<n>.xml. The traffic wrap
			// applies so crawler shard fetches are counted like /sitemap.xml.
			d.mux.Handle("GET "+sitemapOpts.ShardPathPrefix+"/", wrap(sitemapShard))
		}
	} else {
		mountRobots("")
		log.Warn("PUBLIC_BASE_URL 未设置或非法：/sitemap.xml 未挂载（robots.txt 仍服务）")
	}

	disk, err := storagex.NewLocal(d.cacheDir)
	if err != nil {
		return nil, eng, false, fmt.Errorf("缓存目录 %s: %w", d.cacheDir, err)
	}
	cache, err := renderx.NewLayeredCache(renderx.CacheConfig{BuildID: buildID, Disk: disk})
	if err != nil {
		return nil, eng, false, err
	}
	if err := cache.PurgeForeign(ctx, buildID); err != nil {
		return nil, eng, false, fmt.Errorf("清异代缓存: %w", err)
	}

	prerenderFS, err := fs.Sub(fe, "prerender")
	if err != nil {
		return nil, eng, false, err
	}

	h = renderx.Handler(renderx.HandlerDeps{
		PrerenderFS: prerenderFS,
		SPA:         FrontendHandler(fe),
		Cache:       cache,
		Renderer:    eng,
		Routes:      routes,
		BuildID:     buildID,
		Assets:      assets,
		Lang:        d.lang,
		LangFor:     d.hooks.LangFor,
		// Response-time head injection (site_verification_meta snapshot): the
		// callback runs per HTML response, never enters cached HTML/cache keys,
		// and its digest chains into the document ETag (renderx semantics).
		ExtraHead: d.extraHead,
		// Unknown paths fall back to 404 (S-12): only HTML shell documents are
		// downgraded to 404 — humans still get the shell bytes (client routing
		// boots normally), crawlers see an honest 404 instead of an indexable
		// thin shell. Real static files the SPA handler serves (assets/favicon)
		// keep their real status codes (audit 2026-10-26 P0 regression).
		UnknownPath: renderx.UnknownPathNotFound,
		// Unmatched writes fall back to 405: renderx as the "/" catch-all
		// receives every request no route claimed, and POST/PATCH/DELETE used
		// to get the SPA shell + 200 — clients checking only status read that
		// as "write succeeded" (zhanoo.com walkthrough 2026-12-13). The SPA
		// handler chain serves no writes, so it can switch to 405 as well.
		Methods: renderx.MethodsNotAllowed,
	})
	return h, eng, true, nil
}

// shellHeadFromFS parses the Vite shell out of the embedded frontend output
// so assembled documents inherit the shell head (favicon/theme-color/
// modulepreload) and html/body attributes. A missing index.html (unbuilt
// checkout) degrades to zero value with a warning — rendering still works.
func shellHeadFromFS(fe fs.FS, log *slog.Logger) renderx.ShellHead {
	if log == nil {
		log = slog.Default()
	}
	data, err := fs.ReadFile(fe, "index.html")
	if err != nil {
		log.Warn("embed 缺 index.html：壳 head（favicon/theme-color/modulepreload）不继承")
		return renderx.ShellHead{}
	}
	return renderx.ParseShellHead(string(data))
}

// packageRenderRegistrar adapts renderx's package-level registration
// functions to the shared RouteRegistrar interface (content/blog provide
// their own RegisterRoutes over this shape).
type packageRenderRegistrar struct{}

func (packageRenderRegistrar) RegisterPaths(pattern string, fn renderx.PathsFn) {
	renderx.RegisterPaths(pattern, fn)
}

func (packageRenderRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	renderx.RegisterLoader(pattern, fn)
}

func (packageRenderRegistrar) RegisterDep(pagePattern, dependsOnPattern string) {
	renderx.RegisterDep(pagePattern, dependsOnPattern)
}

// renderControl implements RenderControl against renderx's package-level
// registry functions.
type renderControl struct{}

func (renderControl) RegisterPaths(pattern string, fn renderx.PathsFn) {
	renderx.RegisterPaths(pattern, fn)
}

func (renderControl) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	renderx.RegisterLoader(pattern, fn)
}

func (renderControl) RegisterDep(pagePattern, dependsOnPattern string) {
	renderx.RegisterDep(pagePattern, dependsOnPattern)
}

func (renderControl) Invalidate(ctx context.Context, pattern string, params renderx.Params) error {
	return renderx.Invalidate(ctx, pattern, params)
}

func (renderControl) IndexNow(ctx context.Context, deps renderx.IndexNowDeps, urls []string) error {
	return renderx.IndexNow(ctx, deps, urls)
}
