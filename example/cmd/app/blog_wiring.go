package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"

	"myproduct/internal/blog"
)

// installBlogRenderHooks wires the product render seams (blog routes, lang,
// sitemap lastmod, redirect wrapper) using the normalized config values.
func installBlogRenderHooks(a *app.App, defaultLang, siteLanguage string) {
	pool := a.Pool()
	a.SetRenderHooks(app.RenderHooks{
		Routes: func(ctx context.Context, pool *pgxpool.Pool, baseURL string) error {
			blog.RegisterRoutes(globalBlogRegistrar{}, func(context.Context) (*pgxpool.Pool, error) { return pool, nil },
				blog.RouteOptions{DefaultLang: defaultLang, SiteLang: siteLanguage, SiteURL: baseURL, PageSize: 12})
			return nil
		},
		LangFor:        blogLangFor(defaultLang, siteLanguage),
		SitemapLastmod: blogSitemapLastmod(pool, defaultLang),
		WrapDocument:   func(next http.Handler) http.Handler { return blog.RedirectMiddleware(pool, defaultLang, next) },
	})
}

// mountBlog mounts the AI blog ingest + admin surfaces and wires the cache
// invalidation/IndexNow side effects (product wiring until content lands).
func mountBlog(ctx context.Context, a *app.App, uploadsStore *storagex.LocalBackend, defaultLang, blogLang string) error {
	log := a.Logger()
	pool := a.Pool()
	mux := a.Mux()

	// Optional allowlist for non-admin service accounts. Empty (the default)
	// means only platform admins can ingest; scope is a second, narrowing gate.
	blogAllowedUsers := map[string]bool{}
	for _, id := range strings.Split(env("BLOG_INGEST_USER_IDS", ""), ",") {
		if id = strings.TrimSpace(id); id != "" {
			blogAllowedUsers[id] = true
		}
	}
	blogIndexNowClient := (*http.Client)(nil)
	blogIndexNowBase, _ := app.ValidatedBaseURL(env("PUBLIC_BASE_URL", ""))
	blogIndexNowKey := env("INDEXNOW_KEY", "")
	if blogIndexNowBase != "" && blogIndexNowKey != "" {
		c, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
		if err != nil {
			log.Warn("blog indexnow client", "err", err)
		} else {
			blogIndexNowClient = c
		}
	}
	onBlogChanged := func(ctx context.Context, c blog.Change) {
		// Draft create/update has no public surface; unpublish/delete do.
		if c.Status != blog.StatusPublished && c.Kind != blog.ChangeUnpublished && c.Kind != blog.ChangeDeleted {
			return
		}
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		invalidate := func(lang, slug string) {
			pattern := "/blog/:slug"
			params := renderx.Params{"slug": slug}
			if lang != blogLang {
				pattern = "/blog/lang/:lang/:slug"
				params = renderx.Params{"lang": lang, "slug": slug}
			}
			if err := renderx.Invalidate(bctx, pattern, params); err != nil {
				log.Warn("blog invalidate", "lang", lang, "slug", slug, "err", err)
			}
		}
		invalidate(c.Lang, c.Slug)
		if c.OldSlug != "" && c.OldSlug != c.Slug {
			invalidate(c.Lang, c.OldSlug)
		}
		if c.TranslationKey != "" {
			tr, err := blog.Translations(bctx, pool, c.TranslationKey, false)
			if err != nil {
				log.Warn("blog translations", "key", c.TranslationKey, "err", err)
			}
			for _, t := range tr {
				if t.Lang != c.Lang || t.Slug != c.Slug {
					invalidate(t.Lang, t.Slug)
				}
			}
		}
		// A rename or a regrouping changes the old hreflang set as well.
		if c.OldTranslationKey != "" && c.OldTranslationKey != c.TranslationKey {
			tr, err := blog.Translations(bctx, pool, c.OldTranslationKey, false)
			if err != nil {
				log.Warn("blog old translations", "key", c.OldTranslationKey, "err", err)
			}
			for _, t := range tr {
				invalidate(t.Lang, t.Slug)
			}
		}
		if c.Status == blog.StatusPublished && blogIndexNowClient != nil {
			base, key := blogIndexNowBase, blogIndexNowKey
			u, err := url.Parse(base)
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
				urls = append(urls, base+path)
			}
			add(blog.DetailPath(c.Lang, c.Slug, blogLang))
			if c.OldSlug != "" {
				add(blog.DetailPath(c.Lang, c.OldSlug, blogLang))
			}
			add(blog.IndexPath(c.Lang, blogLang))
			for _, tag := range c.Tags {
				add(blog.TagPath(c.Lang, tag, blogLang))
			}
			// Publishing a translation changes every language version's
			// hreflang set, so each published sibling is re-announced.
			if c.TranslationKey != "" {
				tr, err := blog.Translations(bctx, pool, c.TranslationKey, true)
				if err != nil {
					log.Warn("blog indexnow translations", "key", c.TranslationKey, "err", err)
				}
				for _, t := range tr {
					add(blog.DetailPath(t.Lang, t.Slug, blogLang))
				}
			}
			go func() {
				ictx, icancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer icancel()
				if err := renderx.IndexNow(ictx, renderx.IndexNowDeps{Key: key, Host: u.Host, Client: blogIndexNowClient}, urls); err != nil {
					log.Warn("blog indexnow", "err", err)
				}
			}()
		}
	}
	blog.MountIngest(mux, blog.IngestDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.Auditor(), DefaultLang: blogLang,
		AllowedUsers: blogAllowedUsers,
	})
	blog.MountAdmin(mux, blog.AdminDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.Auditor(),
		Guard: adminhttp.PlatformAdminGuard(), DefaultLang: blogLang,
		OnChanged: onBlogChanged,
	})
	return nil
}
