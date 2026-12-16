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

// contentRouteOptions is the single content RouteOptions source for the
// runtime hook (cmd/render builds the same options with its own registrar).
func contentRouteOptions(defaultLang, siteLang, baseURL string) content.RouteOptions {
	return content.RouteOptions{
		DefaultLang: defaultLang,
		SiteLang:    siteLang,
		SiteURL:     baseURL,
		MultiLang:   true,
		Collections: contentcfg.Collections(),
	}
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
		LangFor:            contentLangFor(defaultLang, siteLanguage, collections),
		SitemapLastmod:     contentSitemapLastmod(pool, defaultLang, collections),
		SitemapShardSize:   contentSitemapShardSize(),
		SitemapShardPrefix: renderx.DefaultSitemapShardPathPrefix,
		SitemapAlternates:  contentSitemapAlternates(pool, defaultLang, collections),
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

// contentSitemapAlternates returns hreflang alternates for content detail
// pages in /sitemap.xml. For a detail location (/<base>/<slug> or
// /<base>/lang/<lang>/<slug>) it resolves the published entry's
// translation_key and emits one alternate per published language version
// (including the page itself — hreflang sets are self-referential), plus
// x-default pointing at the default-language URL when that version exists
// (the default language version is the unprefixed canonical URL). Content
// without a translation group, non-detail locations (list/tag/paged/feed
// paths) and lookup failures return nil: a missing alternate set never
// breaks sitemap generation.
func contentSitemapAlternates(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(location string) []renderx.SitemapAlternate {
	return func(location string) []renderx.SitemapAlternate {
		if pool == nil {
			return nil
		}
		col, lang, slug, ok := contentDetailLocation(collections, defaultLang, location)
		if !ok {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		entry, found, err := content.BySlugPublished(ctx, pool, col.Key, lang, slug)
		if err != nil {
			slog.Warn("content sitemap alternates entry", "location", location, "err", err)
			return nil
		}
		if !found || entry.TranslationKey == "" {
			return nil
		}
		trs, err := content.Translations(ctx, pool, col.Key, entry.TranslationKey, true)
		if err != nil {
			slog.Warn("content sitemap alternates translations", "location", location, "err", err)
			return nil
		}
		if len(trs) == 0 {
			return nil
		}
		out := make([]renderx.SitemapAlternate, 0, len(trs)+1)
		defaultHref := ""
		for _, t := range trs {
			href := content.DetailPath(col.BasePath, t.Lang, t.Slug, defaultLang)
			out = append(out, renderx.SitemapAlternate{Hreflang: t.Lang, Href: href})
			if t.Lang == defaultLang {
				defaultHref = href
			}
		}
		if defaultHref != "" {
			out = append(out, renderx.SitemapAlternate{Hreflang: "x-default", Href: defaultHref})
		}
		return out
	}
}

// contentDetailLocation parses a sitemap location into collection/lang/slug
// for content detail routes only: /<base>/<slug> (default language) or
// /<base>/lang/<lang>/<slug>. List, paged, tag and feed paths return false.
func contentDetailLocation(collections []content.Collection, defaultLang, location string) (content.Collection, string, string, bool) {
	col, ok := collectionForLocation(collections, location)
	if !ok {
		return content.Collection{}, "", "", false
	}
	rel := strings.TrimPrefix(location, col.BasePath)
	if !strings.HasPrefix(rel, "/") {
		return content.Collection{}, "", "", false
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return content.Collection{}, "", "", false
	}
	if strings.HasPrefix(rel, "lang/") {
		parts := strings.Split(strings.TrimPrefix(rel, "lang/"), "/")
		if len(parts) != 2 {
			return content.Collection{}, "", "", false
		}
		lang, slug := parts[0], parts[1]
		if !content.ValidLang(lang) || lang == defaultLang || !contentDetailSlugOK(slug) {
			return content.Collection{}, "", "", false
		}
		return col, lang, slug, true
	}
	if strings.Contains(rel, "/") || !contentDetailSlugOK(rel) {
		return content.Collection{}, "", "", false
	}
	return col, defaultLang, rel, true
}

func contentDetailSlugOK(slug string) bool {
	if slug == "" {
		return false
	}
	// Feed files share the one-segment namespace with default-language slugs.
	switch slug {
	case "feed.xml", "feed.json":
		return false
	}
	return true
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
	key := env("INDEXNOW_KEY", "")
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

// contentOnChanged invalidates renderx caches (detail, list/tag dependency
// graph, translations, old slug/tag/translation group) and pushes IndexNow on
// published changes. Draft creates/updates have no public surface and skip.
func contentOnChanged(log *slog.Logger, pool *pgxpool.Pool, defaultLang string, collections []content.Collection, baseURL string, idx renderx.IndexNowDeps) func(context.Context, content.Change) {
	return func(_ context.Context, c content.Change) {
		if c.Status != content.StatusPublished && c.Kind != content.ChangeUnpublished && c.Kind != content.ChangeDeleted {
			return
		}
		col, err := content.ResolveCollection(collections, c.Collection)
		if err != nil {
			log.Warn("content change collection", "collection", c.Collection, "err", err)
			return
		}
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		invalidate := func(pattern string, params renderx.Params) {
			if err := renderx.Invalidate(bctx, pattern, params); err != nil {
				log.Warn("content invalidate", "collection", col.Key, "pattern", pattern, "err", err)
			}
		}
		invalidateEntry := func(lang, slug string) {
			if lang == defaultLang {
				invalidate(col.BasePath+"/:slug", renderx.Params{"slug": slug})
				return
			}
			invalidate(col.BasePath+"/lang/:lang/:slug", renderx.Params{"lang": lang, "slug": slug})
		}
		invalidateTag := func(lang, tag string) {
			if tag == "" {
				return
			}
			if lang == defaultLang {
				invalidate(col.BasePath+"/tag/:tag", renderx.Params{"tag": tag})
				return
			}
			invalidate(col.BasePath+"/lang/:lang/tag/:tag", renderx.Params{"lang": lang, "tag": tag})
		}

		invalidateEntry(c.Lang, c.Slug)
		if c.OldSlug != "" && c.OldSlug != c.Slug {
			invalidateEntry(c.Lang, c.OldSlug)
		}
		seenTags := map[string]bool{}
		for _, tag := range append(append([]string{}, c.Tags...), c.OldTags...) {
			if tag == "" || seenTags[tag] {
				continue
			}
			seenTags[tag] = true
			invalidateTag(c.Lang, tag)
		}
		if c.TranslationKey != "" {
			tr, err := content.Translations(bctx, pool, col.Key, c.TranslationKey, false)
			if err != nil {
				log.Warn("content translations", "key", c.TranslationKey, "err", err)
			}
			for _, t := range tr {
				if t.Lang != c.Lang || t.Slug != c.Slug {
					invalidateEntry(t.Lang, t.Slug)
				}
			}
		}
		// A rename or a regrouping changes the old hreflang set as well.
		if c.OldTranslationKey != "" && c.OldTranslationKey != c.TranslationKey {
			tr, err := content.Translations(bctx, pool, col.Key, c.OldTranslationKey, false)
			if err != nil {
				log.Warn("content old translations", "key", c.OldTranslationKey, "err", err)
			}
			for _, t := range tr {
				invalidateEntry(t.Lang, t.Slug)
			}
		}

		if c.Status == content.StatusPublished && idx.Client != nil && baseURL != "" {
			u, err := url.Parse(baseURL)
			if err != nil {
				return
			}
			seen := map[string]bool{}
			urls := make([]string, 0, 4+len(c.Tags))
			add := func(path string) {
				if path == "" || seen[path] {
					return
				}
				seen[path] = true
				urls = append(urls, baseURL+path)
			}
			add(content.DetailPath(col.BasePath, c.Lang, c.Slug, defaultLang))
			if c.OldSlug != "" {
				add(content.DetailPath(col.BasePath, c.Lang, c.OldSlug, defaultLang))
			}
			add(content.IndexPath(col.BasePath, c.Lang, defaultLang))
			for _, tag := range c.Tags {
				add(content.TagPath(col.BasePath, c.Lang, tag, defaultLang))
			}
			if c.TranslationKey != "" {
				tr, err := content.Translations(bctx, pool, col.Key, c.TranslationKey, true)
				if err != nil {
					log.Warn("content indexnow translations", "key", c.TranslationKey, "err", err)
				}
				for _, t := range tr {
					add(content.DetailPath(col.BasePath, t.Lang, t.Slug, defaultLang))
				}
			}
			go func() {
				ictx, icancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer icancel()
				if err := renderx.IndexNow(ictx, renderx.IndexNowDeps{Key: idx.Key, Host: u.Host, Client: idx.Client}, urls); err != nil {
					log.Warn("content indexnow", "err", err)
				}
			}()
		}
	}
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
		contentRouteOptions(defaultLang, a.Config().Lang, baseURL))
	return contentRuntime{hooks: hooks, allowedUsers: allowed, siteURL: baseURL, indexNow: idx}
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
