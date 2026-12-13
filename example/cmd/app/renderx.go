package main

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

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5/pgxpool"

	"myproduct/internal/blog"
)

// renderxHandler assembles the render pipeline and registers the SEO
// companion routes on mux. wrap (the traffic-counting middleware, nil =
// identity) is applied to the companions too so crawler fetches of them are
// counted.
//
// SEO companions across the three startup states:
//   - /robots.txt always serves (static config).
//   - /{key}.txt (IndexNow 归属验证文件) serves whenever INDEXNOW_KEY is set —
//     static content, valid in every startup state (mounted next to robots,
//     before the SSR bundle check).
//   - /sitemap.xml serves when PUBLIC_BASE_URL holds a valid absolute origin
//     AND the render pipeline is enabled (the route table comes from the SSR
//     bundle). Both missing pieces are loudly logged, and robots.txt never
//     carries a Sitemap: line pointing at a route that is not mounted.
func renderxHandler(ctx context.Context, mux *webx.Mux, pool *pgxpool.Pool, cacheDir string, wrap func(http.Handler) http.Handler) (h http.Handler, eng *renderx.EnginePool, ok bool, err error) {
	if wrap == nil {
		wrap = func(h http.Handler) http.Handler { return h }
	}

	// PUBLIC_BASE_URL must be an absolute http(s) origin: anything else would
	// silently emit non-absolute <loc> values (a wrong origin in an SEO file
	// is worse than no file) — treat it as unset, with a warning.
	baseURL, baseWarn := validatedBaseURL(env("PUBLIC_BASE_URL", ""))
	if baseWarn != "" {
		slog.Warn(baseWarn)
	}

	mountRobots := func(sitemapURL string) {
		mux.Handle("/robots.txt", wrap(renderx.RobotsHandler(renderx.RobotsOptions{
			SitemapURL: sitemapURL,
			// 应用壳页（CSR 路由）只有空 root，抓了也是空页；API 与上传对象同理。
			// /__renderx/ 是客户端取 Loader props 的内部端点（props-on-navigation），
			// 不进索引。
			Disallow: []string{"/api/", "/uploads/", "/app", "/account", "/settings", "/admin", "/dev/", "/__renderx/"},
		})))
	}

	// IndexNow 归属验证文件：https://host/{key}.txt 返回 key 原文。INDEXNOW_KEY
	// 设置即挂载——静态内容，与 robots.txt 同区、在下方 SSR bundle 检查之前
	// 注册，降级模式（无 bundle）下同样服务。key 由 env 驱动，换 key 只改配置
	// 重启、免重建；格式非法（8–128 个 [a-zA-Z0-9-]）由 IndexNowKeyHandler 在
	// 构造期 panic，把配置错误拦在启动期。装配期以字面量注册 "/"+key+".txt"
	// ——Go 1.22 ServeMux 通配符必须覆盖整段路径（"/{key}.txt" 不是合法
	// pattern），而字面量路由恰好就是协议抓取的唯一 URL，无损。
	if key := env("INDEXNOW_KEY", ""); key != "" {
		mux.Handle("/"+key+".txt", wrap(renderx.IndexNowKeyHandler(key)))
	}

	fe, err := fs.Sub(frontendFS, "frontend")
	if err != nil {
		return nil, nil, false, err
	}
	bundle, err := fs.ReadFile(fe, "ssr-bundle.js")
	if err != nil {
		// Degraded mode (no SSR bundle): the route table does not exist, so no
		// sitemap route is mounted — robots.txt still serves, but without the
		// Sitemap line (never point crawlers at an unmounted route).
		mountRobots("")
		slog.Warn("renderx 未启用：/sitemap.xml 未挂载（robots.txt 服务时不带 Sitemap 指针）")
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

	// 壳 head 继承 + og 绝对化基址（与 cmd/render 同一能力，随 ViteAssets
	// 生效）：运行时 SSR 文档继承壳的 favicon/theme-color/modulepreload 与
	// html/body 属性；PUBLIC_BASE_URL（已在上方校验）做相对 og:* 的绝对化。
	assets.Shell = shellHeadFromFS(fe)
	assets.BaseURL = baseURL

	// TanStack SSR（router-tanstack 迁移）：SSR bundle 需要 prelude 补编
	// （URLSearchParams / AbortController shim），由 renderx 提供（TS 常量
	// PRELUDE_SHIMS 的 Go 副本，platform/renderx 的测试守漂移）。
	eng, err = renderx.NewEnginePool(bundle, renderx.PoolOptions{Prelude: renderx.TanstackPrelude()})
	if err != nil {
		return nil, eng, false, fmt.Errorf("SSR bundle 求值: %w", err)
	}
	routes, err := eng.Routes(ctx)
	if err != nil {
		return nil, eng, false, fmt.Errorf("路由表询问: %w", err)
	}

	defaultLang := blogDefaultLang()
	siteLanguage := siteLang()
	blog.RegisterRoutes(globalBlogRegistrar{},
		func(context.Context) (*pgxpool.Pool, error) { return pool, nil },
		blog.RouteOptions{DefaultLang: defaultLang, SiteLang: siteLanguage, SiteURL: baseURL, PageSize: 12})

	if err := renderx.Reconcile(routes); err != nil {
		return nil, eng, false, fmt.Errorf("注册表对账: %w", err)
	}

	// props-on-navigation 的服务端半边（@ploykit/runtime/router-tanstack
	// createPropsLoader）：SPA 导航到 Loader 页时客户端取 props；非 static 页
	// 或无 Loader 返回 204，客户端按空态渲染。与页面同一授权面（marketing 页
	// 全公开），挂载位置必须在 renderx.Handler 的兜底之前——Go 1.22 ServeMux
	// 按 pattern 特异性路由，字面量 pattern 天然优先于 "/" 兜底。
	mux.Handle("GET /__renderx/props", wrap(renderx.PropsHandler(renderx.PropsHandlerDeps{
		Routes: routes,
		Warn:   func(format string, args ...any) { slog.Warn(fmt.Sprintf(format, args...)) },
	})))

	if baseURL != "" {
		sitemapURL := baseURL + "/sitemap.xml"
		mountRobots(sitemapURL)
		mux.Handle("/sitemap.xml", wrap(renderx.SitemapHandler(routes, baseURL, renderx.SitemapOptions{
			Lastmod: blogSitemapLastmod(pool, defaultLang),
		})))
	} else {
		mountRobots("")
		slog.Warn("PUBLIC_BASE_URL 未设置或非法：/sitemap.xml 未挂载（robots.txt 仍服务）")
	}

	disk, err := storagex.NewLocal(cacheDir)
	if err != nil {
		return nil, eng, false, fmt.Errorf("缓存目录 %s: %w", cacheDir, err)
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
		SPA:         frontendHandler(),
		Cache:       cache,
		Renderer:    eng,
		Routes:      routes,
		BuildID:     buildID,
		Assets:      assets,
		Lang:        siteLanguage,
		LangFor:     blogLangFor(defaultLang, siteLanguage),
		// 未知路径按 404 兜底（S-12）：只有 HTML 壳文档被降级为 404——
		// 人仍然拿到壳字节（客户端路由照常启动渲染），爬虫看到诚实的
		// 404 而非可收录的薄壳；SPA 处理器服务的真实静态文件（assets/
		// favicon）保持原状态码（2026-10-26 审计 P0 回归）。example 的
		// CSR 应用页（/app、/admin/* 等非内容页）深链以 404+壳 服务：
		// 渲染照常、不被收录，符合预期；静态内容页走 embed/cache/render
		// 层不受此策略影响。
		UnknownPath: renderx.UnknownPathNotFound,
		// 未匹配的写请求按 405 兜底：renderx 作为 "/" 兜底会接到所有没有
		// 路由认领的请求，过去对 POST/PATCH/DELETE 一律回 SPA 壳 + 200——
		// 只看状态码的客户端会读成"写入成功"（zhanoo.com 走查 2026-12-13）。
		// example 的 SPA 处理器链不承接任何写请求，可以切到 405；
		// frontendHandler 自身也补了同一语义，两个挂载点行为一致。
		Methods: renderx.MethodsNotAllowed,
	})
	return h, eng, true, nil
}

// shellHeadFromFS 从内嵌前端产物里解析 Vite 壳，供文档组装继承壳 head
// （favicon/theme-color/modulepreload）与 html/body 属性。缺 index.html
// （未构建的 checkout）降级为零值并告警——渲染照常，只是不继承。
func shellHeadFromFS(fe fs.FS) renderx.ShellHead {
	data, err := fs.ReadFile(fe, "index.html")
	if err != nil {
		slog.Warn("embed 缺 index.html：壳 head（favicon/theme-color/modulepreload）不继承")
		return renderx.ShellHead{}
	}
	return renderx.ParseShellHead(string(data))
}

// validatedBaseURL normalizes PUBLIC_BASE_URL into a usable origin: trailing
// slashes trimmed; empty input passes through as "" (unset); malformed input
// returns "" plus a warning string for the caller to log.
func validatedBaseURL(raw string) (string, string) {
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

// globalBlogRegistrar adapts renderx's package-level registration functions to
// the shared blog.RegisterRoutes interface (cmd/render passes its Registry
// instead; one registration source, two hosts).
type globalBlogRegistrar struct{}

func (globalBlogRegistrar) RegisterPaths(pattern string, fn renderx.PathsFn) {
	renderx.RegisterPaths(pattern, fn)
}

func (globalBlogRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	renderx.RegisterLoader(pattern, fn)
}

func (globalBlogRegistrar) RegisterDep(pagePattern, dependsOnPattern string) {
	renderx.RegisterDep(pagePattern, dependsOnPattern)
}

// siteLang is the language of the site chrome (nav, footer, admin). It is
// deliberately separate from BLOG_DEFAULT_LANG: a blog in English on a
// Chinese site must not relabel every other page's <html lang>.
func siteLang() string {
	lang := blog.NormalizeLang(env("SITE_LANG", "zh-CN"))
	if !blog.ValidLang(lang) {
		slog.Warn("SITE_LANG 非法，回落到 zh-CN", "value", lang)
		return "zh-CN"
	}
	return lang
}

func blogDefaultLang() string {
	lang := blog.NormalizeLang(env("BLOG_DEFAULT_LANG", siteLang()))
	if !blog.ValidLang(lang) {
		slog.Warn("BLOG_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang()
	}
	return lang
}

// blogLangFor picks <html lang> per path: a language-prefixed blog page uses
// its own language, an unprefixed blog page uses BLOG_DEFAULT_LANG, and every
// non-blog page keeps SITE_LANG.
func blogLangFor(defaultLang, site string) func(string) string {
	return func(path string) string {
		const prefix = "/blog/lang/"
		if strings.HasPrefix(path, prefix) {
			rest := strings.TrimPrefix(path, prefix)
			if i := strings.IndexByte(rest, '/'); i > 0 {
				if lang := rest[:i]; blog.ValidLang(lang) {
					return lang
				}
			} else if blog.ValidLang(rest) {
				return rest
			}
			return defaultLang
		}
		if path == "/blog" || strings.HasPrefix(path, "/blog/") {
			return defaultLang
		}
		return site
	}
}

// blogSitemapLastmod gives each blog URL an honest modified timestamp. Query
// failures degrade to a plain <loc> (never a 500 sitemap).
func blogSitemapLastmod(pool *pgxpool.Pool, defaultLang string) func(context.Context, renderx.RouteSpec, string, renderx.Params) (time.Time, bool) {
	return func(ctx context.Context, _ renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool) {
		lang := defaultLang
		if params != nil && params["lang"] != "" {
			lang = params["lang"]
		}
		switch {
		case params != nil && params["slug"] != "":
			t, ok, err := blog.PostUpdated(ctx, pool, lang, params["slug"])
			if err != nil {
				slog.Warn("sitemap lastmod post", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case params != nil && params["tag"] != "":
			t, ok, err := blog.TagUpdated(ctx, pool, lang, params["tag"])
			if err != nil {
				slog.Warn("sitemap lastmod tag", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case strings.HasPrefix(location, "/blog/lang/") && params != nil && params["lang"] != "":
			t, ok, err := blog.MaxPublishedUpdated(ctx, pool, lang)
			if err != nil {
				slog.Warn("sitemap lastmod language", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case location == "/blog" || strings.HasPrefix(location, "/blog/page/"):
			t, ok, err := blog.MaxPublishedUpdated(ctx, pool, defaultLang)
			if err != nil {
				slog.Warn("sitemap lastmod list", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		}
		return time.Time{}, false
	}
}
