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

	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5/pgxpool"

	"myproduct/cmd/internal/worksindex"
	"myproduct/internal/blog"
	"myproduct/internal/sticker"
	"myproduct/internal/theme"
)

// renderxDisallowPaths 是 robots.txt 的 Disallow 前缀清单（抽出为包级 var：
// routes_contract_test.go 钉住 /editor 仍 Disallow、营销页（/gallery /online
// /privacy /terms /pricing）保持可收录——改这里必须同时改测试）。
// 应用壳页（CSR 路由）只有空 root，抓了也是空页；API 与上传对象同理。
var renderxDisallowPaths = []string{"/api/", "/uploads/", "/app", "/account", "/settings", "/admin", "/dev/", "/editor", "/__renderx/"}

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
func renderxHandler(ctx context.Context, mux *webx.Mux, pool *pgxpool.Pool, cacheDir string, tplSrc sticker.TemplateSource, wrap func(http.Handler) http.Handler) (h http.Handler, eng *renderx.EnginePool, ok bool, err error) {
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
			// 清单抽出为包级 var renderxDisallowPaths（契约测试钉住其内容）。
			Disallow: renderxDisallowPaths,
		})))
	}

	// IndexNow 归属验证文件（ploykit v0.30.0）：https://host/{key}.txt 返回 key
	// 原文。INDEXNOW_KEY 设置即挂载——静态内容，与 robots.txt 同区、在下方 SSR
	// bundle 检查之前注册，降级模式下同样服务。key 由 env 驱动，换 key 只改
	// 配置重启、免重建；格式非法由 IndexNowKeyHandler 构造期 panic 拦在启动期。
	// 装配期以字面量注册——Go 1.22 ServeMux 通配符必须整段（"/{key}.txt" 不是
	// 合法 pattern），字面量恰好就是协议抓取的唯一 URL。
	if key := env("INDEXNOW_KEY", ""); key != "" {
		mux.Handle("/"+key+".txt", wrap(renderx.IndexNowKeyHandler(key)))
	}

	registerBlogLoaders(pool)

	// 贴纸模板页（docs/09 §4.1/§7）：选择页与每模板落地页走静态渲染，数据由
	// 模板真源注入（2026-11-10 迁 DB：main.go 装配的 theme.Registry 适配器，
	// 与 sticker 域同一份数据；DTO 输出形状不变，前端零感知）。
	// 作品 gallery 两页（docs/12 §5.6 无后端过渡：官方精选静态目录）。运行期
	// 从 embed 的前端产物读（frontend/assets/works = dist 同源，目录缺失时
	// Registry 降级为空态并告警，绝不炸渲染）；prerender CLI（cmd/render）从
	// 源码树读同一目录——两侧 JSON 契约由 worksindex 包唯一持有。
	worksSub, _ := fs.Sub(frontendFS, "frontend/assets/works")
	worksReg := worksindex.NewFS(worksSub, slog.Default())
	registerStaticDataLoaders(tplSrc, worksReg)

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
	if err := renderx.Reconcile(routes); err != nil {
		return nil, eng, false, fmt.Errorf("注册表对账: %w", err)
	}

	// props-on-navigation 的服务端半边（@ploykit/runtime/router-tanstack
	// createPropsLoader，2026-11-23）：SPA 导航到 Loader 页时客户端取 props；
	// 非 static 页 / 无 Loader → 204，客户端按空态渲染。与页面同授权面
	// （营销页全公开），字面量 pattern 天然优先于 renderx.Handler 的 "/" 兜底。
	mux.Handle("GET /__renderx/props", wrap(renderx.PropsHandler(renderx.PropsHandlerDeps{
		Routes: routes,
		Warn:   func(format string, args ...any) { slog.Warn(fmt.Sprintf(format, args...)) },
	})))

	if baseURL != "" {
		sitemapURL := baseURL + "/sitemap.xml"
		mountRobots(sitemapURL)
		mux.Handle("/sitemap.xml", wrap(renderx.SitemapHandler(routes, baseURL, renderx.SitemapOptions{
			// 2026-12-06：登录/注册页从 sitemap 移出——工具页对搜索无价值，只
			// 稀释待抓队列的质量信号；页面本身仍 200（sitemap 不是访问闸门）。
			Filter: sitemapPathFilter,
			// 2026-11-17：blog 三处入口带 lastmod（此前全站 sitemap 无 lastmod）。
			// 2026-12-06：模板路由接 themes.updated_at（DB 真时间戳）。作品
			// gallery 无逐条可信时间戳，继续省略——宁可 loc-only 也不编造
			// （框架对 ok=false 退化成 loc-only，不会 500）。
			Lastmod: sitemapLastmod(pool, theme.NewStore(pool)),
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
		// 与 cmd/render 的 prerender Lang 保持同值（英文营销面 = SEO 主战场，
		// 详见 cmd/render/main.go 同名注释）。
		Lang: "en",
		// 未知路径按 404 兜底（S-12）：只有 HTML 壳文档被降级为 404——
		// 人仍然拿到壳字节（客户端路由照常启动渲染），爬虫看到诚实的
		// 404 而非可收录的薄壳；SPA 处理器服务的真实静态文件（assets/
		// favicon）保持原状态码（2026-10-26 审计 P0 回归）。example 的
		// CSR 应用页（/app、/admin/* 等非内容页）深链以 404+壳 服务：
		// 渲染照常、不被收录，符合预期；静态内容页走 embed/cache/render
		// 层不受此策略影响。
		UnknownPath: renderx.UnknownPathNotFound,
	})
	return h, eng, true, nil
}

// notifyIndexNow 在启动期把 Seed 检出的博客变更推给 IndexNow（Bing/Yandex 等
// 引擎共用的即时推送协议，抓取从「天」级提速到「小时」级）。本产品的「发布」=
// 改 .md + 重新部署 = 启动期 Seed 检出真实变更，所以这里是唯一的推送位——
// 例行重启零变更、INDEXNOW_KEY/PUBLIC_BASE_URL 缺一，都静默跳过（本地 dev
// 天然不推）。调用方已起 goroutine，失败只记日志：发布本身已经落库，推送是
// 锦上添花，绝不反向影响启动。
//
// 出站走 egressx（ADR 0007）：renderx.IndexNow 的默认客户端刻意不带 egress
// 姿态（自建内网索引器场景），egress 责任在注入方——本产品统一注入 egressx。
func notifyIndexNow(changedSlugs []string, log *slog.Logger) {
	key := env("INDEXNOW_KEY", "")
	baseURL, _ := validatedBaseURL(env("PUBLIC_BASE_URL", ""))
	if key == "" || baseURL == "" || len(changedSlugs) == 0 {
		return
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return
	}
	client, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
	if err != nil {
		log.Warn("indexnow: egressx 客户端构建失败，跳过推送", "err", err)
		return
	}
	urls := make([]string, 0, len(changedSlugs)+1)
	for _, s := range changedSlugs {
		urls = append(urls, baseURL+"/blog/"+s)
	}
	urls = append(urls, baseURL+"/blog") // 索引页连带（最新一篇变了列表就变）
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := renderx.IndexNow(ctx, renderx.IndexNowDeps{Key: key, Host: u.Host, Client: client}, urls); err != nil {
		log.Warn("indexnow: 推送失败（不影响发布）", "err", err, "urls", len(urls))
		return
	}
	log.Info("indexnow: 已推送博客变更", "slugs", changedSlugs)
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

// registerBlogLoaders registers the renderx Paths/Loader/Dep set for the blog
// routes: the index ('/blog', loader = slug/title/excerpt/created_at 投影) and
// the detail page ('/blog/:slug'). Extracted from renderxHandler for the same
// reason as registerStaticDataLoaders — production wiring and the
// routes_contract_test.go assertion share one code path and cannot drift.
// pool 只在闭包内解引用（注册期零触碰），契约测试传 nil 是安全的。
func registerBlogLoaders(pool *pgxpool.Pool) {
	renderx.RegisterPaths("/blog/:slug", func(ctx context.Context) ([]renderx.PagePath, error) {
		posts, err := blog.List(ctx, pool)
		if err != nil {
			return nil, err
		}
		out := make([]renderx.PagePath, 0, len(posts))
		for _, p := range posts {
			out = append(out, renderx.PagePath{Params: renderx.Params{"slug": p.Slug}})
		}
		return out, nil
	})
	renderx.RegisterLoader("/blog/:slug", func(ctx context.Context, p renderx.Params) (any, error) {
		post, found, err := blog.BySlug(ctx, pool, p["slug"])
		if err != nil {
			return nil, err
		}
		if !found {

			return nil, fmt.Errorf("blog: post %q: %w", p["slug"], renderx.ErrPageNotFound)
		}
		return map[string]any{"post": post}, nil
	})
	// 索引页 Loader（SEO 工单 1）：ListSummaries 只投影列表页消费的四列；
	// 空库返回空数组而非 nil（nil 会 JSON 成 null，组件侧虽兜底，数据契约
	// 保持「列表永远是数组」更干净）。
	renderx.RegisterLoader("/blog", func(ctx context.Context, _ renderx.Params) (any, error) {
		sums, err := blog.ListSummaries(ctx, pool)
		if err != nil {
			return nil, err
		}
		if sums == nil {
			sums = []blog.Summary{}
		}
		return map[string]any{"posts": sums}, nil
	})

	renderx.RegisterDep("/", "/blog/:slug")
	// 文章增删连带失效索引列表（与 '/gallery' ← '/gallery/:id' 同语义）。
	renderx.RegisterDep("/blog", "/blog/:slug")
}

// sitemapPathFilter 决定哪些路由进 sitemap（2026-12-06）：登录/注册是工具页，
// 对搜索无价值，从 sitemap 移出可减少待抓队列噪音；页面本身仍正常服务。
func sitemapPathFilter(route renderx.RouteSpec, _ string, _ renderx.Params) bool {
	switch route.Path {
	case "/login", "/register":
		return false
	}
	return true
}

// sitemapLastmod 是 sitemap 的 lastmod 回调：blog 两条（2026-11-17）+
// 模板详情（2026-12-06）。其余路由一律 ok=false（退化为 loc-only）。
//   - '/blog/<slug>'：该文的 created_at（文章是发布日期即更新时间——改稿不
//     动 created_at，是刻意取舍：把「内容改了多少」变成可信时间戳需要修订
//     表，当前没有，编一个 updated_at 反而会骗爬虫）；
//   - '/blog'：全表最大 created_at（索引页的最新变动就是最新一篇）；
//   - '/templates/<id>'：themes.updated_at（DB 真时间戳，行存在即带回；
//     Update/SetProjectDoc/Promote 都会刷新它）。gallery 没有逐条可信时间戳，
//     继续省略。
//
// 查询失败同样 ok=false——sitemap 的降级优先级高于完整性，绝不让一个统计
// 查询把整份 sitemap 打成 500（框架语义同款）。
func sitemapLastmod(pool *pgxpool.Pool, themes theme.Store) func(ctx context.Context, route renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool) {
	return func(ctx context.Context, route renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool) {
		switch route.Path {
		case "/blog/:slug":
			slug, ok := params["slug"]
			if !ok {
				return time.Time{}, false
			}
			p, found, err := blog.BySlug(ctx, pool, slug)
			if err != nil || !found {
				return time.Time{}, false
			}
			return p.CreatedAt, true
		case "/blog":
			sums, err := blog.ListSummaries(ctx, pool)
			if err != nil || len(sums) == 0 {
				return time.Time{}, false
			}
			newest := sums[0].CreatedAt // ListSummaries 按 created_at DESC
			for _, s := range sums[1:] {
				if s.CreatedAt.After(newest) {
					newest = s.CreatedAt
				}
			}
			return newest, true
		case "/templates/:id":
			id, ok := params["id"]
			if !ok || id == "" || themes == nil {
				return time.Time{}, false
			}
			th, err := themes.GetPublic(ctx, id)
			if err != nil || th.UpdatedAt.IsZero() {
				return time.Time{}, false
			}
			return th.UpdatedAt, true
		}
		return time.Time{}, false
	}
}

// registerStaticDataLoaders registers the renderx Paths/Loader/Dep set for the
// data-driven static marketing routes: template pick + landing ('/templates',
// '/templates/:id'), gallery list + detail ('/gallery', '/gallery/:id') and the
// home page featured section ('/', loader = templates + works). Extracted from
// renderxHandler so routes_contract_test.go can run the SAME registration
// against the declared route shapes — production wiring and the route-set
// assertion cannot drift apart.
//
// 契约要点（docs/12 §5 落地轮）：
//   - 未知模板/作品 slug → renderx.ErrPageNotFound（handler 层 UnknownPath
//     兜底成诚实 404，不软 404）；
//   - works 目录缺失/为空 → 空列表（gallery 列表空态、首页 Coming soon），
//     绝不报错——官方精选目录是可选内容面；
//   - Deps 把模板/作品变化传播到引用它们的首页与 gallery 列表（与
//     RegisterDep("/", "/blog/:slug") 同一语义）。
func registerStaticDataLoaders(tplSrc sticker.TemplateSource, worksReg *worksindex.Registry) {
	renderx.RegisterPaths("/templates/:id", templatePaths(tplSrc))
	renderx.RegisterLoader("/templates/:id", templateDetailLoader(tplSrc))
	renderx.RegisterLoader("/templates", templateListLoader(tplSrc))
	renderx.RegisterLoader("/gallery", galleryListLoader(worksReg))
	renderx.RegisterPaths("/gallery/:id", galleryPaths(worksReg))
	renderx.RegisterLoader("/gallery/:id", galleryDetailLoader(worksReg))
	renderx.RegisterLoader("/", homeLoader(tplSrc, worksReg))
	// 缓存失效传播：模板/作品内容变化时连带失效引用它们的首页与 gallery 列表。
	renderx.RegisterDep("/", "/templates/:id")
	renderx.RegisterDep("/", "/gallery/:id")
	renderx.RegisterDep("/gallery", "/gallery/:id")
}

// templateDTO 单模板 props 形状（前端 TemplateInfo 逐字段一致）。
func templateDTO(t sticker.Template) map[string]any {
	return map[string]any{"id": t.ID, "name": t.Name, "previewUrl": t.PreviewURL, "faces": t.Faces}
}

func templateDTOs(tpls []sticker.Template) []map[string]any {
	out := make([]map[string]any, 0, len(tpls))
	for _, t := range tpls {
		out = append(out, templateDTO(t))
	}
	return out
}

func worksDTOs(items []worksindex.Item) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, w := range items {
		out = append(out, worksindex.DTO(w))
	}
	return out
}

func templatePaths(tplSrc sticker.TemplateSource) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		tpls := tplSrc.List()
		out := make([]renderx.PagePath, 0, len(tpls))
		for _, t := range tpls {
			out = append(out, renderx.PagePath{Params: renderx.Params{"id": t.ID}})
		}
		return out, nil
	}
}

// templateAssetsSource 是 sticker.TemplateSource 的**可选扩展**端口：能提供
// 营销页贴纸清单（project_doc.assets[]）的数据源实现它。不并进 TemplateSource
// 主接口——prerender 的文件源（cmd/render 的 dirTemplateSource）与测试空壳
// 不承担这份数据，主接口加方法会让它们一起编译失败。loader 用类型断言按需取。
type templateAssetsSource interface {
	ProjectDocAssets(id string) ([]sticker.ProjectDocAsset, bool)
}

func templateDetailLoader(tplSrc sticker.TemplateSource) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		t, ok := tplSrc.Get(p["id"])
		if !ok {
			return nil, fmt.Errorf("sticker: template %q: %w", p["id"], renderx.ErrPageNotFound)
		}
		props := map[string]any{"template": templateDTO(t)}
		// 2026-11-13 用户裁决：What's inside 贴纸网格必须**静态渲染**（原实现
		// 走客户端 fetch project_doc 懒加载，预渲染 HTML 里 30 张图全缺席）。
		// 数据源支持时把 assets 直接塞进 props；不支持/无 assets → 不塞，
		// 页面回退客户端拉取（渐进增强，主体不受影响）。
		if src, ok := tplSrc.(templateAssetsSource); ok {
			if assets, ok := src.ProjectDocAssets(p["id"]); ok {
				props["assets"] = assets
			}
		}
		return props, nil
	}
}

func templateListLoader(tplSrc sticker.TemplateSource) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		return map[string]any{"templates": templateDTOs(tplSrc.List())}, nil
	}
}

func galleryListLoader(worksReg *worksindex.Registry) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		return map[string]any{"works": worksDTOs(worksReg.List())}, nil
	}
}

func galleryPaths(worksReg *worksindex.Registry) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		items := worksReg.List()
		out := make([]renderx.PagePath, 0, len(items))
		for _, w := range items {
			out = append(out, renderx.PagePath{Params: renderx.Params{"id": w.Slug}})
		}
		return out, nil
	}
}

func galleryDetailLoader(worksReg *worksindex.Registry) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		w, ok := worksReg.Get(p["id"])
		if !ok {
			return nil, fmt.Errorf("works: scene %q: %w", p["id"], renderx.ErrPageNotFound)
		}
		return map[string]any{"work": worksindex.DTO(w)}, nil
	}
}

// homeLoader 首页 Loader（docs/12 §2.4 精选区）：6 模板卡 + 4 作品卡共用一份
// 数据。目录/产物缺失时 works 为空数组——首页作品块降级「Coming soon」占位
// （组件侧同样兜底：Loader 未接线的 dev 直开也不炸）。
func homeLoader(tplSrc sticker.TemplateSource, worksReg *worksindex.Registry) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		return map[string]any{
			"templates": templateDTOs(tplSrc.List()),
			"works":     worksDTOs(worksReg.List()),
		}, nil
	}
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
