package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"

	"myproduct/internal/contentcfg"
)

// contentSiteConfig is the Site declaration view shared with the exported
// app.SiteLangFor / app.SiteContentRouteOptions seams, so example and the Site
// profile derive route options from one implementation.
func contentSiteConfig(defaultLang, siteLang string) app.SiteConfig {
	return app.SiteConfig{
		DefaultLang: defaultLang,
		Lang:        siteLang,
		MultiLang:   true,
		Collections: contentcfg.Collections(),
	}
}

// contentRouteOptions is the single content RouteOptions source for the
// runtime hook (cmd/render builds the same options with its own registrar).
func contentRouteOptions(defaultLang, siteLang, baseURL string) content.RouteOptions {
	return app.SiteContentRouteOptions(contentSiteConfig(defaultLang, siteLang), baseURL)
}

// installContentRenderHooks wires the content render seams: routes, <html
// lang>, sitemap lastmod/alternates/sharding and the 301 redirect wrapper.
func installContentRenderHooks(a *app.App, defaultLang, siteLanguage string) {
	pool := a.Pool()
	collections := contentcfg.Collections()
	a.SetRenderHooks(app.RenderHooks{
		Routes: func(_ context.Context, db *pgxpool.Pool, baseURL string) error {
			return content.RegisterRoutes(globalRenderRegistrar{},
				func(context.Context) (*pgxpool.Pool, error) { return db, nil },
				contentRouteOptions(defaultLang, siteLanguage, baseURL))
		},
		LangFor:                app.SiteLangFor(contentSiteConfig(defaultLang, siteLanguage)),
		SitemapLastmod:         app.ContentSitemapLastmod(pool, defaultLang, collections),
		SitemapLastmodBatch:    app.ContentSitemapLastmodBatch(pool, defaultLang, collections),
		SitemapShardSize:       contentSitemapShardSize(),
		SitemapShardPrefix:     renderx.DefaultSitemapShardPathPrefix,
		SitemapAlternates:      app.ContentSitemapAlternates(pool, defaultLang, collections),
		SitemapAlternatesBatch: app.ContentSitemapAlternatesBatch(pool, defaultLang, collections),
		SitemapCacheTTL:        contentSitemapCacheTTL(),
		WrapDocument: func(next http.Handler) http.Handler {
			return content.RedirectMiddleware(pool, contentRouteOptions(defaultLang, siteLanguage, ""), next)
		},
	})
}

// contentSitemapShardSize reads SITEMAP_SHARD_SIZE: 0/empty keeps the
// single-file sitemap (zero-value behavior); a positive size turns
// /sitemap.xml into a sitemap index once the URL count exceeds it. A
// malformed or negative value degrades to 0 with a warning rather than
// affecting startup.
func contentSitemapShardSize() int {
	raw := strings.TrimSpace(env("SITEMAP_SHARD_SIZE", ""))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		slog.Warn("SITEMAP_SHARD_SIZE 非法（须为非负整数），按 0 处理", "value", raw)
		return 0
	}
	return n
}

// contentSitemapCacheTTL reads SITEMAP_CACHE_TTL: empty or "0" keeps per-request
// generation (zero-value behavior); a positive Go duration caches the shared
// sitemap base snapshot and materialized shard slices. Malformed or negative
// values degrade to 0 with a warning.
func contentSitemapCacheTTL() time.Duration {
	raw := strings.TrimSpace(env("SITEMAP_CACHE_TTL", ""))
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		slog.Warn("SITEMAP_CACHE_TTL 非法（须为非负 Go duration，如 30s/5m），按 0 处理", "value", raw)
		return 0
	}
	return d
}

// contentIngestUsers parses the optional non-admin ingest allowlist.
// CONTENT_INGEST_USER_IDS is the framework-era name; BLOG_INGEST_USER_IDS is
// kept as a fallback for existing deployments.
func contentIngestUsers() map[string]bool {
	raw := env("CONTENT_INGEST_USER_IDS", "")
	if raw == "" {
		raw = env("BLOG_INGEST_USER_IDS", "")
	}
	users := map[string]bool{}
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			users[id] = true
		}
	}
	return users
}

func contentIndexNow(log *slog.Logger, baseURL string) renderx.IndexNowDeps {
	key := strings.TrimSpace(env("INDEXNOW_KEY", ""))
	var client *http.Client
	if baseURL != "" && key != "" {
		c, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
		if err != nil {
			log.Warn("content indexnow client", "err", err)
		} else {
			client = c
		}
	}
	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = u.Host
	}
	return renderx.IndexNowDeps{Key: key, Host: host, Client: client}
}

// contentOnChanged delegates to the framework's exported content change hook
// (reverse clause: one implementation shared with the Site profile).
func contentOnChanged(log *slog.Logger, pool *pgxpool.Pool, defaultLang string, collections []content.Collection, baseURL string, idx renderx.IndexNowDeps) func(context.Context, content.Change) {
	return app.ContentOnChanged(log, pool, defaultLang, collections, baseURL, idx)
}

type contentRuntime struct {
	hooks        content.Hooks
	allowedUsers map[string]bool
	siteURL      string
	indexNow     renderx.IndexNowDeps
}

// mountContent mounts the content ingest + admin surfaces and builds the hooks
// shared with the MCP service.
func mountContent(a *app.App, uploadsStore *storagex.LocalBackend, defaultLang string) contentRuntime {
	log := a.Logger()
	pool := a.Pool()
	baseURL, baseWarn := app.ValidatedBaseURL(env("PUBLIC_BASE_URL", ""))
	if baseWarn != "" {
		log.Warn(baseWarn)
	}
	// Mirrors the Site profile's siteContentURL fallback: feeds and MCP links
	// absolutize against PUBLIC_BASE_URL when valid, else APP_URL (Config
	// SiteURL). Leaving it empty made RSS GUIDs root-relative in dev.
	contentURL := baseURL
	if contentURL == "" {
		if v, _ := app.ValidatedBaseURL(a.Config().SiteURL); v != "" {
			contentURL = v
		}
	}
	idx := contentIndexNow(log, baseURL)
	allowed := contentIngestUsers()
	collections := contentcfg.Collections()
	hooks := content.Hooks{
		OnChanged: contentOnChanged(log, pool, defaultLang, collections, baseURL, idx),
	}
	content.MountIngest(a.Mux(), content.IngestDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.Auditor(), Hooks: hooks,
		Collections: collections, DefaultLang: defaultLang, AllowedUsers: allowed,
	})
	content.MountAdmin(a.Mux(), content.AdminDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.Auditor(), Hooks: hooks,
		Collections: collections, DefaultLang: defaultLang,
		Guard: adminhttp.PlatformAdminGuard(),
	})
	// Public RSS 2.0 / JSON Feed 1.1 endpoints, one pair per configured
	// collection and language. They share RouteOptions with the content
	// routes so feed URLs, item URLs and language paths stay in lockstep.
	content.MountFeeds(a.Mux(),
		func(context.Context) (*pgxpool.Pool, error) { return pool, nil },
		contentRouteOptions(defaultLang, a.Config().Lang, contentURL))
	return contentRuntime{hooks: hooks, allowedUsers: allowed, siteURL: contentURL, indexNow: idx}
}

// seedContent inserts the two demo entries once. It is idempotent on
// (collection, lang, slug): re-running never overwrites an edited entry.
func seedContent(ctx context.Context, pool *pgxpool.Pool) error {
	posts := []content.EntryInput{
		{
			Slug:       "hello-renderx",
			Title:      "标记 static，得到完整 HTML",
			SeoTitle:   "renderx：标记 static 得到完整 HTML",
			Keywords:   "renderx,ssr,静态页面",
			Tags:       []string{"renderx", "ssr"},
			Lang:       content.DefaultLang,
			BodyFormat: "markdown",
			Excerpt: "在 routes.tsx 里给路由标上 render: 'static'，Go 侧注册一个 Loader——" +
				"爬虫和用户拿到的就是带 <title> 与正文的服务端渲染 HTML，单二进制直出。",
			Content: "ploykit 渲染层把『静态化』收敛成路由表里的一行配置：`/blog/:slug` 标记 `render: 'static'`，" +
				"Go 侧注册 `blog.BySlug` 取数，其余交给框架。\n\n" +
				"构建期（`cmd/render prerender`）用 esbuild 把 `entry-server.tsx` 打成单文件 IIFE，" +
				"喂进内嵌的 QuickJS 沙箱（wazero，零 CGo）渲染成 HTML；无 Loader 的页面（如首页）直接预渲染进 embed，" +
				"有 Loader 的页面运行期按需渲染并落分层缓存。\n\n" +
				"你此刻看到的这篇页面，就是运行期现场渲染的产物：响应里有 `<title>`（useSEO 注入）、" +
				"article 正文、`__PLOYKIT_PROPS__` props script 和 hydrate 入口——零 Node 进程。",
		},
		{
			Slug:       "quickjs-inside",
			Title:      "单二进制里的 QuickJS",
			SeoTitle:   "QuickJS in a single binary",
			Keywords:   "quickjs,wazero,ssr",
			Tags:       []string{"renderx", "quickjs"},
			Lang:       content.DefaultLang,
			BodyFormat: "markdown",
			Excerpt: "渲染引擎是 vendor 进 platform/renderx 的 QuickJS（wazero 移植）：启动 ~7ms、求值 ~53ms、" +
				"单页渲染 ~1ms——CGO_ENABLED=0 之下唯一的单二进制 SSR 方案。",
			Content: "为什么不用 Node sidecar：部署模型要求『make build 产出一个 app.exe』，进程内渲染是硬约束。\n\n" +
				"M0 三候选实测定版 Gaurav-Gosain/quickjs（buke API 的 wazero 移植）：内存上限有效、" +
				"零 CGo、渲染 1.0ms median；fork 补了槽位泄漏/64KB 截断/ForceClose 三个补丁。\n\n" +
				"沙箱不注入 `fetch/window/document`——页面渲染期摸 `window` 会在构建期预渲染时爆炸（A1 断言），" +
				"永不静默给爬虫发空页。数据一律走 Go Loader，渲染是 (组件, props) → HTML 的纯函数。",
		},
	}
	for _, p := range posts {
		p.Description = p.Excerpt
		if err := content.ValidateEntryInput(&p, content.DefaultLang); err != nil {
			return err
		}
		if _, found, err := content.AdminGetBySlug(ctx, pool, contentcfg.BlogKey, p.Lang, p.Slug); err != nil {
			return err
		} else if found {
			continue
		}
		svc := content.NewService(pool, content.Hooks{})
		e, err := svc.Create(ctx, contentcfg.BlogKey, p, "seed")
		if err != nil {
			return err
		}
		if _, err := svc.Publish(ctx, contentcfg.BlogKey, e.ID); err != nil {
			return err
		}
	}
	return nil
}
