package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/renderx"
)

// globalRenderRegistrar adapts renderx's package-level registration functions
// to content.RouteRegistrar (cmd/render passes its own Registry; one
// registration source, two hosts).
type globalRenderRegistrar struct{}

func (globalRenderRegistrar) RegisterPaths(pattern string, fn renderx.PathsFn) {
	renderx.RegisterPaths(pattern, fn)
}

func (globalRenderRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	renderx.RegisterLoader(pattern, fn)
}

func (globalRenderRegistrar) RegisterDep(pagePattern, dependsOnPattern string) {
	renderx.RegisterDep(pagePattern, dependsOnPattern)
}

// contentDefaultLang resolves the default content language: CONTENT_DEFAULT_LANG,
// falling back to the legacy BLOG_DEFAULT_LANG, then the site language.
func contentDefaultLang(siteLang string) string {
	raw := env("CONTENT_DEFAULT_LANG", "")
	if raw == "" {
		raw = env("BLOG_DEFAULT_LANG", siteLang)
	}
	lang := content.NormalizeLang(raw)
	if !content.ValidLang(lang) {
		slog.Warn("CONTENT_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang
	}
	return lang
}

// contentLangFor picks <html lang> per path: a language-prefixed content page
// uses its own language, an unprefixed content page uses the default content
// language, and every non-content page keeps SITE_LANG.
func contentLangFor(defaultLang, site string, collections []content.Collection) func(string) string {
	return func(path string) string {
		for _, col := range collections {
			prefix := col.BasePath + "/lang/"
			if strings.HasPrefix(path, prefix) {
				rest := strings.TrimPrefix(path, prefix)
				if i := strings.IndexByte(rest, '/'); i > 0 {
					if lang := rest[:i]; content.ValidLang(lang) {
						return lang
					}
				} else if content.ValidLang(rest) {
					return rest
				}
				return defaultLang
			}
			if path == col.BasePath || strings.HasPrefix(path, col.BasePath+"/") {
				return defaultLang
			}
		}
		return site
	}
}

// collectionForLocation picks the configured collection whose base path is the
// longest segment-prefix of location.
func collectionForLocation(collections []content.Collection, location string) (content.Collection, bool) {
	var best content.Collection
	found := false
	for _, c := range collections {
		if location != c.BasePath && !strings.HasPrefix(location, c.BasePath+"/") {
			continue
		}
		if !found || len(c.BasePath) > len(best.BasePath) {
			best, found = c, true
		}
	}
	return best, found
}

// contentSitemapLastmod gives each content URL an honest modified timestamp.
// Query failures degrade to a plain <loc> (never a 500 sitemap).
func contentSitemapLastmod(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(context.Context, renderx.RouteSpec, string, renderx.Params) (time.Time, bool) {
	return func(ctx context.Context, _ renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool) {
		col, ok := collectionForLocation(collections, location)
		if !ok {
			return time.Time{}, false
		}
		lang := defaultLang
		if params != nil && params["lang"] != "" {
			lang = params["lang"]
		}
		switch {
		case params != nil && params["slug"] != "":
			t, ok, err := content.EntryUpdated(ctx, pool, col.Key, lang, params["slug"])
			if err != nil {
				slog.Warn("sitemap lastmod entry", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case params != nil && params["tag"] != "":
			t, ok, err := content.TagUpdated(ctx, pool, col.Key, lang, params["tag"])
			if err != nil {
				slog.Warn("sitemap lastmod tag", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case strings.HasPrefix(location, col.BasePath+"/lang/") && params != nil && params["lang"] != "":
			t, ok, err := content.MaxPublishedUpdated(ctx, pool, col.Key, lang)
			if err != nil {
				slog.Warn("sitemap lastmod language", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case location == col.BasePath || strings.HasPrefix(location, col.BasePath+"/page/"):
			t, ok, err := content.MaxPublishedUpdated(ctx, pool, col.Key, defaultLang)
			if err != nil {
				slog.Warn("sitemap lastmod list", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		}
		return time.Time{}, false
	}
}
