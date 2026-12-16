package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/renderx"

	"myproduct/internal/blog"
)

// globalBlogRegistrar adapts renderx's package-level registration functions to
// the blog.RegisterRoutes interface (cmd/render passes its own Registry; one
// registration source, two hosts).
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

func blogDefaultLang(siteLang string) string {
	lang := blog.NormalizeLang(env("BLOG_DEFAULT_LANG", siteLang))
	if !blog.ValidLang(lang) {
		slog.Warn("BLOG_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang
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
